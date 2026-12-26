package api

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/groupchat"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/shares"
	"git.buetow.org/assistants/internal/vault"
)

func fullEnv(t *testing.T) *env {
	e := newEnv(t)
	s := e.server
	s.FullSync = true
	s.LoadReadMarks()
	s.Chats.Acks = chats.OpenAckLog(filepath.Join(e.config, "state", "acks.json"))
	s.GroupChat = groupchat.Open(filepath.Join(e.config, "room.json"), nil, nil)
	s.UsageProxy = llmproxy.New(llmproxy.Config{StateFile: filepath.Join(e.config, "state", "usage.json")})
	var err error
	s.Shares, err = shares.New(filepath.Join(e.config, "shares"))
	if err != nil {
		t.Fatal(err)
	}
	s.Shares.EnableReplication()
	s.Vault, err = vault.Open(filepath.Join(e.config, "vault"), "test-only", "", bots.NewID)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestFullReplica(t *testing.T) {
	a, b := fullEnv(t), fullEnv(t)
	b.server.Passive = true
	syncer := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	label, pw, sites := "sample", "private-fixture", []string{"https://example.test"}
	login, err := a.server.Vault.Create(vault.Change{Label: &label, Origins: &sites, Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	src, err := a.server.Bots.Create(bots.Bot{Name: "test", Web: true, Images: true, Skills: []string{"example"}, DisabledTools: []string{"ls"}, Browsing: bots.Browsing{Browser: true, BrowserSubmit: "allow-domains", BrowserDomains: []string{"example.test"}, Vault: []string{login.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	src, err = a.server.Bots.SetAvatar(src.ID, tinyPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	file := "bots/" + src.ID + "/research/report.txt"
	if err = a.server.Home.Write(file, []byte("report")); err != nil {
		t.Fatal(err)
	}
	if a.do("PUT", "/api/settings", map[string]any{"editor_keys": "vi"}, nil) != 200 {
		t.Fatal("settings")
	}
	if st := syncNow(t, syncer); st.ConflictCount != 0 {
		t.Fatal("unexpected conflict")
	}
	dst, err := b.server.Bots.Get(src.ID)
	if err != nil || !dst.Web || !dst.Images || !dst.Browser || dst.BrowserSubmit != "allow-domains" || len(dst.Skills) != 1 || len(dst.DisabledTools) != 1 || len(dst.Vault) != 1 || dst.Vault[0] != login.ID {
		t.Fatal("incomplete access", err)
	}
	if dst.AvatarVersion != src.AvatarVersion || !bytes.Equal(a.server.Bots.Avatar(src.ID), b.server.Bots.Avatar(src.ID)) {
		t.Fatal("picture differs")
	}
	if b.server.readHome(file) != "report" || b.server.loadSettings().EditorKeys != "vi" {
		t.Fatal("workspace or settings")
	}
	if secret, err := b.server.Vault.Secret(login.ID); err != nil || secret != pw {
		t.Fatal("login missing")
	}
	if err = b.server.Vault.Delete(login.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = b.server.Bots.Update(src.ID, func(bot *bots.Bot) { bot.Web = false; bot.Vault = nil }); err != nil {
		t.Fatal(err)
	}
	syncNow(t, syncer)
	back, _ := a.server.Bots.Get(src.ID)
	if back.Web || len(back.Vault) > 0 || len(a.server.Vault.List()) != 0 {
		t.Fatal("revocation not returned")
	}
	if st := syncNow(t, syncer); st.Sent+st.Received+st.ConflictCount != 0 {
		t.Fatal("pair did not settle")
	}
}

func TestFullReplicaUpgrade(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	pair := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	bot, _ := a.server.Bots.Create(bots.Bot{Name: "original", Web: true})
	syncNow(t, pair)
	_, err := b.server.Bots.Update(bot.ID, func(v *bots.Bot) { v.Images = true })
	if err != nil {
		t.Fatal(err)
	}
	a.server.FullSync = true
	if pair.Run(t.Context()) == nil {
		t.Fatal("mixed-mode peer accepted")
	}
	b.server.FullSync = true
	a.server.markRead(bots.NewID(), time.Now())
	syncNow(t, pair)
	peer, _ := b.server.Bots.Get(bot.ID)
	if peer.Images || !peer.Web {
		t.Fatal("wrong bootstrap direction")
	}
	other, _ := b.server.Bots.Create(bots.Bot{Name: "other", Images: true})
	syncNow(t, pair)
	copy, err := a.server.Bots.Get(other.ID)
	if err != nil || !copy.Images {
		t.Fatal("peer-created grants lost")
	}
	root := filepath.Join(a.home, "bots", bot.ID)
	if err = os.Symlink("/outside", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	d := ReplicaFiles{a.server}
	for _, name := range []string{"../bad", ".pi/auth.json", "sessions/invalid", "link", "memory/note.md"} {
		if data, err := d.Read("file/" + bot.ID + "/" + name); err == nil && data != nil {
			t.Fatal("unexpected file", name)
		}
	}
}

func TestDeleteMessageAcrossReplicas(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	pair := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	bot, _ := a.server.Bots.Create(bots.Bot{Name: "original"})
	chat := bots.NewID()
	writeSession(t, a.home, bot.ID, chat)
	syncNow(t, pair)
	url := "/api/bots/" + bot.ID + "/chats/" + chat + "/messages/delete"
	if b.do("POST", url, fields{"entries": []string{"m1", "missing"}}, nil) != 409 {
		t.Fatal("stale edit")
	}
	if b.do("POST", url, fields{"entries": []string{"m1"}}, nil) != 200 {
		t.Fatal("delete")
	}
	syncNow(t, pair)
	for _, e := range []*env{a, b} {
		history, err := e.server.Sessions.Read(bot.ID, chat)
		if err != nil || len(history.Entries) != 1 || history.Entries[0].ID != "m2" {
			t.Fatal("wrong message deleted", err)
		}
	}
}

func TestFullSyncConcurrentVaultAndShares(t *testing.T) {
	a, b := fullEnv(t), fullEnv(t)
	b.server.Passive = true
	pair := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	sh := &shares.Share{Title: "sample"}
	if err := a.server.Shares.Create(sh, [][]byte{tinyPNG(t)}); err != nil {
		t.Fatal(err)
	}
	for i, e := range []*env{a, b} {
		label, pw, sites := []string{"one", "two"}[i], "private-fixture", []string{"https://example.test"}
		if _, err := e.server.Vault.Create(vault.Change{Label: &label, Origins: &sites, Password: &pw}); err != nil {
			t.Fatal(err)
		}
	}
	if st := syncNow(t, pair); st.ConflictCount != 0 {
		t.Fatal("failed merge")
	}
	if len(a.server.Vault.List()) != 2 || len(b.server.Vault.List()) != 2 {
		t.Fatal("lost credentials")
	}
	if _, err := b.server.Shares.Get(sh.ID); err != nil {
		t.Fatal("share missing")
	}
	if err := b.server.Shares.Delete(sh.ID); err != nil {
		t.Fatal(err)
	}
	syncNow(t, pair)
	if _, err := a.server.Shares.Get(sh.ID); err == nil {
		t.Fatal("share still active")
	}
}
