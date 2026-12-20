//go:build !unix

package workspace

import "io/fs"

func singleLink(fs.FileInfo) bool { return false }
