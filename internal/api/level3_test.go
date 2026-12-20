package api

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/sessions"
)

// fakePictures plays the model proxy's picture path.
type fakePictures struct {
	off     bool
	err     error
	prompts []string
	aspects []string
}

func (f *fakePictures) Images() llmproxy.ImageInfo {
	return llmproxy.ImageInfo{Enabled: !f.off, Model: "maker/pictures", Used: int64(len(f.prompts)), Limit: 20}
}

func (f *fakePictures) GenerateImage(_ context.Context, prompt, aspect string) ([]byte, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	f.prompts, f.aspects = append(f.prompts, prompt), append(f.aspects, aspect)
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 640, 480)))
	return buf.Bytes(), "image/png", nil
}

func TestInfoLevel3(t *testing.T) {
	e := newEnv(t)
	e.server.Pictures = &fakePictures{}
	var info struct {
		API      int
		Timezone string
		Images   llmproxy.ImageInfo
		Usage    map[string]any
		Limits   map[string]float64
	}
	e.do("GET", "/api/info", nil, &info)
	if info.API != 7 || info.Timezone != "UTC" || !info.Images.Enabled || info.Images.Model != "maker/pictures" || info.Images.Limit != 20 {
		t.Errorf("info: %+v", info)
	}
	if _, ok := info.Usage["images"]; !ok {
		t.Errorf("usage has no images: %v", info.Usage)
	}
	if _, ok := info.Limits["images"]; !ok {
		t.Errorf("limits has no images: %v", info.Limits)
	}
	// Without a way to make pictures the block is there and says so.
	e.server.Pictures = nil
	e.do("GET", "/api/info", nil, &info)
	if info.Images.Enabled {
		t.Errorf("images without a maker: %+v", info.Images)
	}
}

// A bot's "images" switch is a profile field like "web": off unless set,
// changed with PATCH, and it reaches pi's start only where the server
// can make pictures.
func TestBotImagesSwitch(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	if b.Images {
		t.Fatal("images is on for a new bot")
	}
	if code := e.do("PATCH", "/api/bots/"+b.ID, map[string]any{"images": true}, &b); code != 200 || !b.Images || b.Name != "Ada" {
		t.Fatalf("patch: %d %+v", code, b)
	}
}

func TestSchedulesAPI(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	base := "/api/bots/" + b.ID + "/schedules"
	var made struct {
		ID, Bot, Title, Prompt, Summary string
		BotName                         string `json:"bot_name"`
		Rule                            map[string]any
		Enabled, Running                bool
		Keep, Failures                  int
		NextRun                         *time.Time `json:"next_run"`
	}
	body := map[string]any{"title": "Morning news", "prompt": "What is new today?", "rule": map[string]any{"kind": "daily", "time": "7:30"}}
	if code := e.do("POST", base, body, &made); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if made.ID == "" || made.Bot != b.ID || made.BotName != "News" || !made.Enabled || made.Keep != 30 || made.Summary != "Daily at 07:30" ||
		made.Rule["time"] != "07:30" || made.NextRun == nil || made.NextRun.Before(time.Now()) {
		t.Fatalf("created: %+v", made)
	}
	var list struct {
		Schedules []map[string]any
		Timezone  string
		Now       time.Time
		MaxPerBot int `json:"max_per_bot"`
	}
	for _, path := range []string{base, "/api/schedules"} {
		list.Schedules = nil
		if code := e.do("GET", path, nil, &list); code != 200 || len(list.Schedules) != 1 || list.Timezone != "UTC" || list.MaxPerBot != 20 || list.Now.IsZero() {
			t.Errorf("%s: %d %+v", path, code, list)
		}
	}
	// An edit changes the fields sent and nothing else.
	made.NextRun = nil
	if code := e.do("PUT", base+"/"+made.ID, map[string]any{"enabled": false}, &made); code != 200 || made.Enabled || made.NextRun != nil || made.Title != "Morning news" {
		t.Errorf("switched off: %d %+v", code, made)
	}
	var fault struct{ Error, Code string }
	for name, c := range map[string]struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		"no rule":      {"POST", base, map[string]any{"prompt": "x"}, 400, "bad_request"},
		"bad rule":     {"POST", base, map[string]any{"prompt": "x", "rule": map[string]any{"kind": "daily", "time": "noon"}}, 400, "bad_request"},
		"unknown":      {"PUT", base + "/nope", map[string]any{"title": "x"}, 404, "not_found"},
		"other bot":    {"DELETE", "/api/bots/" + e.bot("Other").ID + "/schedules/" + made.ID, nil, 404, "not_found"},
		"no such bot":  {"POST", "/api/bots/11111111-2222-4333-8444-555555555555/schedules", body, 404, "not_found"},
		"run, unknown": {"POST", base + "/nope/run", nil, 404, "not_found"},
	} {
		if code := e.do(c.method, c.path, c.body, &fault); code != c.status || fault.Code != c.code || fault.Error == "" {
			t.Errorf("%s: %d %+v", name, code, fault)
		}
	}
	// What is wrong is said so that it can be fixed, without Go's prefixes.
	e.do("POST", base, map[string]any{"prompt": "x", "rule": map[string]any{"kind": "weekdays", "time": "07:30"}}, &fault)
	// A whole sentence, fit to show as it is.
	if !strings.HasPrefix(fault.Error, "A weekdays rule needs at least one day") || !strings.HasSuffix(fault.Error, ".") {
		t.Errorf("error text: %q", fault.Error)
	}
	// Run now: taken at once, shown as running, refused a second time.
	if code := e.do("POST", base+"/"+made.ID+"/run", nil, &made); code != http.StatusAccepted || !made.Running {
		t.Errorf("run now: %d %+v", code, made)
	}
	if code := e.do("POST", base+"/"+made.ID+"/run", nil, &fault); code != 409 || fault.Code != "busy" {
		t.Errorf("run now, twice: %d %+v", code, fault)
	}
	// Deleting the bot deletes its schedules.
	if code := e.do("DELETE", "/api/bots/"+b.ID, nil, nil); code != 200 {
		t.Fatalf("delete bot: %d", code)
	}
	if code := e.do("GET", "/api/schedules", nil, &list); code != 200 || len(list.Schedules) != 0 {
		t.Errorf("after the bot was deleted: %d schedules", len(list.Schedules))
	}
}

// A chat a schedule made says so; deleting it forgets that.
func TestScheduledByInChatInfo(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	e.chatFile(b.ID, chatA, "Morning news · 19 Dec 07:30", "", time.Now().Add(-time.Minute))
	e.chatFile(b.ID, chatB, "Other", "", time.Now().Add(-time.Minute))
	var made struct{ ID string }
	e.do("POST", "/api/bots/"+b.ID+"/schedules", map[string]any{"title": "Morning news", "prompt": "x", "rule": map[string]any{"kind": "hours", "hours": 1}}, &made)
	sch, _ := e.server.Schedules.Get(b.ID, made.ID)
	e.server.Schedules.NoteChat(sch, chatA, time.Now())
	var list struct{ Chats []map[string]any }
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	by := map[string]any{}
	for _, c := range list.Chats {
		by[c["id"].(string)] = c["scheduled_by"]
	}
	if by[chatA] != made.ID || by[chatB] != nil {
		t.Errorf("scheduled_by: %v", by)
	}
	var info map[string]any
	e.do("GET", "/api/bots/"+b.ID+"/chats/"+chatA, nil, &info)
	if info["scheduled_by"] != made.ID || info["scheduled_title"] != "Morning news" {
		t.Errorf("chat info: %v", info)
	}
	// The title is the one of the run: it outlives a rename and the
	// schedule itself.
	e.do("PUT", "/api/bots/"+b.ID+"/schedules/"+made.ID, map[string]any{"title": "Evening news"}, nil)
	e.do("DELETE", "/api/bots/"+b.ID+"/schedules/"+made.ID, nil, nil)
	info = nil
	e.do("GET", "/api/bots/"+b.ID+"/chats/"+chatA, nil, &info)
	if info["scheduled_by"] != made.ID || info["scheduled_title"] != "Morning news" {
		t.Errorf("chat info after the schedule was deleted: %v", info)
	}
	e.do("DELETE", "/api/bots/"+b.ID+"/chats/"+chatA, nil, nil)
	if got := e.server.Schedules.ScheduledBy(chatA); got != "" {
		t.Errorf("a deleted chat is still on record: %q", got)
	}
}

// A result chat the person answered in is theirs: retention asks.
func TestContinuedChat(t *testing.T) {
	e := newEnv(t)
	b := e.bot("News")
	// chatFile's chats hold two messages of the user's; a result holds one.
	e.chatFile(b.ID, chatB, "Result", "and then?", time.Now())
	result := filepath.Join(e.home, sessions.Dir(b.ID), "2026-12-18T10-00-00-000Z_"+chatA+".jsonl")
	lines := `{"type":"session","version":3,"id":"` + chatA + `","timestamp":"2026-12-18T10:00:00.000Z"}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"What is new?"}]}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-18T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Nothing."}]}}
`
	if err := os.WriteFile(result, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	if e.server.continued(b.ID, chatA) || !e.server.continued(b.ID, chatB) {
		t.Error("continued: want false for the untouched result and true for the answered one")
	}
}

func TestAvatarFromAPrompt(t *testing.T) {
	e := newEnv(t)
	pics := &fakePictures{}
	e.server.Pictures = pics
	b, err := e.server.Bots.Update(e.bot("Ada").ID, func(b *bots.Bot) { b.Persona = "You are a patient maths tutor." })
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/bots/" + b.ID + "/avatar"
	var suggested struct{ Prompt string }
	if code := e.do("GET", base+"/prompt", nil, &suggested); code != 200 || !strings.Contains(suggested.Prompt, `"Ada"`) ||
		!strings.Contains(suggested.Prompt, "patient maths tutor") {
		t.Fatalf("suggested prompt: %d %q", code, suggested.Prompt)
	}
	var gen struct{ Preview, Mime string }
	if code := e.do("POST", base+"/generate", map[string]string{"prompt": suggested.Prompt}, &gen); code != 200 || gen.Preview == "" || gen.Mime != "image/png" {
		t.Fatalf("generate: %d %+v", code, gen)
	}
	if pics.aspects[0] != "square" || pics.prompts[0] != suggested.Prompt {
		t.Errorf("asked for %q, %q", pics.aspects[0], pics.prompts[0])
	}
	// Nothing is stored yet; the preview is the avatar-to-be.
	if got, _ := e.server.Bots.Get(b.ID); got.AvatarVersion != 0 {
		t.Error("generating stored an avatar")
	}
	resp, body := e.get(base+"/preview/"+gen.Preview, true)
	cfg, perr := png.DecodeConfig(strings.NewReader(body))
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || perr != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("preview: %d %s %v %+v", resp.StatusCode, resp.Header.Get("Content-Type"), perr, cfg)
	}
	if resp, _ := e.get(base+"/preview/"+gen.Preview, false); resp.StatusCode != 401 {
		t.Errorf("preview without the password: %d", resp.StatusCode)
	}
	other := e.bot("Other")
	if resp, _ := e.get("/api/bots/"+other.ID+"/avatar/preview/"+gen.Preview, true); resp.StatusCode != 404 {
		t.Errorf("another bot's preview: %d", resp.StatusCode)
	}
	var used bots.Bot
	if code := e.do("POST", base+"/use", map[string]string{"preview": gen.Preview}, &used); code != 200 || used.AvatarVersion == 0 {
		t.Fatalf("use: %d %+v", code, used)
	}
	if !bytes.Equal(e.server.Bots.Avatar(b.ID), []byte(body)) {
		t.Error("the stored avatar is not the preview")
	}
	var fault struct{ Error, Code string }
	if code := e.do("POST", base+"/use", map[string]string{"preview": "gone"}, &fault); code != 404 || fault.Code != "not_found" {
		t.Errorf("an unknown preview: %d %+v", code, fault)
	}
}

func TestAvatarGenerationErrors(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	path := "/api/bots/" + b.ID + "/avatar/generate"
	var fault struct{ Error, Code string }
	if code := e.do("POST", path, map[string]string{"prompt": "x"}, &fault); code != 403 || fault.Code != "images_off" {
		t.Errorf("without a maker: %d %+v", code, fault)
	}
	pics := &fakePictures{err: &llmproxy.ImageError{Code: "image_limit", Status: 429, Message: "The daily limit of 20 pictures is used up."}}
	e.server.Pictures = pics
	if code := e.do("POST", path, map[string]string{"prompt": "x"}, &fault); code != 429 || fault.Code != "image_limit" || !strings.Contains(fault.Error, "20 pictures") {
		t.Errorf("at the cap: %d %+v", code, fault)
	}
	if code := e.do("POST", "/api/bots/11111111-2222-4333-8444-555555555555/avatar/generate", map[string]string{"prompt": "x"}, &fault); code != 404 {
		t.Errorf("a bot that does not exist: %d", code)
	}
}

// Previews are few and short-lived.
func TestPreviewsAreBounded(t *testing.T) {
	var p previews
	first := p.add("bot", []byte("1"))
	for i := 0; i < maxPreviews; i++ {
		p.add("bot", []byte("x"))
	}
	if p.get("bot", first) != nil || len(p.list) != maxPreviews {
		t.Errorf("%d previews kept, the oldest still there: %v", len(p.list), p.get("bot", first) != nil)
	}
	last := p.add("bot", []byte("last"))
	p.list[len(p.list)-1].made = time.Now().Add(-previewTTL - time.Second)
	if p.get("bot", last) != nil {
		t.Error("a preview outlived its time")
	}
}

func TestShareInfoNamesTheBot(t *testing.T) {
	e, botID, _ := shareEnv(t)
	var made map[string]any
	if code := e.do("POST", "/api/shares", map[string]any{"bot": botID, "chat": chatA}, &made); code != 201 {
		t.Fatalf("share: %d", code)
	}
	b, _ := e.server.Bots.Get(botID)
	if made["bot_name"] != b.Name || b.Name == "" {
		t.Errorf("bot_name = %v, want %q", made["bot_name"], b.Name)
	}
	var list struct{ Shares []map[string]any }
	e.do("GET", "/api/shares", nil, &list)
	if len(list.Shares) != 1 || list.Shares[0]["bot_name"] != b.Name {
		t.Errorf("list: %v", list.Shares)
	}
}

// A picture for a bot that is still a form (level 5): the prompt is
// suggested from what the form holds, the preview belongs to no bot,
// and the client stores it with PUT …/avatar once the bot exists.
func TestAvatarBeforeTheBotExists(t *testing.T) {
	e := newEnv(t)
	pics := &fakePictures{}
	e.server.Pictures = pics
	var suggested struct{ Prompt string }
	draft := map[string]string{"name": "Ada", "persona": "You are a patient maths tutor."}
	if code := e.do("POST", "/api/avatar/prompt", draft, &suggested); code != 200 || !strings.Contains(suggested.Prompt, `"Ada"`) ||
		!strings.Contains(suggested.Prompt, "patient maths tutor") {
		t.Fatalf("suggested prompt: %d %q", code, suggested.Prompt)
	}
	if code := e.do("POST", "/api/avatar/prompt", map[string]string{}, &suggested); code != 200 || !strings.Contains(suggested.Prompt, `"Assistant"`) {
		t.Errorf("the prompt of a form without a name: %d %q", code, suggested.Prompt)
	}
	if code := e.do("POST", "/api/avatar/prompt", map[string]string{"persona": "You are concise."}, &suggested); code != 200 ||
		!strings.Contains(suggested.Prompt, `"Assistant"`) || strings.Contains(suggested.Prompt, `"Assistant", the user's`) {
		t.Errorf("a persona alone must stay neutral: %d %q", code, suggested.Prompt)
	}
	var gen struct{ Preview, Mime string }
	if code := e.do("POST", "/api/avatar/generate", map[string]string{"prompt": "a fox"}, &gen); code != 200 || gen.Preview == "" || gen.Mime != "image/png" {
		t.Fatalf("generate: %d %+v", code, gen)
	}
	if len(pics.prompts) != 1 || pics.prompts[0] != "a fox" || pics.aspects[0] != "square" {
		t.Errorf("asked for %v, %v", pics.prompts, pics.aspects)
	}
	resp, body := e.get("/api/avatar/preview/"+gen.Preview, true)
	cfg, perr := png.DecodeConfig(strings.NewReader(body))
	if resp.StatusCode != 200 || perr != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("preview: %d %v %+v", resp.StatusCode, perr, cfg)
	}
	if resp, _ := e.get("/api/avatar/preview/"+gen.Preview, false); resp.StatusCode != 401 {
		t.Errorf("preview without the password: %d", resp.StatusCode)
	}
	// It is no bot's preview, and a bot's is not served without the bot.
	b := e.bot("Ada")
	if resp, _ := e.get("/api/bots/"+b.ID+"/avatar/preview/"+gen.Preview, true); resp.StatusCode != 404 {
		t.Errorf("the draft preview under a bot: %d", resp.StatusCode)
	}
	var own struct{ Preview string }
	e.do("POST", "/api/bots/"+b.ID+"/avatar/generate", map[string]string{"prompt": "x"}, &own)
	if resp, _ := e.get("/api/avatar/preview/"+own.Preview, true); resp.StatusCode != 404 {
		t.Errorf("a bot's preview without the bot: %d", resp.StatusCode)
	}
	// The same refusals as for a bot: the cap, a server without pictures.
	var fault struct{ Error, Code string }
	e.server.Pictures = &fakePictures{off: true}
	if code := e.do("POST", "/api/avatar/generate", map[string]string{"prompt": "x"}, &fault); code != 403 || fault.Code != "images_off" {
		t.Errorf("without pictures: %d %+v", code, fault)
	}
}

// Everything PATCH takes, POST takes too: a client creates a bot with
// all its settings in one request.
func TestCreateBotWithEverything(t *testing.T) {
	e := newEnv(t)
	profile := map[string]any{"name": "Ada", "persona": "Short answers.", "model": "p/m", "thinking": "high", "web": true, "images": true,
		"skills": []string{"bots"}, "disabled_tools": []string{"bash"}, "accent": "#0e9f8e"}
	var made bots.Bot
	if code := e.do("POST", "/api/bots", profile, &made); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if made.Persona != "Short answers." || made.Model != "p/m" || made.Thinking != "high" || !made.Web || !made.Images ||
		len(made.Skills) != 1 || len(made.DisabledTools) != 1 || made.Accent != "#0e9f8e" {
		t.Errorf("created: %+v", made)
	}
}

// TestBotRole: a bot may have a role beside its name. It is one short
// line, it can be cleared, a bot without one keeps working, and it
// travels wherever the name does.
func TestBotRole(t *testing.T) {
	e := newEnv(t)
	var made bots.Bot
	if code := e.do("POST", "/api/bots", map[string]any{"name": "Dr. Lagos", "role": "  Nutritionist "}, &made); code != 201 || made.Role != "Nutritionist" {
		t.Fatalf("create: %d %+v", code, made)
	}
	var plain bots.Bot
	if code := e.do("POST", "/api/bots", map[string]any{"name": "Ada"}, &plain); code != 201 || plain.Role != "" {
		t.Fatalf("a bot without a role: %d %+v", code, plain)
	}
	for _, bad := range []string{strings.Repeat("x", 41), "two\nlines", "bell\a"} {
		if code := e.do("PATCH", "/api/bots/"+made.ID, map[string]any{"role": bad}, nil); code != 400 {
			t.Errorf("role %q: %d", bad, code)
		}
	}
	// Another field leaves the role alone; "" clears it.
	if e.do("PATCH", "/api/bots/"+made.ID, map[string]any{"thinking": "low"}, &made); made.Role != "Nutritionist" {
		t.Errorf("a change of another field lost the role: %+v", made)
	}
	var list struct{ Bots []bots.Bot }
	e.do("GET", "/api/bots", nil, &list)
	found := false
	for _, b := range list.Bots {
		found = found || (b.ID == made.ID && b.Role == "Nutritionist")
	}
	if !found {
		t.Errorf("the list has no role: %+v", list.Bots)
	}
	var prompt struct{ Prompt string }
	if e.do("POST", "/api/avatar/prompt", map[string]string{"name": "Dr. Lagos", "role": "Nutritionist"}, &prompt); !strings.Contains(prompt.Prompt, "Nutritionist") {
		t.Errorf("the picture's prompt does not know the role: %q", prompt.Prompt)
	}
	if e.do("PATCH", "/api/bots/"+made.ID, map[string]any{"role": ""}, &made); made.Role != "" {
		t.Errorf("the role was not cleared: %+v", made)
	}
	if bots.Label("Dr. Lagos", "Nutritionist") != "Dr. Lagos · Nutritionist" || bots.Label("Ada", "") != "Ada" {
		t.Error("Label")
	}
}
