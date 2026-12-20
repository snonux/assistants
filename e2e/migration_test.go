//go:build e2e

package e2e

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

const (
	migrationToken = "migration-test-local-token"
	migrationChat  = "11111111-1111-4111-8111-111111111111"
	migrationFile  = "2026-12-19T10-00-00-000Z_" + migrationChat + ".jsonl"
	migrationText  = "A conversation from the old home"
	migrationData  = `{"type":"session","version":3,"id":"` + migrationChat + `","timestamp":"2026-12-19T10:00:00Z"}
{"type":"message","id":"record1","parentId":null,"timestamp":"2026-12-19T10:00:01Z","message":{"role":"user","content":"` + migrationText + `"}}
`
)

type migrationPod struct {
	t                     *testing.T
	image, home, cfg, run string
}

func TestSecurityHomeMigration(t *testing.T) {
	image := os.Getenv("E2E_MIGRATION_IMAGE")
	if image == "" {
		t.Skip("set E2E_MIGRATION_IMAGE to a local image, or run just e2e-migration")
	}
	p := migrationPod{t: t, image: image}
	p.home, p.cfg, p.run = p.volume(), p.volume(), p.volume()
	a, b := p.seedOldHome()

	c, runner, stop := p.start(false)
	p.checkContents(c, a)
	ids := p.checkOwners(runner, a, b)
	before := p.snapshot(runner, a, b)
	stop()

	c, runner, stop = p.start(false)
	defer stop()
	p.checkContents(c, a)
	if after := p.snapshot(runner, a, b); before != after {
		t.Fatalf("the second start changed the migrated layout:\nfirst:\n%s\nsecond:\n%s", before, after)
	}
	if got := p.checkOwners(runner, a, b); got != ids {
		t.Fatalf("ownership changed after restart: got %v, want %v", got, ids)
	}
}

// Use the old runner mode to make real bot profiles and write the
// fixture as the user that owned every file in an old home.
func (p migrationPod) seedOldHome() (string, string) {
	p.t.Helper()
	c, runner, stop := p.start(true)
	defer stop()
	a, err := c.CreateBot(bots.Bot{Name: "Migration A"})
	if err != nil {
		p.t.Fatal(err)
	}
	b, err := c.CreateBot(bots.Bot{Name: "Migration B"})
	if err != nil {
		p.t.Fatal(err)
	}
	p.command("exec", "--user", "1000:1000", runner, "bash", "-ec", `
		cd /home/agent/bots
		mkdir -p "$1/sessions"
		printf '%s' "$4" > "$1/sessions/$3"
		printf 'old memory' > "$1/MEMORY.md"
		printf 'old file' > "$1/note.txt"
		printf 'other bot file' > "$2/note.txt"
		test ! -e /home/agent/.assistants/layout
	`, "seed", a.ID, b.ID, migrationFile, migrationData)
	p.checkContents(c, a.ID)
	return a.ID, b.ID
}

func (p migrationPod) checkContents(c *client.Client, bot string) {
	p.t.Helper()
	chats, err := c.Chats(bot)
	if err != nil || len(chats) != 1 || chats[0].ID != migrationChat || chats[0].Preview != migrationText {
		p.t.Fatalf("the old chat was not listed: %+v, %v", chats, err)
	}
	history, err := c.Messages(bot, migrationChat)
	if err != nil || history == nil || len(history.Entries) != 1 || sessions.Text(history.Entries[0].Message) != migrationText {
		p.t.Fatalf("the old history was not served: %+v, %v", history, err)
	}
	memory, err := c.Memory(bot)
	if err != nil || len(memory) != 1 || memory[0].Name != "MEMORY.md" || memory[0].Content != "old memory" {
		p.t.Fatalf("the old memory was not served: %+v, %v", memory, err)
	}
	file, err := c.File("bots/" + bot + "/note.txt")
	if err != nil || string(file) != "old file" {
		p.t.Fatalf("the old file was not served: %q, %v", file, err)
	}
}

func (p migrationPod) checkOwners(runner, a, b string) [2]string {
	p.t.Helper()
	root := "/home/agent/bots/"
	ids := [2]string{
		p.command("exec", runner, "stat", "-c", "%u", root+a),
		p.command("exec", runner, "stat", "-c", "%u", root+b),
	}
	if ids[0] == ids[1] {
		p.t.Fatalf("the bots still share a user: %v", ids)
	}
	for _, id := range ids {
		uid, err := strconv.Atoi(id)
		if err != nil || uid < 20000 {
			p.t.Fatalf("expected a dedicated bot UID, got %q", id)
		}
	}
	if got := p.command("exec", "--user", ids[0]+":"+ids[0], runner, "cat", root+a+"/note.txt"); got != "old file" {
		p.t.Fatalf("the first bot cannot read its own file: %q", got)
	}
	p.command("exec", "--user", ids[1]+":"+ids[1], runner, "sh", "-ec", `
		test "$(cat "$1/note.txt")" = 'other bot file'
		shift
		for file do
			if test -r "$file"; then
				printf 'the second bot can read %s\n' "$file" >&2
				exit 1
			fi
		done
	`, "check", root+b, root+a+"/note.txt", root+a+"/MEMORY.md", root+a+"/sessions/"+migrationFile)
	return ids
}

func (p migrationPod) snapshot(runner, a, b string) string {
	p.t.Helper()
	root := "/home/agent/"
	a, b = root+"bots/"+a, root+"bots/"+b
	if got := p.command("exec", "--user", "1000:1000", runner, "cat", root+".assistants/layout"); got != "2" {
		p.t.Fatalf("expected layout marker 2, got %q", got)
	}
	return p.command("exec", "--user", "1000:1000", runner, "stat", "-c", "%i %u:%g %a %s %y %n",
		root+".assistants/layout", root+".assistants/users.json",
		a, a+"/MEMORY.md", a+"/note.txt", a+"/sessions/"+migrationFile, b, b+"/note.txt")
}

func (p migrationPod) start(oldLayout bool) (*client.Client, string, func()) {
	p.t.Helper()
	args := []string{"run", "-d", "--pull=never", "--network=none", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "-v", p.home + ":/home/agent", "-v", p.cfg + ":/config:ro",
		"-v", p.run + ":/run/assistants"}
	if oldLayout {
		args = append(args, "--user", "1000:1000", "-e", "ASSISTANTS_BOT_USERS=off")
	} else {
		args = append(args, "--user", "0:0", "--cap-add=SETUID", "--cap-add=SETGID")
	}
	runner := p.command(append(args, p.image, "tini", "--", "assistants-runner")...)
	p.t.Cleanup(func() { p.remove(runner) })
	server := p.command("run", "-d", "--pull=never", "--cap-drop=ALL", "--user", "1001:1001", "--group-add=1000",
		"-v", p.home+":/home/agent:ro", "-v", p.cfg+":/config", "-v", p.run+":/run/assistants",
		"-p", "127.0.0.1::8080", "-e", "ASSISTANTS_PASSWORD="+migrationToken, p.image, "assistantsd")
	p.t.Cleanup(func() { p.remove(server) })
	c := client.New("http://"+p.command("port", server, "8080/tcp"), migrationToken)
	p.waitReady(c, runner, server)
	return c, runner, func() { p.remove(server, runner) }
}

func (p migrationPod) waitReady(c *client.Client, runner, server string) {
	p.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if info, err := c.Info(); err == nil && !info.Starting() {
			return
		}
	}
	p.t.Fatalf("migration pod did not become ready\nrunner: %s\nserver: %s",
		p.command("logs", runner), p.command("logs", server))
}

func (p migrationPod) volume() string {
	p.t.Helper()
	name := p.command("volume", "create")
	p.t.Cleanup(func() { p.command("volume", "rm", name) })
	return name
}

func (p migrationPod) remove(ids ...string) {
	p.t.Helper()
	p.command(append([]string{"rm", "-f", "--ignore"}, ids...)...)
}

func (p migrationPod) command(args ...string) string {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "podman", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		p.t.Fatalf("podman %s: %v\n%s", args[0], errors.Join(err, ctx.Err()), stderr.String())
	}
	return strings.TrimSpace(string(out))
}
