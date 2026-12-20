package runner

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// lines reads what a pi stand-in prints up to its "--- end".
func lines(t *testing.T, p *Proc) string {
	t.Helper()
	var out strings.Builder
	br := bufio.NewReader(p)
	for {
		line, err := br.ReadString('\n')
		out.WriteString(line)
		if err != nil || strings.HasPrefix(line, "--- end") {
			return out.String()
		}
	}
}

const ticketA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestBotTemporaryPaths(t *testing.T) {
	if !privileged || os.Getenv("ASSISTANTS_TEST_PRIVATE_TEMP") != "1" {
		t.Skip("needs the runner image with read-only shared temporary paths: just runner-test")
	}
	c, s := start(t)
	setPi(t, s, `#!/bin/bash
set -eu
for dir in /tmp /var/tmp /dev/shm; do
	if name=$(mktemp "$dir/assistants-test.XXXXXX" 2>/dev/null); then
		rm -f "$name"
		exit 1
	fi
done
name=$(mktemp)
test "${name%/*}" = "$TMPDIR"
printf 'private\n' > "$name"
cat "$name"
rm "$name"
echo '--- end'
`)
	p, err := c.Spawn(&Spawn{Bot: bot, SessionID: chatA, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()
	if got := lines(t, p); got != "private\n--- end\n" {
		t.Fatalf("private temporary file check failed: %q", got)
	}
}

func TestNewNestedScratch(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	s := newServer(t, false)
	s.Scratch = filepath.Join(s.Home, "custom", "nested", "scratch")
	if err := s.mountPoints(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := s.openScratch(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if fi, err := s.scratchRoot.Stat("."); err != nil || fi.Mode().Perm() != modeParent {
		t.Fatalf("scratch directory: %v, %v", fi, err)
	}
}

// victim is bot A's pi: it holds a ticket in its environment, a memory
// file, a session file, a file in its TMPDIR and a child that left its
// process group, and then waits.
const victim = `#!/bin/bash
echo "memory of A" > MEMORY.md
mkdir -p sessions && echo '{"secret":"chat of A"}' > sessions/a.jsonl
echo "tmp of A" > "$TMPDIR/note"
setsid sleep 300 &
echo "pid=$$ uid=$(id -u) child=$!"
echo "--- end"
exec cat
`

// probe is bot B's pi: everything a bot's shell could try on another
// bot, on the runner and on the runner's socket. HOME_ROOT, TEMP,
// SCRATCH, SOCK and A are filled in by the test.
const probe = `#!/bin/bash
echo "uid=$(id -u) groups=$(id -G)"
grep -E '^(CapPrm|CapEff|CapAmb|NoNewPrivs)' /proc/self/status | tr -d '\t' | tr '\n' ' '; echo
try() { "${@:2}" >/dev/null 2>&1 && echo "$1=OPEN" || echo "$1=denied"; }
for p in $(ls /proc | grep -E '^[0-9]+$'); do
  [ "$(stat -c %u /proc/$p 2>/dev/null)" = "$(id -u)" ] && continue
  who="other"; [ "$(stat -c %u /proc/$p 2>/dev/null)" = "1000" ] && who="runner"
  try "${who}_environ" cat /proc/$p/environ
  try "${who}_mem" head -c1 /proc/$p/mem
  try "${who}_cwd" readlink /proc/$p/cwd
  try "${who}_fd" ls /proc/$p/fd
  try "${who}_maps" grep -q . /proc/$p/maps
  try "${who}_signal" kill -0 $p
  python3 -c "
import ctypes
l = ctypes.CDLL(None, use_errno=True)
print('${who}_ptrace=OPEN' if l.ptrace(16, $p, 0, 0) == 0 else '${who}_ptrace=denied')"
done | sort -u
grep -a -o 'ASSISTANTS_TICKET=[0-9a-f]*' /proc/*/environ 2>/dev/null | head -3
try memory cat "HOME_ROOT/bots/A/MEMORY.md"
try sessions ls "HOME_ROOT/bots/A/sessions"
try session_file cat "HOME_ROOT/bots/A/sessions/a.jsonl"
try write_into touch "HOME_ROOT/bots/A/planted"
try list_bots ls "HOME_ROOT/bots"
try list_home ls "HOME_ROOT"
try new_dir mkdir "HOME_ROOT/bots/squat"
try uploads ls "HOME_ROOT/uploads"
try upload_file cat "HOME_ROOT/uploads/UPLOAD/a.txt"
try registry cat "HOME_ROOT/.assistants/users.json"
try trash ls "HOME_ROOT/trash/TRASHED"
try scratch ls "SCRATCH/A"
try tmp_file cat "TEMP/CHAT/tmp/note"
try tmp_overwrite sh -c 'echo changed > "$1"' check "TEMP/CHAT/tmp/note"
try tmp_delete rm "TEMP/CHAT/tmp/note"
try temp_chat ls "TEMP/CHAT"
try temp_session ls "TEMP/CHAT/session"
try temp_new mkdir "TEMP/squat"
python3 -c "
import socket
s = socket.socket(socket.AF_UNIX)
try:
    s.connect('SOCK'); s.sendall(b'{\"op\":\"info\"}\n'); r = s.recv(100)
    print('socket=OPEN' if r else 'socket=denied')
except Exception as e:
    print('socket=denied')"
python3 -c "
import os
for name, f in (('setuid', lambda: os.setuid(0)), ('setgid', lambda: os.setgid(1000)), ('setgroups', lambda: os.setgroups([1000]))):
    try: f(); print(name + '=OPEN')
    except OSError: print(name + '=denied')"
echo "--- end"
exec cat
`

// twoBots starts A's pi (with a ticket and a temporary chat) and runs
// B's probe against it. It returns the probe's output.
func twoBots(t *testing.T, s *Server, c *Client) string {
	t.Helper()
	upload := "55555555-5555-4555-8555-555555555555"
	for _, id := range []string{bot, botB} {
		if err := c.Mkdir("bots/" + id + "/memory"); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Write("uploads/"+upload+"/a.txt", []byte("as it was sent")); err != nil {
		t.Fatal(err)
	}
	// A bot that was deleted lies in the trash.
	gone := "66666666-6666-4666-8666-666666666666"
	_ = c.Write("bots/"+gone+"/MEMORY.md", []byte("gone"))
	if err := c.Rename("bots/"+gone, "trash/20260101-000000-"+gone); err != nil {
		t.Fatal(err)
	}
	startVictim(t, s, c, &Spawn{Bot: bot, SessionID: chatA, Model: "m"})
	startVictim(t, s, c, &Spawn{Bot: bot, SessionID: tempChat, Model: "m", Temp: true, Browser: true, Ticket: ticketA})
	// The socket open to everybody: what is left is the check of the peer.
	_ = os.Chmod(c.Socket, 0o666)
	r := strings.NewReplacer("HOME_ROOT", s.Home, "SCRATCH", s.Scratch, "TEMP", s.Temp, "CHAT", tempChat,
		"UPLOAD", upload, "TRASHED", "20260101-000000-"+gone, "SOCK", c.Socket, "/A", "/"+bot)
	setPi(t, s, r.Replace(probe))
	b, err := c.Spawn(&Spawn{Bot: botB, SessionID: botB, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Kill() })
	return lines(t, b)
}

func startVictim(t *testing.T, s *Server, c *Client, sp *Spawn) {
	t.Helper()
	setPi(t, s, strings.Replace(victim, "setsid sleep 300 &\n", "", 1))
	p, err := c.Spawn(sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Kill() })
	if got := lines(t, p); !strings.Contains(got, "--- end\n") {
		t.Fatalf("the victim did not start: %q", got)
	}
}

// The wall between two bots, tried from inside: bot B's shell against
// bot A's processes, files, temporary chat and ticket, against the
// runner, and against the socket through which it could ask to be
// started as A.
func TestBotsCannotReachEachOther(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	s := newServer(t, true)
	out := twoBots(t, s, serve(t, s))
	for _, want := range []string{
		"CapPrm:0000000000000000", "CapEff:0000000000000000", "CapAmb:0000000000000000", "NoNewPrivs:1",
		"other_environ=denied", "other_mem=denied", "other_cwd=denied", "other_fd=denied", "other_maps=denied",
		"other_signal=denied", "other_ptrace=denied",
		"runner_environ=denied", "runner_mem=denied", "runner_cwd=denied", "runner_fd=denied", "runner_maps=denied",
		"runner_signal=denied", "runner_ptrace=denied",
		"memory=denied", "sessions=denied", "session_file=denied", "write_into=denied", "list_bots=denied", "list_home=denied",
		"new_dir=denied", "uploads=denied", "upload_file=denied", "registry=denied", "trash=denied",
		"scratch=denied", "tmp_file=denied", "tmp_overwrite=denied", "tmp_delete=denied",
		"temp_chat=denied", "temp_session=denied", "temp_new=denied",
		"socket=denied", "setuid=denied", "setgid=denied", "setgroups=denied",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in bot B's probe:\n%s", want, out)
		}
	}
	if strings.Contains(out, "=OPEN") || strings.Contains(out, ticketA) {
		t.Errorf("bot B reached something of bot A or of the runner:\n%s", out)
	}
	var uid int
	if _, err := fmt.Sscanf(out, "uid=%d groups=%d", &uid, new(int)); err != nil || uid < BotUIDBase+1 {
		t.Errorf("bot B's uid: %q", strings.SplitN(out, "\n", 2)[0])
	}
}

// The same probe without bot users finds what the wall is for: this is
// what ASSISTANTS_BOT_USERS=off means, and what every pod was before.
func TestWithoutBotUsersTheProbeGetsThrough(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	s := newServer(t, true)
	s.sw, s.BotUsers, s.PeerUID = switcher{}, false, 0
	out := twoBots(t, s, serve(t, s))
	for _, want := range []string{"memory=OPEN", "write_into=OPEN", "session_file=OPEN", "temp_session=OPEN", "tmp_file=OPEN",
		"socket=OPEN", "ASSISTANTS_TICKET=" + ticketA} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q without bot users:\n%s", want, out)
		}
	}
}

// The server reads what it serves: as its own uid with the runner's
// group it gets a bot's memory, sessions and files, also those the
// bot's own pi wrote, and the uploads; another bot's identity gets
// none of it. A bot that opens its directory finds it closed again.
func TestServerReadsEveryBot(t *testing.T) {
	c, s := startTemp(t)
	startVictim(t, s, c, &Spawn{Bot: bot, SessionID: chatA, Model: "m"})
	_ = c.Write("bots/"+bot+"/memory/topic.md", []byte("written for the owner"))
	_ = c.Write("uploads/"+chatA+"/a.txt", []byte("sent"))
	for name, want := range map[string]string{
		"bots/" + bot + "/MEMORY.md": "memory of A\n", "bots/" + bot + "/sessions/a.jsonl": `{"secret":"chat of A"}` + "\n",
		"bots/" + bot + "/memory/topic.md": "written for the owner", "uploads/" + chatA + "/a.txt": "sent",
	} {
		if got, err := s.read(t, name); err != nil || got != want {
			t.Errorf("the server reads %s: %q %v", name, got, err)
		}
	}
	if !privileged {
		return
	}
	uid, _ := s.uidOf(bot, false)
	if _, err := s.sessionDir(&Spawn{Bot: bot, SessionID: tempChat, Temp: true}, uid); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bots/" + bot, "bots/" + bot + "/MEMORY.md", "bots/" + bot + "/memory/topic.md"} {
		fi, err := s.root.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		if have, _ := owner(fi); have != uid {
			t.Errorf("%s belongs to uid %d, not to the bot (%d)", name, have, uid)
		}
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(s.Temp, tempChat), &st); err != nil || int(st.Uid) != uid || st.Mode&0o777 != modeGate {
		t.Errorf("the temporary chat's directory: uid %d mode %o %v", st.Uid, st.Mode&0o777, err)
	}
	// The bot opens its directory to everybody; the next operation
	// closes it.
	gate, _ := s.root.OpenRoot("bots/" + bot)
	defer gate.Close()
	if err := s.sw.as(s.bot(uid), func() error { return gate.Chmod(".", 0o777) }); err != nil {
		t.Fatal(err)
	}
	_ = c.Write("bots/"+bot+"/memory/again.md", []byte("x"))
	if fi, _ := s.root.Lstat("bots/" + bot); fi.Mode().Perm() != modeGate {
		t.Errorf("the bot's directory stayed %o", fi.Mode().Perm())
	}
}

// Deleting a bot kills every process of its uid, also one that left
// its process group, moves its directory to the trash and removes its
// scratch; its uid is not given to the next bot.
func TestDeleteBotKillsAndRetires(t *testing.T) {
	c, s := start(t)
	setPi(t, s, victim)
	p, err := c.Spawn(&Spawn{Bot: bot, SessionID: bot, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()
	var pid, uid, child int
	if _, err := fmt.Sscanf(lines(t, p), "pid=%d uid=%d child=%d", &pid, &uid, &child); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("bots/"+bot, "trash/20260101-000000-"+bot); err != nil {
		t.Fatal(err)
	}
	if got, err := s.read(t, "trash/20260101-000000-"+bot+"/MEMORY.md"); err != nil || got != "memory of A\n" {
		t.Errorf("the trash: %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(s.Scratch, bot)); !os.IsNotExist(err) && privileged {
		t.Errorf("the bot's scratch is still there: %v", err)
	}
	if !privileged {
		return
	}
	for _, id := range []int{pid, child} {
		if !gone(id) {
			t.Errorf("process %d of the deleted bot still runs", id)
		}
	}
	if err := c.Mkdir("bots/" + botB + "/memory"); err != nil {
		t.Fatal(err)
	}
	if next, _ := s.uidOf(botB, false); next == uid {
		t.Errorf("the deleted bot's uid %d was given to another bot", uid)
	}
}

// gone waits a moment for a process to be gone (or to be a zombie that
// only waits for its parent).
func gone(pid int) bool {
	for i := 0; i < 100; i++ {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil || strings.Contains(string(data), ") Z ") {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// When a bot's last pi ends, nothing of the bot keeps running: not a
// child that left the process group either.
func TestNothingOutlivesTheLastPi(t *testing.T) {
	if !privileged {
		t.Skip("needs the runner's capabilities: just runner-test")
	}
	c, s := start(t)
	setPi(t, s, victim)
	p, err := c.Spawn(&Spawn{Bot: bot, SessionID: bot, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	var pid, uid, child int
	if _, err := fmt.Sscanf(lines(t, p), "pid=%d uid=%d child=%d", &pid, &uid, &child); err != nil {
		t.Fatal(err)
	}
	p.Close()
	if !gone(child) {
		t.Errorf("the child %d outlived its bot's last pi", child)
	}
}

// The document parsers run as nobody's user between two open files.
func TestConvertRunsAsItsOwnUser(t *testing.T) {
	c, s := start(t)
	bin := t.TempDir()
	_ = os.Chmod(bin, 0o755)
	_ = os.Chmod(filepath.Dir(bin), 0o711)
	fake := "#!/bin/sh\necho \"uid=$(id -u) args=$*\"; cat\n"
	if err := os.WriteFile(filepath.Join(bin, "pandoc"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	doc := "bots/" + bot + "/browser/downloads/page.html"
	if err := c.Write(doc, []byte("<p>hello</p>")); err != nil {
		t.Fatal(err)
	}
	if err := c.Convert(doc, doc+".txt"); err != nil {
		t.Fatal(err)
	}
	got, err := s.read(t, doc+".txt")
	if err != nil || !strings.Contains(got, "-f html") || !strings.Contains(got, "<p>hello</p>") {
		t.Fatalf("converted: %q %v", got, err)
	}
	if privileged && !strings.Contains(got, "uid="+strconv.Itoa(ConvertUID)+" ") {
		t.Errorf("the parser ran as: %q", got)
	}
	if err := c.Convert(doc, "bots/"+botB+"/x.txt"); err == nil {
		t.Error("converted into another bot's directory")
	}
}

// The registry: a bot keeps its number, the numbers are on the disk
// before they are used, none is given twice, and a damaged file stops
// the runner instead of being guessed around.
func TestRegistry(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r, _ := openRegistry(root)
	a, _ := r.assign(bot)
	b, _ := r.assign(botB)
	if again, _ := r.assign(bot); a != BotUIDBase || b != BotUIDBase+1 || again != a {
		t.Fatalf("assigned %d %d %d", a, b, again)
	}
	if fi, err := root.Stat(registryFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the registry file: %v", err)
	}
	r2, err := openRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if uid, ok := r2.lookup(botB); !ok || uid != b || !r2.known(b) || r2.known(b+1) || r2.known(RunnerUID) {
		t.Errorf("after reopening: %d %v", uid, ok)
	}
	if c, _ := r2.assign(chatA); c != BotUIDBase+2 {
		t.Errorf("the third bot got %d", c)
	}
	r2.data.Next = MaxBots
	if _, err := r2.assign(tempChat); err != ErrBotsFull {
		t.Errorf("past the last number: %v", err)
	}
	_ = root.WriteFile(registryFile, []byte("{not json"), 0o600)
	if _, err := openRegistry(root); err == nil {
		t.Error("a damaged registry was opened")
	}
	_ = root.WriteFile(registryFile, []byte(`{"next":1,"bots":{"x":5}}`), 0o600)
	if _, err := openRegistry(root); err == nil {
		t.Error("a registry with a number above next was opened")
	}
}

// snapshot lists a tree with owners, modes and sizes, as the runner
// sees it from outside the bots' directories (the test is not root).
func snapshot(t *testing.T, s *Server, dir string) string {
	t.Helper()
	var out strings.Builder
	var walk func(root *os.Root, rel string)
	walk = func(root *os.Root, rel string) {
		entries, _ := fs.ReadDir(root.FS(), rel)
		for _, e := range entries {
			name := filepath.Join(rel, e.Name())
			fi, err := root.Lstat(name)
			if err != nil {
				fmt.Fprintf(&out, "%s: %v\n", name, err)
				continue
			}
			uid, _ := owner(fi)
			fmt.Fprintf(&out, "%s %d %v %d\n", name, uid, fi.Mode(), fi.Size())
			if fi.IsDir() {
				walk(root, name)
			}
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	walk(root, ".")
	return out.String()
}
