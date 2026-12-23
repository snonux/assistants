package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/client"
)

func TestWorkspaceApprovalAndRevocation(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	dir := t.TempDir()
	d.m.workspaceCommand(dir)
	d.m.confirmKey(tea.KeyMsg{Type: tea.KeyEnter})
	if d.m.laptop.files != nil {
		t.Fatal("enter approved access")
	}
	for _, end := range []func(){func() { d.m.workspaceCommand("off") }, d.m.closeConn} {
		d.m.workspaceCommand(dir)
		d.m.confirmKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
		if d.m.laptop.files.Name() != dir {
			t.Fatal("not approved")
		}
		end()
		if d.m.laptop.files != nil {
			t.Fatal("not revoked")
		}
	}
}

func TestUserShellOutput(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.m.ta.SetValue("!!printf 'out'; printf 'err' >&2; exit 7")
	cmd := d.m.submit(false)
	done := cmd().(shellDone)
	d.m.Update(done)
	d.wantView("outerr", "[exit 7]")
	if len(d.m.outbox) != 0 {
		t.Fatal("sent laptop command to the model")
	}
	d.m.ta.SetValue("!ls")
	cmd = d.m.submit(false)
	if !strings.Contains(cmd().(shellDone).text, "Server shell unavailable") {
		t.Fatal("server request executed locally")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LocalShell(ctx, "", "ls"); err == nil {
		t.Fatal("command after cancellation")
	}
}

// The shell is done when it exits. What it left in the background keeps
// the output open, which is no failure of the command.
func TestUserShellBackgroundProcess(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "made")
	for command, want := range map[string]string{
		"(sleep 1.5; touch " + marker + ") & echo started": "started\n[a background process keeps running]",
		"sleep 1.5 & exit 3":         "[exit 3]",
		"sleep 0 & echo quick; wait": "quick",
	} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			if got := ShellText(LocalShell(t.Context(), "", command)); got != want {
				t.Errorf("%s: %q, want %q", command, got, want)
			}
			if !strings.Contains(command, marker) {
				return
			}
			if !waitFor(func() bool { _, err := os.Stat(marker); return err == nil }) &&
				!waitFor(func() bool { _, err := os.Stat(marker); return err == nil }) {
				t.Error("the background process was killed")
			}
		})
	}
}

func TestBranchOffersWorkspaceWithoutSending(t *testing.T) {
	for _, approve := range []bool{false, true} {
		d := newDriver(t, 240)
		d.open()
		d.level2()
		dir := t.TempDir()
		d.command("/lcd " + dir)
		d.wantView("Bot access off")
		d.command("/workspace .")
		d.key("y")
		d.wantNotView("Bot access off")
		old := d.m.laptop.files
		if old == nil {
			t.Fatal("missing initial grant")
		}
		d.be.fork = branchOf("c9")
		d.run(d.m.branchAt(lastQuestion(d.m.tr.Items), true))
		d.wantView("Enable laptop tools in this branch?")
		if d.m.laptop.files != nil || len(d.m.outbox) != 0 || len(d.be.conn.prompts) != 0 {
			t.Fatal("grant or prompt crossed branches")
		}
		if approve {
			d.key("y")
		} else {
			d.key("n")
		}
		if approve != (d.m.laptop.files != nil) || d.m.laptop.files == old {
			t.Fatal("unexpected branch approval")
		}
		if d.m.ta.Value() != "hello there" || len(d.m.atts) != 1 || len(d.be.conn.prompts) != 0 {
			t.Fatal("lost or sent draft")
		}
		d.m.revokeWorkspace()
	}
}

// enableWorkspace approves a folder in the open chat.
func (d *driver) enableWorkspace(dir string) {
	d.t.Helper()
	d.command("/workspace " + dir)
	d.key("y")
	if d.m.laptop.files == nil {
		d.t.Fatal("workspace not enabled")
	}
	d.t.Cleanup(d.m.revokeWorkspace)
}

const (
	lostNotice = "Laptop access ended"
	askAgain   = "Enable laptop tools again?"
	reopenedOK = `{"type":"resumed","running":false,"seq":5,"epoch":"e1"}`
)

// A lost connection ends the grant. The user hears of it and is asked
// for the same folder again, and only a yes brings it back.
func TestReconnectOffersWorkspaceAgain(t *testing.T) {
	for _, opening := range []string{reopenedOK, `{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`} {
		for _, approve := range []bool{false, true} {
			d := newDriver(t, 240)
			d.open()
			dir := t.TempDir()
			d.enableWorkspace(dir)
			d.run(d.m.connLost(errClosed))
			d.run(d.m.connLost(errClosed)) // the first attempt failed too
			d.wantNotView(askAgain)
			d.send(reconnectMsg{gen: d.m.gen})
			d.feed(opening)
			d.wantView(lostNotice, askAgain, dir)
			if d.m.laptop.files != nil {
				t.Fatal("restored without approval")
			}
			if approve {
				d.key("y")
			} else {
				d.key("n")
			}
			if approve != (d.m.laptop.files != nil) {
				t.Fatal("answer ignored")
			}
			d.wantNotView(askAgain)
			d.feed(reopenedOK)
			d.wantNotView(askAgain) // asked once
		}
	}
}

// The question takes any key for an answer, so it must not open under
// somebody who is typing. It comes with Enter, before the message goes.
func TestWorkspaceOfferWaitsForTyping(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.typeText("read")
	d.run(d.m.connLost(errClosed))
	d.key("enter")
	if d.m.ta.Value() != "read" || len(d.m.outbox) != 0 {
		t.Fatal("queued a message without its laptop tools")
	}
	d.feed(reopenedOK)
	d.wantView(lostNotice)
	d.wantNotView(askAgain)
	d.key("enter")
	d.wantView(askAgain)
	if d.be.conn.promptCount() != 0 {
		t.Fatal("sent before the answer")
	}
	d.key("n")
	d.key("enter")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) {
		t.Fatal("not sent after the answer")
	}
}

// A run that went on while the connection was away finishes first: a
// workspace is only chosen in an idle chat.
func TestWorkspaceOfferWaitsForRun(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.event(6, `{"type":"agent_start"}`)
	d.run(d.m.connLost(errClosed))
	d.feed(`{"type":"resumed","running":true,"seq":6,"epoch":"e1"}`)
	d.wantView(lostNotice)
	d.wantNotView(askAgain)
	d.event(7, `{"type":"agent_settled"}`)
	d.wantView(askAgain)
}

func TestWorkspaceOfferEndsWithItsChat(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.run(d.m.connLost(errClosed))
	d.run(d.m.openChat("b1", "c2"))
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
	d.wantNotView(askAgain, lostNotice)
}

// laptopStream connects the open chat to a real client.Stream, the only
// connection that carries laptop runs, and returns what it sends.
func (d *driver) laptopStream() <-chan map[string]any {
	d.t.Helper()
	sent := make(chan map[string]any, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var frame map[string]any
			if conn.ReadJSON(&frame) != nil {
				return
			}
			sent <- frame
		}
	}))
	d.t.Cleanup(srv.Close)
	stream, err := client.New(srv.URL, "").Stream(d.t.Context(), "b1", "c1", 0, "")
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { stream.Close() })
	d.m.conn, d.m.laptop.supported = stream, true
	return sent
}

// record is feed without the read of the next record that follows it:
// a real stream allows one reader at a time.
func (d *driver) record(js string) {
	d.t.Helper()
	d.run(d.m.handleRecord(rec(d.t, js)))
	d.m.refreshView(false)
}

// A message sent during a laptop run takes the grant of that run away,
// and the server refuses it as busy anyway. So nothing that would reach
// the bot goes out, however it was typed.
func TestCommandsLeaveLaptopRunAlone(t *testing.T) {
	for _, text := range []string{"/compact", "/effort low", "/remember x", "/later x", "/retry"} {
		t.Run(text, func(t *testing.T) {
			d := newDriver(t, 100)
			d.open()
			d.enableWorkspace(t.TempDir())
			sent := d.laptopStream()
			d.m.tr.AddLocalUser("failed", "earlier", nil)
			d.m.tr.FailSend("failed", "refused")
			d.command("list the files")
			prompt, run := <-sent, d.m.laptop.ctx
			id := prompt["client_id"].(string)
			d.record(`{"type":"ack","client_id":"` + id + `","disposition":"started"}`)
			d.record(`{"seq":6,"event":{"type":"agent_start"}}`)

			d.m.ta.SetValue(text)
			d.run(d.m.submit(false))
			if run.Err() != nil || d.m.laptop.prompt != id {
				t.Error("the run lost its file access")
			}
			d.wantView("Wait for the laptop run to finish")
			if d.m.ta.Value() != text {
				t.Errorf("composer = %q", d.m.ta.Value())
			}
			if d.m.tr.LastFailed() == nil {
				t.Error("the failed message is gone")
			}
			d.record(`{"type":"local_call","client_id":"` + id + `","id":"call","tool":"local_list","args":{"path":"."}}`)
			if got := <-sent; got["type"] != "local_result" || got["value"] == "Laptop request refused" {
				t.Errorf("sent %v", got)
			}
		})
	}
}

// What the client answers itself does not touch the run, and stays.
func TestLocalCommandsWorkDuringLaptopRun(t *testing.T) {
	d := newDriver(t, 200)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.event(6, `{"type":"agent_start"}`)
	d.command("/workspace status")
	d.wantView("Laptop workspace · ")
	if d.m.ta.Value() != "" {
		t.Error("the command stayed in the composer")
	}
}

// The model and effort lists send a command too, without the composer.
func TestPickedCommandLeavesLaptopRunAlone(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.event(6, `{"type":"agent_start"}`)
	d.command("/effort")
	d.key("enter")
	d.wantView("Wait for the laptop run to finish")
	if len(d.m.outbox) != 0 {
		t.Error("sent a command into the run")
	}
}
