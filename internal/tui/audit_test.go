package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

const evil = "\x1b]52;c;ZXZpbA==\x07\x1b[2J"

// B-01: nothing a model, a tool or a chat name carries may put an
// escape into the view. The driver sets NO_COLOR, so any ESC in the
// view came from remote text.
func TestRemoteEscapeSequencesNeverReachTheView(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.event(8, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"streamed `+jsonEsc(evil)+` tail"}}`)
	d.event(9, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"web_search","args":{"query":"`+jsonEsc(evil)+`"}}`)
	d.event(10, `{"type":"tool_execution_end","toolCallId":"t1","toolName":"web_search","result":{"content":[{"type":"text","text":"out `+jsonEsc(evil)+`"}]}}`)
	d.event(11, `{"type":"notify","message":"`+jsonEsc(evil)+`"}`)
	d.send(chatsMsg{bot: "b1", chats: []client.ChatInfo{{Info: sessions.Info{ID: "c1", Name: "name " + evil}}}})
	d.send(botsMsg{bots: []client.BotSummary{d.be.bots[0]}})
	d.key("ctrl+o")
	d.key("ctrl+b")
	v := d.view()
	if strings.ContainsRune(v, 0x1b) || strings.ContainsRune(v, 0x07) {
		t.Errorf("escape in view: %q", v)
	}
	if !strings.Contains(v, "streamed") {
		t.Errorf("the text itself stays: %s", v)
	}
}

func TestHistoryEscapeSequencesAreDropped(t *testing.T) {
	d := newDriver(t, 100)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"u ` + jsonEsc(evil) + `"}]}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"a ` + jsonEsc(evil) + `"}]}},
		{"id":"3","type":"message","message":{"role":"bashExecution","command":"ls ` + jsonEsc(evil) + `","output":"` + jsonEsc(evil) + `","exitCode":0}}]}`)
	if v := d.view(); strings.ContainsRune(v, 0x1b) {
		t.Errorf("escape in view: %q", v)
	}
}

func jsonEsc(s string) string {
	r := strings.NewReplacer("\x1b", `\u001b`, "\x07", `\u0007`)
	return r.Replace(s)
}

// B-10: with a run in flight the opening's seq is not where we stand.
func TestReconnectAfterRunningOpeningStartsAtZero(t *testing.T) {
	d := newDriver(t, 80)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":500,"epoch":"e1","running":true,"entries":[]}`)
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	if n := len(d.be.opens); n != 2 || d.be.opens[1].since != 0 {
		t.Errorf("opens = %+v", d.be.opens)
	}
}

func TestReconnectAfterIdleOpeningUsesItsSeq(t *testing.T) {
	d := newDriver(t, 80)
	d.open() // running false, seq 5
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	if n := len(d.be.opens); n != 2 || d.be.opens[1].since != 5 {
		t.Errorf("opens = %+v", d.be.opens)
	}
}

// B-12: Stop while disconnected is remembered and sent after the next
// opening that shows the run still going.
func TestStopWhileDisconnectedIsSentAfterReconnect(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	d.send(recMsg{gen: d.m.gen, err: errClosed}) // still down
	d.key("esc")
	d.wantView("stopping when reconnected")
	d.send(reconnectMsg{gen: d.m.gen})
	d.feed(`{"type":"resumed","running":true,"seq":6,"epoch":"e1"}`)
	if !waitFor(func() bool { return d.be.conn.abortCount() == 1 }) {
		t.Error("the abort was not sent")
	}
}

func TestStopWhileDisconnectedIsDroppedWhenRunEnded(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	d.send(recMsg{gen: d.m.gen, err: errClosed})
	d.key("esc")
	d.send(reconnectMsg{gen: d.m.gen})
	d.feed(`{"type":"resumed","running":false,"seq":9,"epoch":"e1"}`)
	if d.be.conn.abortCount() != 0 {
		t.Error("no abort for a run that ended")
	}
}

func (c *fakeConn) abortCount() int { c.mu.Lock(); defer c.mu.Unlock(); return c.aborts }

// waitFor polls: the abort runs in a command goroutine.
func waitFor(f func() bool) bool {
	for i := 0; i < 50; i++ {
		if f() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return f()
}
