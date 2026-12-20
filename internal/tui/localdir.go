package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/workspace"
)

// LocalDir belongs to one interactive terminal. Changing the process
// directory would also redirect background jobs and configuration paths.
type LocalDir struct {
	current, previous string
}

func (d LocalDir) ShellDir(files *workspace.Workspace) string {
	if d.current == "" && files != nil {
		return files.Name()
	}
	return d.current
}

func (d LocalDir) Path(name string) string {
	if name == "" {
		return ""
	}
	return relativeTo(d.current, name)
}

func relativeTo(base, name string) string {
	name = expandHome(name)
	if base == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(base, name)
}

func (d LocalDir) destination(name string) string {
	if name == "" {
		return d.current
	}
	return d.Path(name)
}

// Change reports the effective directory even with no argument. A
// successful /lcd overrides the workspace default without changing access.
func (d *LocalDir) Change(arg string, files *workspace.Workspace) string {
	base, err := filepath.Abs(d.ShellDir(files))
	if err != nil {
		return client.Printable(err.Error())
	}
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "Local directory · " + client.Printable(base)
	}
	if arg == "-" {
		if d.previous == "" {
			return "No previous local directory"
		}
		arg = d.previous
	}
	target := relativeTo(base, arg)
	info, err := os.Stat(target)
	if err != nil {
		return client.Printable(err.Error())
	}
	if !info.IsDir() {
		return fmt.Sprintf("Not a directory · %s", client.Printable(target))
	}
	d.current, d.previous = target, base
	msg := "Local directory · " + client.Printable(target)
	if files == nil {
		return msg + " · Bot access off. Use /workspace . to enable it."
	}
	return msg + " · Bot workspace unchanged."
}
