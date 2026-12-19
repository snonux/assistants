package llmproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// imageProvider is a fake OpenRouter for pictures: it records the
// bodies it gets and answers with what answer returns.
type imageProvider struct {
	*httptest.Server
	mu     sync.Mutex
	bodies [][]byte
	answer func() (int, string)
}

func jpegPicture(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func pictureAnswer(url, usage string) string {
	return `{"choices":[{"message":{"content":null,"images":[{"type":"image_url","image_url":{"url":"` + url + `"}}]}}],"usage":` + usage + `}`
}

func newImageProvider(t *testing.T) *imageProvider {
	ip := &imageProvider{}
	good := pictureAnswer(jpegPicture(t, 8, 6), `{"total_tokens":1132,"cost":0.0336}`)
	ip.answer = func() (int, string) { return 200, good }
	ip.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ip.mu.Lock()
		ip.bodies = append(ip.bodies, body)
		status, answer := ip.answer()
		ip.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(ip.Close)
	return ip
}

func imageProxy(t *testing.T, up *imageProvider, limits Limits) *Proxy {
	return New(Config{OpenRouterKey: "sk-or", OpenRouterURL: up.URL + "/api", ImageModel: "maker/pictures",
		Limits: limits, StateFile: filepath.Join(t.TempDir(), "usage.json")})
}

func postImage(p *Proxy, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest("POST", ImagePath, strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func errorCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// The upstream request is built by the proxy: whatever the caller adds
// to its body (a model, a count, an address) does not reach it.
func TestImageUpstreamBodyIsTheProxys(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{})
	rec, out := postImage(p, `{"prompt":"a red bicycle","aspect":"Wide","model":"dear/model","models":["dear/model"],
		"n":4,"image_url":"http://169.254.169.254/","url":"http://evil.example/","modalities":["text"],"size":"8192x8192","Model":"dear/model"}`)
	if rec.Code != 200 || out["mime"] != "image/jpeg" {
		t.Fatalf("answer %d %s", rec.Code, rec.Body.String())
	}
	raw, err := base64.StdEncoding.DecodeString(out["data"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw)); err != nil || cfg.Width != 8 || cfg.Height != 6 {
		t.Fatalf("the answer is not the picture: %v %+v", err, cfg)
	}
	var sent map[string]any
	if err := json.Unmarshal(up.bodies[0], &sent); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"model": true, "modalities": true, "messages": true, "image_config": true, "usage": true}
	for k := range sent {
		if !want[k] {
			t.Errorf("the upstream body has a field of the caller's: %q", k)
		}
	}
	if sent["model"] != "maker/pictures" {
		t.Errorf("model = %v", sent["model"])
	}
	if got := sent["image_config"].(map[string]any)["aspect_ratio"]; got != "16:9" {
		t.Errorf("aspect_ratio = %v", got)
	}
	if strings.Contains(string(up.bodies[0]), "evil.example") || strings.Contains(string(up.bodies[0]), "169.254") {
		t.Errorf("an address reached the provider: %s", up.bodies[0])
	}
	if u := p.Usage(); u.Images != 1 || u.CostUSD != 0.0336 || u.Tokens != 1132 || u.Requests != 1 {
		t.Errorf("usage = %+v", u)
	}
}

func TestImageValidation(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{})
	for name, body := range map[string]string{
		"no prompt":   `{"aspect":"square"}`,
		"long prompt": `{"prompt":"` + strings.Repeat("a", MaxImagePrompt+1) + `"}`,
		"bad aspect":  `{"prompt":"x","aspect":"8192x8192"}`,
		"not JSON":    `prompt=x`,
	} {
		if rec, out := postImage(p, body); rec.Code != 400 || errorCode(out) != "bad_request" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if len(up.bodies) != 0 || p.Usage().Images != 0 {
		t.Errorf("a refused request reached the provider or was counted: %d, %+v", len(up.bodies), p.Usage())
	}
	// Only POST on exactly this path is the route.
	req := httptest.NewRequest("GET", ImagePath, nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("GET: %d", rec.Code)
	}
}

// An address instead of a picture is not fetched; an answer without a
// picture is a refusal; neither is counted as a picture.
func TestImageAnswersThatAreNoPicture(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{})
	cases := map[string]struct {
		status int
		answer string
		code   string
	}{
		"a URL":        {200, pictureAnswer("https://cdn.example/x.png", `{}`), "refused"},
		"no image":     {200, `{"choices":[{"message":{"content":"I cannot draw that."}}],"usage":{"cost":0.001}}`, "refused"},
		"not an image": {200, pictureAnswer("data:image/png;base64,"+base64.StdEncoding.EncodeToString([]byte("<svg/>")), `{}`), "upstream"},
		"moderation":   {403, `{"error":{"message":"flagged, key sk-or"}}`, "refused"},
		"server error": {500, `oops`, "upstream"},
	}
	for name, c := range cases {
		up.answer = func() (int, string) { return c.status, c.answer }
		rec, out := postImage(p, `{"prompt":"x"}`)
		if errorCode(out) != c.code || rec.Code < 400 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "http") || strings.Contains(rec.Body.String(), "sk-or") {
			t.Errorf("%s: the answer carries an address or the provider's text: %s", name, rec.Body.String())
		}
	}
	if u := p.Usage(); u.Images != 0 || u.CostUSD != 0.001 {
		t.Errorf("usage = %+v, want no pictures and the one reported cost", u)
	}
}

func TestImageCaps(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{Images: 2})
	p.now = func() time.Time { return time.Date(2026, 12, 19, 18, 48, 0, 0, time.UTC) }
	for i := 0; i < 2; i++ {
		if rec, _ := postImage(p, `{"prompt":"x"}`); rec.Code != 200 {
			t.Fatalf("picture %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec, out := postImage(p, `{"prompt":"x"}`)
	msg, _ := out["error"].(map[string]any)["message"].(string)
	if rec.Code != 429 || errorCode(out) != "image_limit" || !strings.Contains(msg, "2 pictures") || !strings.Contains(msg, "in 5 h 12 min") {
		t.Errorf("over the cap: %d %s", rec.Code, rec.Body.String())
	}
	if len(up.bodies) != 2 {
		t.Errorf("%d requests reached the provider, want 2", len(up.bodies))
	}
	// The next day starts again.
	p.now = func() time.Time { return time.Date(2026, 12, 20, 0, 1, 0, 0, time.UTC) }
	if rec, _ := postImage(p, `{"prompt":"x"}`); rec.Code != 200 {
		t.Errorf("next day: %d", rec.Code)
	}
	if info := p.Images(); !info.Enabled || info.Used != 1 || info.Limit != 2 || info.Model != "maker/pictures" {
		t.Errorf("info = %+v", info)
	}
}

// The money cap stops pictures too, and an answer that names no cost is
// charged an estimate, so leaving it out does not get past the cap.
func TestImageMoneyCap(t *testing.T) {
	up := newImageProvider(t)
	noCost := pictureAnswer(jpegPicture(t, 4, 4), `{}`)
	up.answer = func() (int, string) { return 200, noCost }
	p := imageProxy(t, up, Limits{CostUSD: 0.07})
	for i, want := range []int{200, 200, 429} {
		rec, out := postImage(p, `{"prompt":"x"}`)
		if rec.Code != want {
			t.Fatalf("picture %d: %d %s", i, rec.Code, rec.Body.String())
		}
		if want == 429 && errorCode(out) != "cost_limit" {
			t.Errorf("code = %s", errorCode(out))
		}
	}
	if u := p.Usage(); u.CostUSD != 2*imageEstimateUSD || u.Images != 2 {
		t.Errorf("usage = %+v", u)
	}
}

// One at a time: a second request waits for the first, and is told to
// come back when its caller gives up before that.
func TestImageOneInFlight(t *testing.T) {
	up := newImageProvider(t)
	release := make(chan struct{})
	good := pictureAnswer(jpegPicture(t, 4, 4), `{}`)
	up.answer = func() (int, string) { <-release; return 200, good }
	p := imageProxy(t, up, Limits{})
	first := make(chan error, 1)
	go func() { _, _, err := p.GenerateImage(context.Background(), "x", ""); first <- err }()
	for len(p.imageSlot) == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, _, err := p.GenerateImage(ctx, "y", "")
	if ie, ok := err.(*ImageError); !ok || ie.Code != "busy" {
		t.Errorf("second request: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("first request: %v", err)
	}
	if n := p.Usage().Images; n != 1 {
		t.Errorf("%d pictures counted, want 1", n)
	}
}

// A JPEG stays a JPEG (a photograph as PNG is ten times the size);
// anything else that is a picture becomes a PNG.
func TestImageTypes(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{})
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5, 7))); err != nil {
		t.Fatal(err)
	}
	asPNG := pictureAnswer("data:image/png;base64,"+base64.StdEncoding.EncodeToString(buf.Bytes()), `{}`)
	up.answer = func() (int, string) { return 200, asPNG }
	data, mime, err := p.GenerateImage(context.Background(), "x", "tall")
	if err != nil || mime != "image/png" {
		t.Fatalf("%v, %s", err, mime)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 5 || cfg.Height != 7 {
		t.Errorf("PNG: %v %+v", err, cfg)
	}
}

// Without a model (or without the key) the route does not exist.
func TestImageRouteOff(t *testing.T) {
	up := newImageProvider(t)
	for name, cfg := range map[string]Config{
		"no model": {OpenRouterKey: "sk-or", OpenRouterURL: up.URL},
		"no key":   {OllamaKey: "sk-ol", ImageModel: "maker/pictures"},
	} {
		p := New(cfg)
		if rec, _ := postImage(p, `{"prompt":"x"}`); rec.Code != 403 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if p.Images().Enabled {
			t.Errorf("%s: reported as enabled", name)
		}
	}
	if len(up.bodies) != 0 {
		t.Error("a request reached the provider")
	}
}

// A request a web page made a browser send is refused before the route.
func TestImageRouteRefusesPages(t *testing.T) {
	up := newImageProvider(t)
	p := imageProxy(t, up, Limits{})
	req := httptest.NewRequest("POST", ImagePath, strings.NewReader(`{"prompt":"x"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8081")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 403 || len(up.bodies) != 0 {
		t.Errorf("a page's request: %d, %d upstream", rec.Code, len(up.bodies))
	}
}
