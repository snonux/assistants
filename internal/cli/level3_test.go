package cli

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// level3Server is a fake server of API level 3: the schedule routes,
// the profile picture from a prompt, and what the bot commands call,
// answering as docs/API.md says.
type level3Server struct {
	*fakeServer
	api           int
	imagesOn      bool
	bodies        map[string]map[string]any // route → the last JSON body
	deleted       []string
	running       int    // how many more list answers show s1 as running
	runStatus     string // how the run ends
	generated     []string
	used          []string
	patches       []map[string]any
	goneOnUse     bool
	made          int      // bots created
	avatars       []string // "bot size" of every picture stored with PUT
	refusePicture bool
	sharesOut     string
}

const scheduleS1 = `{"id":"s1","bot":"bot-1","bot_name":"Ada","title":"Morning news","prompt":"What happened overnight?",
	"rule":{"kind":"daily","time":"07:30"},"summary":"Daily at 07:30","enabled":true,"keep":30,
	"next_run":"2026-12-20T07:30:00+02:00","failures":0`

func (s *level3Server) list() string {
	one := scheduleS1 + `,"running":false,"last_run":{"at":"2026-12-19T05:30:02Z","status":"` + s.runStatus + `","chat":"chat-7","error":"` +
		map[bool]string{true: "", false: "the model's request failed"}[s.runStatus == "ok"] + `"}}`
	if s.running > 0 {
		s.running--
		one = scheduleS1 + `,"running":true}`
	}
	return `{"schedules":[` + one + `,{"id":"s2","bot":"bot-1","bot_name":"Ada","title":"","prompt":"Tidy\u001b[2J up the notes","rule":{"kind":"hours","hours":6},
		"summary":"Every 6 hours","enabled":false,"disabled_by":"failures","failures":3,"keep":5,"running":false}],
		"timezone":"Europe/Sofia","now":"2026-12-19T08:12:00+02:00","max_per_bot":20}`
}

func newLevel3Server(t *testing.T) *level3Server {
	s := &level3Server{api: 3, imagesOn: true, bodies: map[string]map[string]any{}, runStatus: "ok"}
	mux := http.NewServeMux()
	body := func(route string, r *http.Request) map[string]any {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		s.bodies[route] = b
		return b
	}
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"name": "assistants", "api": s.api, "shares": true, "timezone": "Europe/Sofia",
			"images": map[string]any{"enabled": s.imagesOn, "used": 3, "limit": 20}})
	})
	mux.HandleFunc("GET /api/bots", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"bots":[{"id":"bot-1","name":"Ada","model":"p/m"}]}`)
	})
	mux.HandleFunc("POST /api/bots", func(w http.ResponseWriter, r *http.Request) {
		body("create bot", r)
		s.made++
		io.WriteString(w, `{"id":"bot-2","name":"New"}`)
	})
	mux.HandleFunc("PUT /api/bots/{bot}/avatar", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if s.refusePicture {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"The avatar is not a picture.","code":"bad_request"}`)
			return
		}
		s.avatars = append(s.avatars, r.PathValue("bot")+" "+strconv.Itoa(len(data)))
		io.WriteString(w, `{"id":"bot-2","name":"New","avatar_version":1}`)
	})
	mux.HandleFunc("PATCH /api/bots/{bot}", func(w http.ResponseWriter, r *http.Request) {
		s.patches = append(s.patches, body("patch", r))
		io.WriteString(w, `{"id":"bot-1","name":"Ada"}`)
	})
	mux.HandleFunc("GET /api/schedules", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, s.list()) })
	mux.HandleFunc("GET /api/bots/{bot}/schedules", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, s.list()) })
	mux.HandleFunc("POST /api/bots/{bot}/schedules", func(w http.ResponseWriter, r *http.Request) {
		b := body("create", r)
		if rule, _ := b["rule"].(map[string]any); rule["kind"] == "once" && strings.HasPrefix(rule["at"].(string), "2020") {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"That time is already past: pick a later one.","code":"bad_request"}`)
			return
		}
		w.WriteHeader(201)
		io.WriteString(w, scheduleS1+`,"running":false}`)
	})
	mux.HandleFunc("PUT /api/bots/{bot}/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		b := body("update "+r.PathValue("id"), r)
		if b["enabled"] == false {
			io.WriteString(w, `{"id":"s1","bot":"bot-1","enabled":false}`)
			return
		}
		io.WriteString(w, scheduleS1+`,"running":false}`)
	})
	mux.HandleFunc("DELETE /api/bots/{bot}/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.deleted = append(s.deleted, r.PathValue("id"))
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("POST /api/bots/{bot}/schedules/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		if s.running < 0 {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"it is running","code":"busy"}`)
			return
		}
		w.WriteHeader(202)
		io.WriteString(w, scheduleS1+`,"running":true}`)
	})
	s.avatarRoutes(mux, body)
	mux.HandleFunc("GET /api/shares", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, s.sharesOut) })
	s.fakeServer = newFakeServer(t) // sets the environment; its own server is replaced
	s.srv.Config.Handler = mux
	return s
}

func (s *level3Server) avatarRoutes(mux *http.ServeMux, body func(string, *http.Request) map[string]any) {
	mux.HandleFunc("GET /api/bots/{bot}/avatar/prompt", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"prompt":"A profile picture for a personal assistant called \"Ada\"."}`)
	})
	mux.HandleFunc("POST /api/bots/{bot}/avatar/generate", func(w http.ResponseWriter, r *http.Request) {
		if !s.imagesOn {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":"This server makes no pictures.","code":"images_off"}`)
			return
		}
		s.generated = append(s.generated, body("generate", r)["prompt"].(string))
		io.WriteString(w, `{"preview":"pv`+strings.Repeat("x", len(s.generated))+`","mime":"image/png"}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/avatar/preview/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		io.WriteString(w, "\x89PNG "+r.PathValue("id"))
	})
	mux.HandleFunc("POST /api/bots/{bot}/avatar/use", func(w http.ResponseWriter, r *http.Request) {
		if s.goneOnUse {
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"no such preview","code":"not_found"}`)
			return
		}
		s.used = append(s.used, body("use", r)["preview"].(string))
		io.WriteString(w, `{"id":"bot-1","name":"Ada","avatar_version":7}`)
	})
}

func TestSchedulesList(t *testing.T) {
	newLevel3Server(t)
	out, errOut, code := run("schedules")
	if code != 0 || errOut != "" {
		t.Fatalf("code %d, err %q", code, errOut)
	}
	// Times in the server's zone, whatever this machine's is; server text made printable.
	for _, want := range []string{"s1  Ada  on   Daily at 07:30  next 2026-12-20 07:30 EET  last ok 2026-12-19 07:30 EET  Morning news",
		"s2  Ada  off  Every 6 hours  next -  last -  Tidy[2J up the notes"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	out, _, code = run("schedules", "Ada", "--json")
	var got struct {
		Schedules []map[string]any `json:"schedules"`
		Timezone  string           `json:"timezone"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || len(got.Schedules) != 2 || got.Timezone != "Europe/Sofia" || got.Schedules[0]["summary"] != "Daily at 07:30" {
		t.Errorf("json: %v %d\n%s", err, code, out)
	}
	if _, errOut, code := run("schedules", "Nobody"); code != exitError || !strings.Contains(errOut, `no bot named "Nobody"`) {
		t.Errorf("unknown bot: %q (%d)", errOut, code)
	}
}

func TestSchedulesNeedLevel3(t *testing.T) {
	s := newLevel3Server(t)
	s.api = 2
	for _, args := range [][]string{{"schedules"}, {"schedules", "add", "Ada", "--rule", "daily 07:30", "hi"}, {"bots", "avatar", "Ada", "--generate", "--yes"}} {
		if _, errOut, code := run(args...); code != exitError || !strings.Contains(errOut, "the server is too old for this (it needs assistants 0.4.1 or newer)") {
			t.Errorf("%v: %q (%d)", args, errOut, code)
		}
	}
	if len(s.bodies) != 0 || len(s.generated) != 0 {
		t.Errorf("an old server is not asked: %v", s.bodies)
	}
}

func TestSchedulesAddConvertsTheRule(t *testing.T) {
	s := newLevel3Server(t)
	out, errOut, code := run("schedules", "add", "Ada", "--title", "Morning news", "--rule", "weekdays mon,wed 7.30", "--keep", "5", "--disabled", "What", "happened", "overnight?")
	if code != 0 || !strings.Contains(out, "s1  Daily at 07:30, next run 2026-12-20 07:30 EET") {
		t.Fatalf("out %q, err %q (%d)", out, errOut, code)
	}
	b := s.bodies["create"]
	rule, _ := b["rule"].(map[string]any)
	if b["title"] != "Morning news" || b["prompt"] != "What happened overnight?" || b["keep"] != 5.0 || b["enabled"] != false ||
		rule["kind"] != "weekdays" || rule["time"] != "07:30" || len(rule["days"].([]any)) != 2 {
		t.Errorf("body: %v", b)
	}
	run("schedules", "add", "Ada", "--rule", "once 2026-12-24 18:00", "ring")
	if b := s.bodies["create"]; b["rule"].(map[string]any)["at"] != "2026-12-24 18:00" || b["enabled"] != nil || b["keep"] != nil {
		t.Errorf("once body: %v", b) // enabled and keep unsaid: the server's defaults
	}
	for args, want := range map[string]string{
		"add Ada hi":                                 "needs --rule",
		"add Ada --rule sometimes hi":                `"sometimes" is not understood`,
		"add Ada --rule daily":                       "usage:",
		"add Ada --rule hourly --keep 900 hi":        "--keep is a number from 1 to 500",
		"run Ada":                                    "usage:",
		"add Nobody --rule hourly hi":                `no bot named "Nobody"`,
		"add Ada --rule once\x002020-01-01\x0010:00": "usage:",
	} {
		words := strings.Fields(args)
		for i := range words {
			words[i] = strings.ReplaceAll(words[i], "\x00", " ")
		}
		if _, errOut, code := run(append([]string{"schedules"}, words...)...); code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("%q: %q (%d), want %q", args, errOut, code, want)
		}
	}
	// What only the server can know is its sentence, as it is.
	if _, errOut, code := run("schedules", "add", "Ada", "--rule", "once 2020-01-01 10:00", "late"); code != exitError || !strings.Contains(errOut, "That time is already past: pick a later one.") {
		t.Errorf("past: %q (%d)", errOut, code)
	}
}

func TestSchedulesRunWaitsForTheResult(t *testing.T) {
	old := schedulePoll
	schedulePoll = time.Millisecond
	defer func() { schedulePoll = old }()
	s := newLevel3Server(t)
	s.running = 3                                                       // the find before the run, then two polls that still show it running
	out, errOut, code := run("schedules", "run", "Ada", "Morning news") // by its title
	if code != 0 || !strings.HasPrefix(out, "ok  chat chat-7") {
		t.Fatalf("out %q, err %q (%d)", out, errOut, code)
	}
	if s.running != 0 {
		t.Errorf("it polled until the run was over: %d", s.running)
	}
	s.runStatus = "failed"
	if _, errOut, code := run("schedules", "run", "Ada", "s1"); code != exitError || !strings.Contains(errOut, "the run ended as failed: the model's request failed") {
		t.Errorf("failed run: %q (%d)", errOut, code)
	}
	if out, _, code := run("schedules", "run", "Ada", "s1", "--no-wait"); code != 0 || out != "started\n" {
		t.Errorf("no-wait: %q (%d)", out, code)
	}
	s.running = -1
	if _, errOut, code := run("schedules", "run", "Ada", "s1"); code != exitError || !strings.Contains(errOut, "already running or waiting for its turn") {
		t.Errorf("busy: %q (%d)", errOut, code)
	}
}

func TestSchedulesOnOffRm(t *testing.T) {
	s := newLevel3Server(t)
	if out, _, code := run("schedules", "off", "Ada", "s1"); code != 0 || out != "off\n" || s.bodies["update s1"]["enabled"] != false {
		t.Errorf("off: %q (%d) %v", out, code, s.bodies)
	}
	if out, _, code := run("schedules", "on", "Ada", "s1"); code != 0 || out != "on, next run 2026-12-20 07:30 EET\n" || s.bodies["update s1"]["enabled"] != true {
		t.Errorf("on: %q (%d) %v", out, code, s.bodies)
	}
	if out, _, code := run("schedules", "rm", "Ada", "s2"); code != 0 || !strings.Contains(out, "deleted s2.") || len(s.deleted) != 1 {
		t.Errorf("rm: %q (%d) %v", out, code, s.deleted)
	}
	if _, errOut, code := run("schedules", "rm", "Ada", "nope"); code != exitError || !strings.Contains(errOut, "no schedule nope") {
		t.Errorf("rm unknown: %q (%d)", errOut, code)
	}
}

// runIn is run with something typed on stdin.
func runIn(stdin string, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := Main(args, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), code
}

func previewFile(t *testing.T, out string) string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "Preview: ")
	if !ok {
		t.Fatalf("no preview path in %q", out)
	}
	file, _, _ := strings.Cut(rest, "\n")
	return file
}

func TestAvatarGenerateAsksBeforeUsing(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	s := newLevel3Server(t)
	// Without a prompt: the server's suggestion, shown. "again" makes another.
	out, errOut, code := runIn("again\ny\n", "bots", "avatar", "Ada", "--generate")
	if code != 0 || !strings.Contains(out, `Prompt: A profile picture for a personal assistant called "Ada".`) ||
		!strings.Contains(out, "Use this picture? [y/N/again]") || !strings.Contains(out, "Ada has a new picture.") {
		t.Fatalf("out %q, err %q (%d)", out, errOut, code)
	}
	if len(s.generated) != 2 || s.generated[0] != s.generated[1] || len(s.used) != 1 || s.used[0] != "pvxx" {
		t.Errorf("generated %q, used %q", s.generated, s.used)
	}
	if _, err := os.Stat(previewFile(t, out)); !os.IsNotExist(err) {
		t.Error("the preview files are removed at the end")
	}
	// Enter alone (and the end of input) is no.
	s.generated, s.used = nil, nil
	out, _, code = runIn("\n", "bots", "avatar", "Ada", "--generate", "a", "red", "fox")
	if code != 0 || !strings.Contains(out, "not changed") || len(s.used) != 0 || len(s.generated) != 1 || s.generated[0] != "a red fox" {
		t.Errorf("no: %q (%d) generated %q used %q", out, code, s.generated, s.used)
	}
}

func TestAvatarGenerateYesAndRefusals(t *testing.T) {
	s := newLevel3Server(t)
	out, _, code := run("bots", "avatar", "Ada", "--generate", "a red fox", "--yes")
	if code != 0 || strings.Contains(out, "Use this picture?") || len(s.used) != 1 || s.used[0] != "pvx" {
		t.Errorf("yes: %q (%d) used %q", out, code, s.used)
	}
	s.goneOnUse = true
	if _, errOut, code := run("bots", "avatar", "Ada", "--generate", "x", "--yes"); code != exitError || !strings.Contains(errOut, "the preview is gone") {
		t.Errorf("gone: %q (%d)", errOut, code)
	}
	s.imagesOn = false
	n := len(s.generated)
	if _, errOut, code := run("bots", "avatar", "Ada", "--generate", "x", "--yes"); code != exitError || !strings.Contains(errOut, "this server makes no pictures") || len(s.generated) != n {
		t.Errorf("images off: %q (%d)", errOut, code)
	}
	if _, _, code := run("bots", "edit", "Ada", "--generate"); code != exitUsage {
		t.Errorf("--generate belongs to avatar: %d", code)
	}
}

func TestBotsImagesFlags(t *testing.T) {
	s := newLevel3Server(t)
	if _, errOut, code := run("bots", "edit", "Ada", "--images"); code != 0 || errOut != "" || s.patches[0]["images"] != true {
		t.Errorf("--images: %q (%d) %v", errOut, code, s.patches)
	}
	if _, _, code := run("bots", "edit", "Ada", "--no-images"); code != 0 || s.patches[1]["images"] != false {
		t.Errorf("--no-images: (%d) %v", code, s.patches)
	}
	if _, _, code := run("bots", "create", "New", "--images"); code != 0 || s.bodies["create bot"]["images"] != true {
		t.Errorf("create --images: (%d) %v", code, s.bodies["create bot"])
	}
	s.imagesOn = false // saved all the same, with a word about it
	if _, errOut, code := run("bots", "edit", "Ada", "--images"); code != 0 || !strings.Contains(errOut, "this server makes no pictures") || s.patches[2]["images"] != true {
		t.Errorf("--images without an image model: %q (%d)", errOut, code)
	}
}

func TestSharesNameTheBot(t *testing.T) {
	s := newLevel3Server(t)
	s.sharesOut = `{"shares":[{"id":"s1","path":"/s/s1","title":"Newest","bot_name":"Ada","created":"2026-12-19T10:00:00Z","messages":2},
		{"id":"s2","path":"/s/s2","title":"Old","created":"2026-12-19T10:00:00Z","messages":1}]}`
	out, _, code := run("shares")
	if code != 0 || !strings.Contains(out, "/s/s1  Newest  (Ada)\n") || !strings.Contains(out, "/s/s2  Old\n") {
		t.Errorf("shares: %q (%d)", out, code)
	}
}

// pngFile writes a small picture and returns its path.
func pngFile(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	file := filepath.Join(t.TempDir(), "face.png")
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// `bots create` takes the picture too: from a file or from a prompt,
// set right after the bot is made.
func TestBotsCreateWithAPicture(t *testing.T) {
	s := newLevel3Server(t)
	out, errOut, code := run("bots", "create", "New", "--avatar", pngFile(t), "--thinking", "low")
	if code != 0 || !strings.Contains(out, "bot-2  New is ready.") || !strings.Contains(out, "New has a new picture.") {
		t.Fatalf("create --avatar: %q %q (%d)", out, errOut, code)
	}
	if len(s.avatars) != 1 || !strings.HasPrefix(s.avatars[0], "bot-2 ") || s.bodies["create bot"]["thinking"] != "low" {
		t.Errorf("stored %v, created with %v", s.avatars, s.bodies["create bot"])
	}
	// From a prompt: the new bot's own routes, the preview used at once with --yes.
	out, _, code = run("bots", "create", "New", "--avatar-prompt", "a red fox", "--yes")
	if code != 0 || len(s.generated) != 1 || s.generated[0] != "a red fox" || len(s.used) != 1 || !strings.Contains(out, "has a new picture") {
		t.Errorf("create --avatar-prompt: %q (%d) generated %q used %q", out, code, s.generated, s.used)
	}
	// Without --yes it asks, as `bots avatar --generate` does; a no keeps the bot.
	out, _, code = runIn("n\n", "bots", "create", "New", "--avatar-prompt", "")
	if code != 0 || !strings.Contains(out, "Use this picture?") || !strings.Contains(out, "not changed") || len(s.used) != 1 {
		t.Errorf("asked: %q (%d)", out, code)
	}
	// edit has the same two flags, and needs no other change.
	out, _, code = run("bots", "edit", "Ada", "--avatar", pngFile(t))
	if code != 0 || len(s.avatars) != 2 || !strings.HasPrefix(s.avatars[1], "bot-1 ") || strings.Contains(out, "no changes") || len(s.patches) != 0 {
		t.Errorf("edit --avatar: %q (%d) %v", out, code, s.avatars)
	}
}

// What cannot become a picture is refused before the bot is made; a
// picture the server refuses afterwards leaves the bot, and says so.
func TestBotsCreatePictureFailures(t *testing.T) {
	s := newLevel3Server(t)
	notAPicture := filepath.Join(t.TempDir(), "notes.txt")
	_ = os.WriteFile(notAPicture, []byte("hello"), 0o600)
	for _, args := range [][]string{
		{"bots", "create", "New", "--avatar", notAPicture},
		{"bots", "create", "New", "--avatar", filepath.Join(t.TempDir(), "missing.png")},
		{"bots", "create", "New", "--avatar", pngFile(t), "--avatar-prompt", "x"},
	} {
		if _, errOut, code := run(args...); code == 0 || s.made != 0 {
			t.Errorf("%v: exit %d, %d bots made, %q", args[3:], code, s.made, errOut)
		}
	}
	s.imagesOn = false
	if _, errOut, code := run("bots", "create", "New", "--avatar-prompt", "x", "--yes"); code != exitError || s.made != 0 || !strings.Contains(errOut, "this server makes no pictures") {
		t.Errorf("a prompt on a server without pictures: %q (%d), %d made", errOut, code, s.made)
	}
	s.refusePicture = true
	out, errOut, code := run("bots", "create", "New", "--avatar", pngFile(t))
	if code != exitError || s.made != 1 || !strings.Contains(out, "bot-2  New is ready.") ||
		!strings.Contains(errOut, "the bot bot-2 was created, but its picture was not set") || !strings.Contains(errOut, "The avatar is not a picture.") {
		t.Errorf("a refused picture: %q %q (%d), %d made", out, errOut, code, s.made)
	}
}
