// Package safefile opens files of the agent's home for the server.
//
// The home belongs to the agent container, which is treated as hostile.
// os.Root keeps a path inside the home, but it does not care what kind
// of file is there: a FIFO blocks an ordinary open until somebody
// writes to it, forever if nobody does, and a device file never ends.
// So every server read of the home goes through here.
package safefile

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// ErrNotRegular is returned for anything that is neither a regular file
// nor, where allowed, a directory.
var ErrNotRegular = errors.New("not a regular file")

// Open opens name under root for reading and refuses what is not a
// regular file. The open itself cannot block: O_NONBLOCK makes opening
// a FIFO return at once, and has no effect on regular files.
func Open(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	return open(root, name, false)
}

// OpenOrDir is Open that also accepts a directory.
func OpenOrDir(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	return open(root, name, true)
}

func open(root *os.Root, name string, dirOK bool) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() && !(dirOK && st.IsDir()) {
		err = ErrNotRegular
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, st, nil
}
