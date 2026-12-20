package cli

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"git.buetow.org/assistants/internal/tui"
)

// The command goroutine owns the line. Always join its ticker before
// writing an answer, notice or question on the same terminal.
type activityLine struct {
	out           io.Writer
	width         int
	started       time.Time
	phase         string
	done, stopped chan struct{}
}

func terminalActivity(out io.Writer, quiet bool) *activityLine {
	if quiet || !isTTY(out) || os.Getenv("TERM") == "dumb" {
		return nil
	}
	width, _, err := term.GetSize(int(out.(*os.File).Fd()))
	if err != nil || width < 2 {
		width = 80
	}
	return &activityLine{out: out, width: width - 1, started: time.Now()}
}

func (a *activityLine) show(phase string) {
	if a == nil || a.phase == phase {
		return
	}
	a.clear()
	a.phase = phase
	a.done, a.stopped = make(chan struct{}), make(chan struct{})
	draw := func() {
		line := tui.ActivityText(phase, time.Since(a.started))
		fmt.Fprint(a.out, "\r\x1b[K", ansi.Truncate(line, a.width, ""))
	}
	draw()
	go func() {
		defer close(a.stopped)
		ticker := time.NewTicker(tui.AnimationInterval)
		defer ticker.Stop()
		for {
			select {
			case <-a.done:
				return
			case <-ticker.C:
				draw()
			}
		}
	}()
}

func (a *activityLine) clear() {
	if a == nil || a.phase == "" {
		return
	}
	close(a.done)
	<-a.stopped
	fmt.Fprint(a.out, "\r\x1b[K")
	a.phase = ""
}
