package client

import (
	"bytes"
	"image"
	"image/jpeg"
	_ "image/png" // decoders for the formats ShrinkImage takes
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// The thresholds of the web UI's shrink (web/src/composer.ts), so a
// photo costs the same whichever client sends it.
const (
	shrinkFrom   = 600_000   // smaller files are sent as they are
	shrinkAlways = 3_000_000 // from here even a small picture is re-encoded
	shrinkEdge   = 2000      // the longer edge after scaling, in pixels
	// shrinkPixels caps what is decoded: a file that claims a huge
	// canvas would otherwise cost gigabytes of memory here.
	shrinkPixels = 80_000_000
)

// ShrinkImage scales a large photo down before upload and returns the
// name and bytes to send. pi resizes images to 2000 px anyway; sending
// 12 megapixels first only costs time and data. JPEG, PNG and WebP are
// taken; anything else, anything small, and anything that cannot be
// decoded here comes back unchanged (the server decides then). The
// result is a JPEG, so the name gets that ending.
func ShrinkImage(name string, data []byte) (string, []byte) {
	if len(data) < shrinkFrom {
		return name, data
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") || cfg.Width*cfg.Height > shrinkPixels {
		return name, data
	}
	longer := max(cfg.Width, cfg.Height)
	if longer <= shrinkEdge && len(data) < shrinkAlways {
		return name, data
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return name, data
	}
	w, h := cfg.Width, cfg.Height
	if longer > shrinkEdge {
		w, h = max(1, w*shrinkEdge/longer), max(1, h*shrinkEdge/longer)
	}
	// On white: a JPEG has no transparency, and black would show
	// through a PNG's clear parts.
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}) != nil || out.Len() >= len(data) {
		return name, data // no gain: keep the original
	}
	return strings.TrimSuffix(name, filepath.Ext(name)) + ".jpg", out.Bytes()
}
