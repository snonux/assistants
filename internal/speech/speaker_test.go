package speech

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "speak.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSpeakerPipesTheTextOnStdin(t *testing.T) {
	out := filepath.Join(t.TempDir(), "said")
	s := &Speaker{Argv: []string{script(t, `cat > "$1"`), out}}
	if err := s.Say([]string{"One.", "Two; rm -rf $HOME"}); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	data, _ := os.ReadFile(out)
	if string(data) != "One.\nTwo; rm -rf $HOME\n" {
		t.Errorf("said %q", data)
	}
	if s.Speaking() {
		t.Error("still speaking after the command ended")
	}
}

func TestStopKillsTheWholeGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The script starts a child that would outlive a kill of the script alone.
	s := &Speaker{Argv: []string{script(t, `sleep 60 & echo $! > "$1"; wait`), pidFile}}
	if err := s.Say([]string{"x"}); err != nil {
		t.Fatal(err)
	}
	var pid string
	for i := 0; i < 200 && pid == ""; i++ {
		time.Sleep(10 * time.Millisecond)
		data, _ := os.ReadFile(pidFile)
		pid = strings.TrimSpace(string(data))
	}
	if pid == "" || !s.Speaking() {
		t.Fatal("the command did not start")
	}
	if !s.Stop() {
		t.Error("Stop found nothing to stop")
	}
	s.Wait()
	for i := 0; i < 200; i++ {
		// A killed child is reaped by init; its /proc entry goes or turns zombie.
		stat, err := os.ReadFile("/proc/" + pid + "/stat")
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the child survived Stop")
}

func TestSayWithoutACommandFailsClearly(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := (&Speaker{}).Say([]string{"x"})
	if err == nil || !strings.Contains(err.Error(), "speak_command") {
		t.Errorf("err = %v", err)
	}
}
