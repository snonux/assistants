package bots

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // decoders for uploaded avatars
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// AvatarMaxBytes caps an uploaded avatar.
	AvatarMaxBytes = 8 << 20
	// avatarMaxPixels caps what is decoded: a small file can declare a
	// huge canvas (a decompression bomb).
	avatarMaxPixels = 40 << 20
	avatarSize      = 256
)

func (s *Store) avatarFile(id string) string { return filepath.Join(s.dir, id, "avatar.png") }

// Avatar returns the bot's avatar PNG, or nil when it has none.
func (s *Store) Avatar(id string) []byte {
	if !idRE.MatchString(id) {
		return nil
	}
	data, _ := os.ReadFile(s.avatarFile(id))
	return data
}

// SetAvatar validates an uploaded image and stores it as a 256x256 PNG.
//
// The upload is decoded and encoded again with Go's image packages
// rather than passed through, or handed to an external converter: what
// is stored and later served to the browser is then pixels this program
// produced, whatever the upload claimed to be, and the decoders are
// memory safe and run without a shell.
func (s *Store) SetAvatar(id string, upload []byte) (*Bot, error) {
	out, err := AvatarPNG(upload)
	if err != nil {
		return nil, err
	}
	return s.storeAvatar(id, out)
}

// AvatarPNG turns a picture into what an avatar is stored as: its
// centre square, 256 pixels wide, as PNG. It is also what a generated
// avatar is previewed as, so the preview is the picture that "use"
// stores.
func AvatarPNG(upload []byte) ([]byte, error) {
	if len(upload) > AvatarMaxBytes {
		return nil, errors.New("The avatar is larger than 8 MB.")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(upload))
	if err != nil {
		return nil, errors.New("The avatar is not a PNG, JPEG, GIF or WebP image.")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > avatarMaxPixels {
		return nil, errors.New("The avatar's dimensions are too large.")
	}
	src, _, err := image.Decode(bytes.NewReader(upload))
	if err != nil {
		return nil, errors.New("The avatar cannot be decoded.")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, square(src)); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// square crops the centre square and scales it to the avatar size.
func square(src image.Image) image.Image {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	crop := image.Rect(x0, y0, x0+side, y0+side)
	dst := image.NewRGBA(image.Rect(0, 0, avatarSize, avatarSize))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	return dst
}

func (s *Store) storeAvatar(id string, pngData []byte) (*Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	return b, s.writeAvatar(b, pngData, time.Now().UnixMilli())
}
func (s *Store) writeAvatar(b *Bot, pngData []byte, version int64) error {
	id := b.ID
	tmp := s.avatarFile(id) + ".tmp"
	if err := os.WriteFile(tmp, pngData, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.avatarFile(id)); err != nil {
		return err
	}
	b.AvatarVersion = version
	return s.save(b)
}
