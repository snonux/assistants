package api

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/schedules"
)

func TestFullSyncAcknowledgements(t *testing.T) {
	a, b, pair := fullPair(t)
	bot, chat := a.bot("test").ID, bots.NewID()
	writeSession(t, a.home, bot, chat)
	syncNow(t, pair)

	// Each side has handled a different command since the last pass.
	send := func(e *env, id, disposition string, wantDelivery bool) {
		t.Helper()
		c, err := e.server.Chats.Open(bot, chat)
		if err != nil {
			t.Fatal(err)
		}
		delivered := false
		got, err := c.Once(id, func() (string, error) {
			delivered = true
			return disposition, nil
		})
		if err != nil || got != disposition || delivered != wantDelivery {
			t.Fatalf("%s: disposition %q, err %v, delivered %t, want %t", id, got, err, delivered, wantDelivery)
		}
	}
	send(a, "first", pirpc.Handled, true)
	send(b, "second", pirpc.Handled, true)
	send(a, "pending", pirpc.Queued, true)
	syncNow(t, pair)
	send(a, "second", pirpc.Handled, false)
	send(b, "first", pirpc.Handled, false)
	// A queued prompt that pi has not seen must still be retryable elsewhere.
	send(b, "pending", pirpc.Handled, true)
}

func TestFullSyncImportRetry(t *testing.T) {
	a, b, pair := fullPair(t)
	bot := a.bot("test").ID
	x := exchange{ID: bots.NewID(), Prompt: "hello", Answer: "answer", Model: "provider/model", Sent: time.Now(), Finished: time.Now()}
	send := func(e *env) receipt {
		t.Helper()
		var r receipt
		if code := e.do("POST", "/api/bots/"+bot+"/chats/import", x, &r); code != 200 || r.Chat == "" || r.Revision != x.ID {
			t.Fatalf("import status %d, receipt %+v", code, r)
		}
		return r
	}
	original := send(a)
	syncNow(t, pair)
	if retry := send(b); retry != original {
		t.Fatalf("retry created another chat: got %+v, want %+v", retry, original)
	}
}

func TestFullSyncInFlightSchedule(t *testing.T) {
	a, b, pair := fullPair(t)
	bot, id := a.bot("test").ID, bots.NewID()
	// Reopen a store as it was just before the coordinator crashed mid-run.
	path := filepath.Join(a.config, "schedules.json")
	data := fmt.Sprintf(`{"schedules":[{"bot":%q,"id":%q,"in_flight":true}]}`, bot, id)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := schedules.Open(path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	a.server.Schedules = schedules.NewScheduler(store, schedules.Deps{}, time.Minute)
	if err := pair.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Receiver-side validation also rejects running jobs. Check that the
	// coordinator itself withheld the object before it could be sent.
	m, err := pair.Local.List(t.Context())
	if err != nil || !m.Deferred["state/schedules"] || len(b.server.Schedules.List(bot)) != 0 {
		t.Fatalf("in-flight schedule not withheld: deferred %v, err %v", m.Deferred, err)
	}
	a.server.Schedules.Recover()
	syncNow(t, pair)
	s, err := b.server.Schedules.Get(bot, id)
	if err != nil || s.LastRun == nil || s.LastRun.Status != schedules.Failed {
		t.Fatalf("missing recovered run: %+v, err %v", s.LastRun, err)
	}
}

func TestFullSyncDailyBudget(t *testing.T) {
	a, b, pair := fullPair(t)
	day := time.Now().UTC().Format(time.DateOnly)
	for i, e := range []*env{a, b} {
		path := filepath.Join(e.config, "state", "usage.json")
		data := fmt.Sprintf(`{"day":%q,"requests":%d,"tokens":7,"images":1,"cost_usd":0.25}`, day, i+1)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		e.server.UsageProxy = llmproxy.New(llmproxy.Config{StateFile: path, Limits: llmproxy.Limits{Requests: 3}})
		if e.server.UsageProxy.Budget(true) != "" {
			t.Fatal("local usage alone exhausted the budget")
		}
	}
	want := llmproxy.Usage{Day: day, Requests: 3, Tokens: 14, Images: 2, CostUSD: 0.5}
	check := func(p *llmproxy.Proxy) {
		t.Helper()
		if got := p.Usage(); got != want || p.Budget(true) == "" {
			t.Fatalf("combined usage %+v, want %+v and exhausted budget", got, want)
		}
	}
	for range 2 {
		syncNow(t, pair)
		check(a.server.UsageProxy)
		check(b.server.UsageProxy)
	}
	// A restart must enforce the same cap even before reconnecting.
	p := llmproxy.New(llmproxy.Config{StateFile: filepath.Join(a.config, "state", "usage.json"), Limits: llmproxy.Limits{Requests: 3}})
	if err := p.EnablePeerUsage(); err != nil {
		t.Fatal(err)
	}
	check(p)
}
