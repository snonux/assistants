package cdp

import (
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadLoopSynchronizesDispatcherShutdown(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	c := &Conn{closed: make(chan struct{})}
	c.qcond = sync.NewCond(&c.qmu)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		c.readLoop(reader)
	}()
	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		c.dispatchLoop()
	}()

	// Hold the same lock used to check the condition before waiting.
	// EOF must not be able to broadcast while this lock is held.
	c.qmu.Lock()
	_ = writer.Close()
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		c.qmu.Unlock()
		t.Fatal("the read loop did not observe EOF")
	}
	select {
	case <-readDone:
		t.Error("EOF completed shutdown while the dispatcher condition mutex was held")
	case <-time.After(30 * time.Millisecond):
	}
	c.qmu.Unlock()

	for _, stopped := range []<-chan struct{}{readDone, dispatchDone} {
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("a connection loop stayed parked after EOF")
		}
	}
}

func TestDispatcherDrainsQueuedEventsAtEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() { _ = reader.Close() }()
		firstHandled := make(chan struct{})
		release := make(chan struct{})
		seen := make(chan string, 2)
		c := NewConn(reader, writer, func(ev Event) {
			if ev.Method == "first" {
				close(firstHandled)
				<-release
			}
			seen <- ev.Method
		})
		_, _ = io.WriteString(writer, "{\"method\":\"first\"}\x00")
		<-firstHandled
		_, _ = io.WriteString(writer, "{\"method\":\"second\"}\x00")
		_ = writer.Close()
		<-c.Done()
		close(release)
		synctest.Wait()
		for _, want := range []string{"first", "second"} {
			select {
			case got := <-seen:
				if got != want {
					t.Errorf("dispatched %q, want %q", got, want)
				}
			default:
				t.Errorf("EOF discarded queued event %q", want)
			}
		}
	})
}
