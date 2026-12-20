//go:build unix

package workspace

import (
	"io/fs"
	"syscall"
)

func singleLink(st fs.FileInfo) bool { s, ok := st.Sys().(*syscall.Stat_t); return ok && s.Nlink == 1 }
