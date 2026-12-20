//go:build !unix

package tui

import "os/exec"

func cancelShellGroup(*exec.Cmd) {}
