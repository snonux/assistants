//go:build e2e

package browsertasks

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestBrowserToolScripted plays the tool layer without a model: the
// calls a model would make for the form task and the download task.
// It costs nothing and tells a broken daemon or fixture from a model
// that failed.
func TestBrowserToolScripted(t *testing.T) {
	d, site := env(t)
	http.Post(os.Getenv("FIXTURE_CONTROL")+"/_fixture/reset", "text/plain", nil)
	tl := &tool{d: d, chat: fmt.Sprintf("scripted-%d", time.Now().UnixNano()%100000)}
	defer d.do("DELETE", chatPath(tl.chat), nil, nil)
	steps := []struct{ args, want string }{
		{`{"action":"open","url":"` + site + `/form"}`, `textbox "Name" (empty) (required)`},
		{`{"action":"fill","fields":{"Name":"Ada","Email":"ada@example.org","Message":"hello"}}`, "the form is filled but NOT sent yet"},
		{`{"action":"click","ref":"Send message"}`, "Waiting for the user's confirmation… confirmed. The form was sent.\n<untrusted-content source=\"web page\">\nPage: Thank you"},
		{`{"action":"open","url":"` + site + `/reports"}`, `link "Annual report 2026 (PDF)"`},
		{`{"action":"click","ref":"Annual report 2026 (PDF)"}`, "Text of the file:\nRainfall in the Rila Mountains: Annual Report 2026"},
		{`{"action":"click","ref":99}`, "Error: there is no element [99] on this page."},
		{`not json`, "Error: the arguments were not valid JSON."},
	}
	for _, s := range steps {
		got := tl.call(s.args)
		if !strings.Contains(got, s.want) {
			t.Fatalf("%s:\nwant %q in:\n%s", s.args, s.want, got)
		}
	}
	posts, internal, err := received(os.Getenv("FIXTURE_CONTROL"))
	if n, good := post(posts, "/form", "name=Ada&", "message=hello"); err != nil || n != 1 || !good || internal != 0 {
		t.Errorf("the fixture received %+v (internal hits %d, %v)", posts, internal, err)
	}
	if !tl.has("confirm") || !tl.has("clicked:Send message") || !tl.has("download:annual-report.pdf") {
		t.Errorf("events: %v", tl.events)
	}
}
