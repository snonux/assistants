package llmproxy

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"strings"
	"testing"
)

func gifURL(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/gif;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// A GIF anywhere in the conversation made a provider refuse every later
// turn of the chat.
func TestGIFsGoOutAsPNG(t *testing.T) {
	jpeg := "data:image/jpeg;base64,/9j/4AAQ"
	body := `{"messages":[{"content":[{"image_url":{"url":"` + gifURL(t, 4, 3) + `"}},{"image_url":{"url":"` + jpeg + `"}}]}]}`
	out := string(asPNG([]byte(body)))
	if strings.Contains(out, "image/gif") || !strings.Contains(out, jpeg) {
		t.Fatalf("not converted, or the JPEG was touched: %.120s", out)
	}
	_, b64, _ := strings.Cut(out, "data:image/png;base64,")
	b64, _, _ = strings.Cut(b64, `"`)
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(bytes.NewReader(raw)); err != nil || img.Bounds().Dx() != 4 || img.Bounds().Dy() != 3 {
		t.Fatalf("not the picture as PNG: %v", err)
	}
}

func TestWhatCannotBeConvertedStays(t *testing.T) {
	for _, body := range []string{
		`{"url":"data:image/gif;base64,AAAA"}`, // not a GIF
		`{"text":"no picture here"}`,
	} {
		if got := string(asPNG([]byte(body))); got != body {
			t.Errorf("changed: %s", got)
		}
	}
}
