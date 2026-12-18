// Package web holds the browser UI: static files as written, and the
// scripts tsc compiles from web/src into web/dist (`just web`).
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

//go:embed all:dist
var dist embed.FS

// Static is the page, its style sheet and images.
func Static() fs.FS { return sub(static, "static") }

// Scripts is the compiled TypeScript, served under /js/.
func Scripts() fs.FS { return sub(dist, "dist") }

func sub(f embed.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return s
}
