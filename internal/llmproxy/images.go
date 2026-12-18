package llmproxy

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif" // the formats that are converted
	"image/png"
	"regexp"

	_ "golang.org/x/image/webp"
)

// Models take JPEG and PNG everywhere; a GIF or WebP is refused by some
// providers ("invalid image input"). Because pi sends the whole
// conversation with every request, one such picture, attached by the
// user or read from a file by the bot, would fail every later turn of
// its chat. So the proxy, which every request passes, turns them into
// PNG (the first frame of an animation). Doing it here rather than at
// the upload also repairs chats that already hold such a picture.

// otherImage finds an inline GIF or WebP in a request body. Base64 in
// JSON needs no escaping, so the bytes can be replaced in place.
var otherImage = regexp.MustCompile(`data:image/(?:gif|webp);base64,([A-Za-z0-9+/]+=*)`)

// maxPixels bounds what is decoded: the bots write these requests, and
// a few kilobytes can claim a picture of gigabytes.
const maxPixels = 40 << 20

// asPNG rewrites the GIF and WebP pictures of a request body as PNG. A
// picture that cannot be decoded, or is too large to try, stays as it
// is: the provider then says what it thinks of it.
func asPNG(body []byte) []byte {
	if !bytes.Contains(body, []byte("data:image/gif")) && !bytes.Contains(body, []byte("data:image/webp")) {
		return body
	}
	return otherImage.ReplaceAllFunc(body, func(match []byte) []byte {
		raw, err := base64.StdEncoding.DecodeString(string(otherImage.FindSubmatch(match)[1]))
		if err != nil {
			return match
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width*cfg.Height > maxPixels {
			return match
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return match
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return match
		}
		return append([]byte("data:image/png;base64,"), base64.StdEncoding.EncodeToString(out.Bytes())...)
	})
}
