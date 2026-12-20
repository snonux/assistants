package runner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	goneBot  = "66666666-6666-4666-8666-666666666666"
	linkBot  = "77777777-7777-4777-8777-777777777777"
	oldStamp = "20250101-000000-" + goneBot
)

// oldHome lays out a home as the versions before bot users left it:
// everything the runner's, open to "others", and in it what a hostile
// bot could have prepared for the day its tree changes owners. It
// returns a directory outside the home that the home points at.
func oldHome(t *testing.T, s *Server) string {
	t.Helper()
	outside := filepath.Join(filepath.Dir(s.Home), "outside")
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	a, b := filepath.Join(s.Home, "bots", bot), filepath.Join(s.Home, "bots", botB)
	write(filepath.Join(outside, "secret"), "outside the home", 0o644)
	write(filepath.Join(a, "MEMORY.md"), "memory of A", 0o644)
	write(filepath.Join(a, "memory", "topic.md"), "a topic", 0o644)
	write(filepath.Join(a, "sessions", "chat.jsonl"), `{"chat":"of A"}`, 0o644)
	write(filepath.Join(a, "private"), "0600", 0o600)
	write(filepath.Join(b, "MEMORY.md"), "memory of B", 0o644)
	write(filepath.Join(s.Home, "trash", oldStamp, "MEMORY.md"), "deleted", 0o644)
	write(filepath.Join(s.Home, "trash", "chats", bot, "old.jsonl"), "{}", 0o644)
	write(filepath.Join(s.Home, "trash", "chats", goneBot, "x.jsonl"), "{}", 0o644)
	write(filepath.Join(s.Home, "gif-frames", "f.png"), "png", 0o644)
	write(filepath.Join(s.Home, "uploads", chatA, "a.txt"), "sent", 0o644)
	old := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chtimes(filepath.Join(a, "sessions", "chat.jsonl"), old, old))
	// What a bot could plant: links out of the home, a hard link to
	// another bot's file, a FIFO, and a link in a bot directory's place.
	must(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(a, "escape")))
	must(os.Symlink(outside, filepath.Join(a, "outdir")))
	must(os.Symlink("../"+botB+"/MEMORY.md", filepath.Join(a, "sideways")))
	must(os.Link(filepath.Join(b, "MEMORY.md"), filepath.Join(a, "hard")))
	must(syscall.Mkfifo(filepath.Join(a, "fifo"), 0o644))
	must(os.Symlink(outside, filepath.Join(s.Home, "bots", linkBot)))
	must(os.Chmod(s.Home, 0o750))
	return outside
}

// An old home is moved to one user per bot: each tree is its bot's
// afterwards, with what was in it; nothing outside a tree changed,
// whatever the tree pointed at; what has no bot is closed; and a
// second run changes nothing.
func TestMigrateOldHome(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	s := newServer(t, false)
	outside := oldHome(t, s)
	before := snapshot(t, s, outside)
	c := serve(t, s) // the runner migrates before it answers
	uidA, okA := s.reg.lookup(bot)
	uidB, okB := s.reg.lookup(botB)
	if !okA || !okB || uidA == uidB {
		t.Fatalf("the bots' uids: %d %v, %d %v", uidA, okA, uidB, okB)
	}
	home := snapshot(t, s, s.Home)
	for _, want := range []string{
		"bots/" + bot + " " + itoa(uidA) + " drwxr-x---", "bots/" + bot + "/MEMORY.md " + itoa(uidA) + " -rw-r--r-- 11",
		"bots/" + bot + "/memory/topic.md " + itoa(uidA), "bots/" + bot + "/sessions/chat.jsonl " + itoa(uidA),
		"bots/" + bot + "/private " + itoa(uidA) + " -rw-------", "bots/" + bot + "/escape " + itoa(uidA) + " L",
		"bots/" + bot + "/outdir " + itoa(uidA) + " L", "bots/" + bot + "/hard " + itoa(uidA) + " -rw-r--r-- 11",
		"bots/" + botB + "/MEMORY.md " + itoa(uidB) + " -rw-r--r-- 11", "bots/" + linkBot + " 1000 L",
		"trash/chats/" + bot + " " + itoa(uidA) + " drwxr-x---", "trash/chats/" + bot + "/old.jsonl " + itoa(uidA),
		"trash/" + oldStamp + " 1000 drwxr-x---", "trash/chats/" + goneBot + " 1000 drwxr-x---", "gif-frames 1000 drwxr-x---",
		"uploads 1000 drwxr-x---", ".assistants 1000 drwx------", "bots 1000 drwxrwx--x", "trash 1000 drwxrwx--x",
	} {
		if !strings.Contains(home, want) {
			t.Errorf("want %q in the migrated home:\n%s", want, home)
		}
	}
	for _, bad := range []string{".old", ".new", ".ready", "fifo"} {
		if strings.Contains(home, bad) {
			t.Errorf("%q is left in the migrated home:\n%s", bad, home)
		}
	}
	if after := snapshot(t, s, outside); after != before {
		t.Errorf("the migration changed what a link pointed at, outside the home:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if fi, err := s.root.Stat("."); err != nil || fi.Mode().Perm() != modeHome {
		t.Errorf("the home's mode: %v", fi.Mode())
	}
	if got, _ := s.read(t, "bots/"+bot+"/hard"); got != "memory of B" {
		t.Errorf("the hard link's copy: %q", got)
	}
	if fi, _ := s.root.Lstat("bots/" + bot + "/sessions/chat.jsonl"); fi.ModTime().Year() != 2025 {
		t.Errorf("the chat's time was not kept: %v", fi.ModTime())
	}
	if data, _ := s.root.ReadFile(layoutFile); string(data) != layoutNow {
		t.Errorf("the marker: %q", data)
	}
	// The bot runs in its tree; the one whose directory is a link does not.
	if line := first(t, c, &Spawn{Bot: bot, SessionID: bot, Model: "m"}); !strings.Contains(line, `"uid":"`+itoa(uidA)+":") {
		t.Errorf("bot A after the migration: %s", line)
	}
	if _, err := c.Spawn(&Spawn{Bot: linkBot, SessionID: bot, Model: "m"}); err == nil {
		t.Error("a bot was started on a symlink")
	}
	// Again, also without the marker: nothing moves.
	settled := snapshot(t, s, s.Home)
	_ = s.root.Remove(layoutFile)
	s.migrate()
	if again := snapshot(t, s, s.Home); again != settled {
		t.Errorf("a second migration changed the home:\nfirst:\n%s\nsecond:\n%s", settled, again)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestMigrateRetriesUnlistedDirectories(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	for _, dir := range []string{"bots", "trash", "trash/chats", "."} {
		t.Run(dir, func(t *testing.T) {
			s := newServer(t, false)
			oldHome(t, s)
			var err error
			s.root, err = os.OpenRoot(s.Home)
			if err != nil {
				t.Fatal(err)
			}
			defer s.root.Close()
			if err := s.prepare(); err != nil {
				t.Fatal(err)
			}
			s.reg, err = openRegistry(s.root)
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.root.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(s.Home, dir)
			// Search is allowed so a lost listing does not prevent writing
			// the migration marker.
			if err := os.Chmod(filename, 0o311); err != nil {
				t.Fatal(err)
			}
			s.migrate()
			if err := os.Chmod(filename, before.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.root.Stat(layoutFile); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("migration marker must be absent while %s cannot be listed: %v", dir, err)
			}
			s.migrate()
			if data, err := s.root.ReadFile(layoutFile); err != nil || string(data) != layoutNow {
				t.Fatalf("marker after retry: %q, %v", data, err)
			}
			tree := "bots/" + bot
			uid, ok := s.reg.lookup(bot)
			if got, kind := s.look(tree); !ok || kind != "dir" || got != uid {
				t.Errorf("bot tree after retry: got %s owned by %d, want directory owned by %d", kind, got, uid)
			}
			if got, kind := s.look("trash/chats/" + bot); kind != "dir" || got != uid {
				t.Errorf("deleted chats after retry: got %s owned by %d, want directory owned by %d", kind, got, uid)
			}
			for _, name := range []string{"gif-frames", "trash/" + oldStamp, "trash/chats/" + goneBot} {
				if fi, err := s.root.Stat(name); err != nil || fi.Mode().Perm()&0o007 != 0 {
					t.Errorf("%s must be closed to other users after retry: %v, %v", name, fi, err)
				}
			}
		})
	}
}

func TestMigrationEntriesAllowsAbsentDirectory(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := &Server{root: root}
	failures := 0
	if entries := s.migrationEntries("trash/chats", &failures); len(entries) != 0 || failures != 0 {
		t.Fatalf("absent directory: got %d entries and %d failures", len(entries), failures)
	}
}

// A migration that stopped at any step is taken up where it was.
func TestMigrateAfterACrash(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	tree := "bots/" + bot
	stages := map[string]func(t *testing.T, s *Server, uid int){
		"half a copy": func(t *testing.T, s *Server, uid int) {
			if err := s.ensureGate(s.root, tree+sufNew, uid); err != nil {
				t.Fatal(err)
			}
			half, _ := s.root.OpenRoot(tree + sufNew)
			defer half.Close()
			_ = s.sw.as(s.bot(uid), func() error { return half.WriteFile("half-written", []byte("x"), 0o644) })
		},
		"copy complete": func(t *testing.T, s *Server, uid int) {
			if err := s.copyAside(tree, uid); err != nil {
				t.Fatal(err)
			}
		},
		"old tree moved away": func(t *testing.T, s *Server, uid int) {
			if err := s.copyAside(tree, uid); err != nil {
				t.Fatal(err)
			}
			_ = s.root.Rename(tree, tree+sufOld)
		},
		"copy in place, old tree left": func(t *testing.T, s *Server, uid int) {
			if err := s.copyAside(tree, uid); err != nil {
				t.Fatal(err)
			}
			_ = s.root.Rename(tree, tree+sufOld)
			_ = s.root.Rename(tree+sufReady, tree)
		},
	}
	for name, stage := range stages {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, false)
			oldHome(t, s)
			var err error
			if s.root, err = os.OpenRoot(s.Home); err != nil {
				t.Fatal(err)
			}
			if err := s.prepare(); err != nil {
				t.Fatal(err)
			}
			s.reg, _ = openRegistry(s.root)
			uid, _ := s.reg.assign(bot)
			stage(t, s, uid)
			s.root.Close()
			serve(t, s)
			home := snapshot(t, s, s.Home)
			if !strings.Contains(home, tree+"/MEMORY.md "+itoa(uid)+" -rw-r--r-- 11") || !strings.Contains(home, tree+"/sessions/chat.jsonl "+itoa(uid)) {
				t.Errorf("the tree after the restart:\n%s", home)
			}
			for _, bad := range []string{sufOld, sufNew, sufReady, "half-written"} {
				if strings.Contains(home, bad) {
					t.Errorf("%q is left:\n%s", bad, home)
				}
			}
		})
	}
}
