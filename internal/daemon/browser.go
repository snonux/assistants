package daemon

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"time"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/browse"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/confirmpush"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/uploads"
	"git.buetow.org/assistants/internal/vault"
)

// minBrowserToken is the daemon's own minimum for its token.
const minBrowserToken = 32

// newBrowser wires the vault and, where the server is told of a browser
// daemon, the forwarder to it. The daemon runs in its own pod; the
// server is the only one that knows where and holds its token, and the
// bots reach the browser through the tool routes on the model proxy's
// loopback listener. Without a daemon the server runs without the
// browser and /api/info says why.
func newBrowser(srv *api.Server, manager *chats.Manager, proxy *llmproxy.Proxy, rc *runner.Client, config, home string) error {
	var err error
	if srv.Vault, err = openVault(config); err != nil {
		return err
	}
	base, token, off := browserConfig()
	if off != "" {
		srv.BrowserOff = off
		log.Printf("assistantsd: no browser: %s", off)
		return nil
	}
	svc := &browse.Service{
		Daemon: browse.NewClient(base, token), Confirms: browse.NewConfirms(), Vault: srv.Vault,
		Bot:      srv.Bots.Get,
		HomeRoot: srv.HomeRoot, AgentHome: env("ASSISTANTS_AGENT_HOME", home),
		Lookup: func(ticket string) *browse.Caller {
			c := manager.ByTicket(ticket)
			if c == nil {
				return nil
			}
			return &browse.Caller{BotID: c.BotID, ChatID: c.ID, Temp: c.Temp, Unattended: c.Unattended, RunDone: c.RunDone, Note: c.Note}
		},
	}
	if origin := os.Getenv("ASSISTANTS_CONFIRM_PUSH_ORIGIN"); origin != "" {
		relay, err := confirmpush.Open(origin, filepath.Join(config, "confirm-push"))
		if err != nil {
			return fmt.Errorf("open browser approval push: %w", err)
		}
		srv.ConfirmPush = relay
		svc.Confirms.Notify = relay.Notify
	}
	svc.Place = places(srv.HomeRoot, rc, manager)
	srv.Browser, manager.Browser, manager.OnEnd, proxy.Tools = svc, true, svc.Close, svc.Handler()
	go reportBrowser(svc.Daemon)
	return nil
}

// openVault opens the saved logins on the config volume, in a directory
// only the server's account can enter. The key is ASSISTANTS_VAULT_KEY;
// without it the server makes one and keeps it beside the vault, which
// is said once at every start: such a vault is safe in a backup only if
// the key file is not in the same backup.
func openVault(config string) (*vault.Store, error) {
	key := os.Getenv("ASSISTANTS_VAULT_KEY")
	keyFile := filepath.Join(config, "state", "vault.key")
	if key == "" {
		log.Printf("assistantsd: ASSISTANTS_VAULT_KEY is not set: the vault's key is kept in %s, on the same volume as the vault", keyFile)
	}
	return vault.Open(filepath.Join(config, "vault"), key, keyFile, bots.NewID)
}

// browserConfig reads where the browser daemon is and the token for it,
// or says in a sentence why the server has no browser.
func browserConfig() (base, token, off string) {
	base, token = os.Getenv("ASSISTANTS_BROWSER_URL"), os.Getenv("ASSISTANTS_BROWSER_TOKEN")
	if base == "" {
		return "", "", "This server has no browser: ASSISTANTS_BROWSER_URL is not set."
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", "This server has no browser: ASSISTANTS_BROWSER_URL is not an address like http://assistants-browser:8090."
	}
	if len(token) < minBrowserToken {
		return "", "", "This server has no browser: ASSISTANTS_BROWSER_TOKEN is not set (the browser daemon's token, at least 32 characters)."
	}
	return base, token, ""
}

// reportBrowser says once whether the daemon answers. It may come up
// after the server, so a failure here is a note and nothing more: every
// call finds out for itself.
func reportBrowser(daemon *browse.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := daemon.Healthy(ctx); err != nil {
		log.Printf("assistantsd: the browser daemon does not answer yet (%v)", err)
		return
	}
	log.Print("assistantsd: the browser daemon answers")
}

// The daemon can outlive the server or come up after it. Reconcile
// immediately at startup and on the next tick after a failed close.
func reconcileBrowsers(ctx context.Context, svc *browse.Service, store *bots.Store) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		check, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := svc.ReconcileBots(check, store.ProfileExists)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("assistantsd: reconciling deleted bots' browsers: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// places says where a chat's downloads and screenshots go: into the
// bot's own directory in the home, or, for a temporary chat, into that
// chat's memory-only scratch, bounded like its uploads and gone with
// it. Both are written by the runner and read back through a root.
func places(home *os.Root, rc *runner.Client, manager *chats.Manager) func(*browse.Caller) *browse.Place {
	dir := env("ASSISTANTS_TEMP", "/run/assistants-temp")
	shown := env("ASSISTANTS_AGENT_TEMP", dir)
	var scratch *os.Root
	if manager.Temp != nil {
		scratch, _ = os.OpenRoot(dir)
	}
	return func(c *browse.Caller) *browse.Place {
		if !c.Temp || scratch == nil {
			own := path.Join("bots", c.BotID)
			return &browse.Place{Writer: rc, Root: home, WriteDir: own, ReadDir: own, Listed: true}
		}
		live := func() bool { return manager.TemporaryByID(c.ChatID) != nil }
		return &browse.Place{Writer: tempWriter{rc.Temp(c.ChatID), live}, Root: scratch, ReadDir: c.ChatID,
			ShownDir: path.Join(shown, c.ChatID), MaxTotal: uploads.MaxScratchBytes}
	}
}

// tempWriter writes into the scratch of a temporary chat for as long as
// the chat lives. The runner makes the chat's directory for any write:
// one that arrives after the chat ended would bring the directory back,
// so the directory is removed again when the chat is gone afterwards.
type tempWriter struct {
	home runner.TempHome
	live func() bool
}

func (w tempWriter) guard(op func() error) error {
	if !w.live() {
		return fs.ErrNotExist
	}
	err := op()
	if !w.live() {
		_ = w.home.Remove()
		return fs.ErrNotExist
	}
	return err
}

func (w tempWriter) Write(path string, data []byte) error {
	return w.guard(func() error { return w.home.Write(path, data) })
}

func (w tempWriter) Convert(from, to string) error {
	return w.guard(func() error { return w.home.Convert(from, to) })
}
