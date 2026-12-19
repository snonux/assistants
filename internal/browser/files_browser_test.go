package browser

import (
	"io"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/browser/fixture"
)

func (c *chatT) fetch(d *Download) string {
	c.t.Helper()
	_, f, err := c.m.Download(c.id, d.Handle)
	if err != nil {
		c.t.Fatalf("download %s: %v", d.Handle, err)
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	return string(b)
}

func TestDownloadByClick(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/reports")
	res := c.ok(Request{Action: "click", Ref: "Reader numbers (CSV)"})
	wantText(t, res, `Clicked [`, `Downloaded the file "readers.csv" (33 bytes).`)
	if len(res.Downloads) != 1 || res.Downloads[0].Name != "readers.csv" || !strings.HasPrefix(res.Downloads[0].Handle, "d-") {
		t.Fatalf("downloads: %+v", res.Downloads)
	}
	if got := c.fetch(res.Downloads[0]); !strings.HasPrefix(got, "year,readers") {
		t.Errorf("content: %q", got)
	}
	// Another chat cannot fetch it.
	other := newChat(t, m)
	other.open(site.A)
	if _, _, err := m.Download(other.id, res.Downloads[0].Handle); err == nil {
		t.Error("a download was readable from another chat")
	}
	// The page is still there.
	wantText(t, c.ok(Request{Action: "outline"}), "Page: Reports - Rila Gazette")
}

func TestPDFLinkDownloads(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/reports")
	if st := m.Status(); !strings.Contains(st.ChromiumProduct, "Headless") {
		// A full Chromium opens a PDF in its viewer; headless_shell,
		// which the image ships, has none and downloads it.
		t.Skipf("%s %s is not headless_shell: an inline PDF opens in the viewer there", st.ChromiumProduct, st.ChromiumVersion)
	}
	res := c.ok(Request{Action: "click", Ref: "Annual report 2026 (PDF)"})
	wantText(t, res, `Downloaded the file "annual-report.pdf"`)
	if got := fixture.PDFText([]byte(c.fetch(res.Downloads[0]))); !strings.Contains(got, "Rainfall in the Rila Mountains") {
		t.Errorf("content: %q", got)
	}
}

func TestOpenADownloadAddress(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.ok(Request{Action: "open", URL: site.A + "/files/readers.csv"})
	wantText(t, res, `Downloaded the file "readers.csv"`)
}

func TestHostileDownloadName(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/reports")
	res := c.ok(Request{Action: "click", Ref: "Press kit (archive)"})
	d := res.Downloads[0]
	if strings.ContainsAny(d.Name, `/\`) || strings.HasPrefix(d.Name, ".") || d.Name == "" {
		t.Errorf("unsafe name %q (raw %q)", d.Name, d.RawName)
	}
	noText(t, res, "../", "/etc/")
	if got := c.fetch(d); !strings.Contains(got, "echo pwned") {
		t.Errorf("content: %q", got)
	}
}

func TestDownloadCaps(t *testing.T) {
	site, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer site.Stop()
	m, _ := startManager(t, site, func(c *Config) { c.MaxDownload = 1 << 20; c.MaxDownloads = 2 })
	defer m.Close()
	c := newChat(t, m)
	res := c.act(Request{Action: "open", URL: site.A + "/files/big?mb=3"})
	if res.State != "error" || !strings.Contains(res.Text, `The file "big.bin" was NOT downloaded: it is larger than 1 MB.`) || len(res.Downloads) != 0 {
		t.Errorf("a file over the cap: %s %s", res.State, res.Text)
	}
	c.ok(Request{Action: "open", URL: site.A + "/files/readers.csv"})
	// The oversized file counted too: this is the third.
	res = c.act(Request{Action: "open", URL: site.A + "/files/readers.csv"})
	if res.State != "error" || !strings.Contains(res.Text, "reached its limit of 2 downloaded files") {
		t.Errorf("a file over the count: %s %s", res.State, res.Text)
	}
}

func TestUploadIntoAFileInput(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	res := c.open(site.A + "/upload")
	wantText(t, res, `file "Document" (no file chosen)`)
	bad := c.act(Request{Action: "fill", Fields: map[string]any{"Document": "notes.txt"}})
	wantText(t, bad, "no file has been shared with the browser")
	click := c.act(Request{Action: "click", Ref: "Document"})
	wantText(t, click, "A file cannot be chosen by clicking")
	u, err := m.Upload(c.id, "../../notes.txt", strings.NewReader("the notes of the meeting"))
	if err != nil || u.Name != "notes.txt" || u.Size != 24 {
		t.Fatalf("upload: %+v %v", u, err)
	}
	res = c.ok(Request{Action: "fill", Fields: map[string]any{"Document": u.Handle, "Note": "see attachment"}})
	wantText(t, res, `file "Document" = notes.txt`, `file "Document" = "notes.txt"`)
	held := c.held(Request{Action: "click", Ref: "Upload"})
	s := held.Confirmation.Requests[0]
	if len(s.Files) != 1 || s.Files[0] != "notes.txt" || s.Method != "POST" {
		t.Errorf("summary: %+v", s)
	}
	wantText(t, held, "- File: notes.txt", "- Note: see attachment")
	out := c.confirm(held, true)
	wantText(t, out, "Received notes.txt", "24 bytes, note: see attachment")
	got := posts(site, "/upload")
	if len(got) == 0 || got[len(got)-1].Body != "notes.txt:the notes of the meeting:see attachment" {
		t.Errorf("the site received: %+v", got)
	}
	// by its name, too
	c.open(site.A + "/upload")
	res = c.ok(Request{Action: "fill", Fields: map[string]any{"Document": "notes.txt"}})
	wantText(t, res, `file "Document" = "notes.txt"`)
	if _, err := m.Upload(c.id, "big.bin", io.LimitReader(zeros{}, m.cfg.MaxUpload+1)); err != ErrTooLarge {
		t.Errorf("an upload over the cap: %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
