package speech

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ErrNoCommand: nothing on this machine reads text aloud.
var ErrNoCommand = errors.New(`no program to read aloud was found: install speech-dispatcher (spd-say) or espeak-ng, or set speak_command in the config file, e.g. speak_command = ["espeak-ng", "--stdin"]`)

// candidates are the commands tried when none is configured. Each
// reads the text on its standard input.
func candidates() [][]string {
	list := [][]string{{"spd-say", "-e"}, {"espeak-ng", "--stdin"}}
	if runtime.GOOS == "darwin" {
		list = append([][]string{{"say"}}, list...)
	}
	return list
}

// Detect finds the first installed speech command.
func Detect() ([]string, error) {
	for _, argv := range candidates() {
		if _, err := exec.LookPath(argv[0]); err == nil {
			return argv, nil
		}
	}
	return nil, ErrNoCommand
}

// Speaker runs the speech command, one utterance at a time. The text
// goes to the command's standard input and never through a shell: it
// is a model's text.
type Speaker struct {
	// Argv is the command; empty means Detect at the first use.
	Argv []string

	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
	// busyUntil is a guess for spd-say, which hands the text to a
	// daemon and exits while the daemon still speaks.
	busyUntil time.Time
}

// detached reports a command that returns before the speech is over.
func (s *Speaker) detached() bool {
	return len(s.Argv) > 0 && filepath.Base(s.Argv[0]) == "spd-say"
}

// Say stops what is being said and says the sentences.
func (s *Speaker) Say(sentences []string) error {
	s.Stop()
	if len(sentences) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Argv) == 0 {
		argv, err := Detect()
		if err != nil {
			return err
		}
		s.Argv = argv
	}
	text := strings.Join(sentences, "\n") + "\n"
	cmd := exec.Command(s.Argv[0], s.Argv[1:]...)
	cmd.Stdin = strings.NewReader(text)
	// No stdout, no stderr: spd-say -e echoes the text, and nothing of
	// a child may be written over a full-screen program.
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return errors.New("read aloud: " + err.Error())
	}
	done := make(chan struct{})
	s.cmd, s.done = cmd, done
	if s.detached() {
		s.busyUntil = time.Now().Add(time.Duration(len(text)/12+2) * time.Second) // about 12 characters a second
	}
	go func() {
		_ = cmd.Wait()
		s.mu.Lock()
		if s.cmd == cmd {
			s.cmd = nil
		}
		s.mu.Unlock()
		close(done)
	}()
	return nil
}

// Speaking reports whether something is (as far as can be known)
// being said.
func (s *Speaker) Speaking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil || time.Now().Before(s.busyUntil)
}

// Stop ends the speech: the command's whole process group is killed
// (a wrapper script's children too). It reports whether there was
// anything to stop.
func (s *Speaker) Stop() bool {
	s.mu.Lock()
	cmd, daemon := s.cmd, s.detached() && time.Now().Before(s.busyUntil)
	s.cmd, s.busyUntil = nil, time.Time{}
	argv0 := ""
	if daemon {
		argv0 = s.Argv[0]
	}
	s.mu.Unlock()
	if cmd != nil {
		killGroup(cmd)
	}
	if argv0 != "" {
		// The daemon goes on speaking after spd-say is gone; -C cancels.
		if c := exec.Command(argv0, "-C"); c.Start() == nil {
			go func() { _ = c.Wait() }()
		}
	}
	return cmd != nil || daemon
}

// Wait blocks until the command of the last Say has ended.
func (s *Speaker) Wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}
