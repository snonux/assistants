package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// soon waits for a command's message and gives up on one that waits itself:
// for a stream, a timer or a test. Time alone does not tell these from work.
// Saving a file took longer than any short limit on a busy machine, and
// tests then failed at random. So after a pause it is looked at. Once is
// enough, and looking stops all goroutines: the suite has many.
func soon(cmd tea.Cmd) (tea.Msg, bool) {
	res, started := make(chan tea.Msg, 1), make(chan string, 1)
	go func() {
		started <- goroutineID()
		res <- cmd()
	}()
	id := <-started
	deadline := time.Now().Add(20 * time.Second) // against a command that never ends
	for pause := 20 * time.Millisecond; time.Now().Before(deadline); pause = 5 * time.Millisecond {
		select {
		case msg := <-res:
			return msg, true
		case <-time.After(pause):
		}
		if parked(id) {
			return nil, false
		}
	}
	return nil, false
}

// goroutineID is the "goroutine 12 [" that starts the caller's stack trace.
func goroutineID() string {
	buf := make([]byte, 64)
	head, _, _ := strings.Cut(string(buf[:runtime.Stack(buf, false)]), "[")
	return head + "["
}

// parked tells whether a goroutine waits for another one or for a timer.
// Work shows as running, runnable, a system call or a wait for input.
func parked(id string) bool {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	_, state, found := strings.Cut("\n"+string(buf), "\n"+id)
	if !found {
		return false // it just ended: its message is there
	}
	for _, wait := range []string{"chan receive", "chan send", "select", "sleep"} {
		if strings.HasPrefix(state, wait) {
			return true
		}
	}
	return false
}

// TestSoonWaitsOnABusyMachine shares one processor with goroutines that
// never pause. The command is quick, but both it and the clock are late.
func TestSoonWaitsOnABusyMachine(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var stop atomic.Bool
	defer stop.Store(true)
	for range 6 {
		go func() {
			for !stop.Load() { // busy on purpose
			}
		}()
	}
	for i := range 4 {
		_, ok := soon(func() tea.Msg {
			for range 3 { // some work with a few turns of the scheduler
				runtime.Gosched()
			}
			return i
		})
		if !ok {
			t.Fatalf("command %d was dropped", i)
		}
	}
}

// A command that works for longer than the driver's patience with waiting
// ones is not dropped; one that waits is.
func TestDriverWaitsForWork(t *testing.T) {
	d := newDriver(t, 80)
	fifo := filepath.Join(t.TempDir(), "slow")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = os.WriteFile(fifo, []byte("x"), 0o600)
	}()
	worked := false
	d.run(func() tea.Msg {
		fd, err := syscall.Open(fifo, syscall.O_RDONLY, 0) // a system call, as slow as the disk of a busy machine
		_ = syscall.Close(fd)
		return tea.Msg(tea.BatchMsg{func() tea.Msg { worked = err == nil; return nil }})
	})
	if !worked {
		t.Error("the driver dropped a command in the middle of its work")
	}
	start := time.Now()
	d.run(func() tea.Msg { select {} })
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("a waiting command held the test for %v", took)
	}
}
