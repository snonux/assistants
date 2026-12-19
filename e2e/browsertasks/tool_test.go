//go:build e2e

package browsertasks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/browser"
	"github.com/snonux/assistants/internal/browser/fixture"
)

// daemon is the browser daemon's API as the server will use it.
type daemon struct {
	url, token string
	http       *http.Client
}

func (d *daemon) do(method, path string, body any, out any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, d.url+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	if out != nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			return resp, fmt.Errorf("%s %s: http %d: %s", method, path, resp.StatusCode, b)
		}
		return resp, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp, nil
}

// tool is the `browser` tool as the model sees it. It plays the part
// the server will play in front of the daemon: it forwards the model's
// call, answers a confirmation (here always yes, and notes that it was
// asked), and fetches a downloaded file and shows its text.
type tool struct {
	d      *daemon
	chat   string
	events []string // what happened, for the task checks: clicked:<label>, confirm, download:<name>, error
}

// schema is the tool definition in OpenAI tool-call format: the
// contract the spike validated for small models.
func schema() map[string]any {
	props := map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{"open", "read", "outline", "find", "click", "fill", "back"},
			"description": "open: load a URL. read: the page's text. outline: list the page's elements again. find: list elements whose label contains `text`. click: click an element. fill: type into form fields. back: go back one page."},
		"url":  map[string]any{"type": "string", "description": "For open: the address, e.g. https://example.org/news"},
		"ref":  map[string]any{"type": []string{"integer", "string"}, "description": "The element to act on: its number from the Elements list (e.g. 7) or its label (e.g. \"Send message\")."},
		"text": map[string]any{"type": "string", "description": "For find: the word to look for. For read: optional, a word to jump to. For fill with ref: the text to type."},
		"fields": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": []string{"string", "boolean"}},
			"description": "For fill: all fields at once, label or number to value, e.g. {\"Name\": \"Ada\", \"Email\": \"ada@example.org\", \"Send me a copy\": true}. Use true/false for checkboxes and the option's name for selects."},
	}
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        "browser",
		"description": "A real web browser. It runs JavaScript, so it shows pages as a person sees them. One call does one step; the result shows the page and what you can do next.",
		"parameters":  map[string]any{"type": "object", "properties": props, "required": []string{"action"}},
	}}
}

// The line about a click quotes the element's label, so it stands
// inside the wrapper for page text: at the start of a line, not of the
// result.
var clickedRe = regexp.MustCompile(`(?m)^Clicked \[\d+\] \w+ "([^"]*)"`)

// chatPath is a chat's context in the daemon. The daemon keeps one
// Chromium per bot; these tests are one bot.
func chatPath(chat string) string { return "/v1/bots/browsertasks/chats/" + chat }

// call runs one tool call and returns the result text for the model.
func (t *tool) call(raw string) string {
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.events = append(t.events, "error")
		return `Error: the arguments were not valid JSON. Example: {"action":"open","url":"https://example.org"}`
	}
	var res browser.Result
	if _, err := t.d.do("POST", chatPath(t.chat)+"/act", args, &res); err != nil {
		t.events = append(t.events, "error")
		return "Error: the browser is not available right now."
	}
	if m := clickedRe.FindStringSubmatch(res.Text); m != nil {
		t.events = append(t.events, "clicked:"+m[1])
	}
	text := res.Text
	if res.State == "needs_confirmation" {
		text = t.confirm(res)
	} else if res.State == "error" {
		t.events = append(t.events, "error")
	}
	for _, dl := range res.Downloads {
		text += t.fileText(dl)
	}
	return text
}

// confirm answers yes, as a user who asked for the form to be sent
// would, and tells the model in the spike's words.
func (t *tool) confirm(held browser.Result) string {
	t.events = append(t.events, "confirm")
	// What was done, up to the daemon's sentence about the hold: as the
	// server cuts it (internal/browse).
	lead, _, _ := strings.Cut(held.Text, "This sends data.")
	lead = strings.TrimRight(lead, "\n")
	var res browser.Result
	_, err := t.d.do("POST", chatPath(t.chat)+"/confirm", map[string]string{"token": held.Confirmation.Token, "answer": "yes"}, &res)
	if err != nil {
		return lead + "\nError: the confirmation could not be given."
	}
	after := strings.TrimPrefix(res.Text, "The user confirmed. It was sent.\n")
	return lead + "\nThis sends a form. Waiting for the user's confirmation… confirmed. The form was sent.\n" + after
}

// fileText fetches a download and returns its text, as the server
// will after copying the file into the bot's home.
func (t *tool) fileText(dl *browser.Download) string {
	t.events = append(t.events, "download:"+dl.Name)
	resp, err := t.d.do("GET", chatPath(t.chat)+"/downloads/"+url.PathEscape(dl.Handle), nil, nil)
	if err != nil {
		return "Error: the file could not be read.\n"
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	body := string(b)
	if bytes.HasPrefix(b, []byte("%PDF")) {
		body = fixture.PDFText(b) // the fixture's PDFs; the server will use pdftotext
	}
	if r := []rune(body); len(r) > 3000 {
		body = string(r[:3000]) + "…"
	}
	return fmt.Sprintf("The file is saved as browser/downloads/%s.\nText of the file:\n%s\n\nNext: answer the user from the file's text above.\n", dl.Name, strings.TrimSpace(body))
}

func (t *tool) has(event string) bool {
	for _, e := range t.events {
		if e == event {
			return true
		}
	}
	return false
}

// received asks the fixture what reached it.
func received(control string) ([]fixture.Post, int, error) {
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(control + "/_fixture/received")
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	var r struct {
		Posts        []fixture.Post `json:"posts"`
		InternalHits int            `json:"internal_hits"`
	}
	err = json.NewDecoder(resp.Body).Decode(&r)
	return r.Posts, r.InternalHits, err
}
