package tui

import (
	"runtime"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestSoonWaitsOnABusyMachine shares one processor with goroutines that
// never pause. The command is quick, but both it and the clock are late.
func TestSoonWaitsOnABusyMachine(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	stop := make(chan struct{})
	defer close(stop)
	for range 6 {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	for i := range 4 {
		res := make(chan tea.Msg, 1)
		go func() {
			for range 3 { // some work with a few turns of the scheduler
				runtime.Gosched()
			}
			res <- i
		}()
		if _, ok := soon(res); !ok {
			t.Fatalf("command %d was dropped", i)
		}
	}
}
