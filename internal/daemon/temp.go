package daemon

import (
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/snonux/assistants/internal/api"
	"github.com/snonux/assistants/internal/chats"
	"github.com/snonux/assistants/internal/runner"
	"github.com/snonux/assistants/internal/sessions"
	"github.com/snonux/assistants/internal/uploads"
)

// Temporary chats need a scratch volume that both containers mount and
// that is memory: the runner writes a chat's session file and uploads
// there, the server reads them, and nothing of it is on a disk.

// tempWiped is set once the runner has emptied the scratch for this
// server. Until then no temporary chat is made: what is on the volume
// belongs to a server that ran before, and the wipe would take a new
// chat's files with it.
var tempWiped atomic.Bool

// newTemp opens the scratch and wires temporary chats to it. Without a
// scratch (the pod has no such volume, or it is not memory) the server
// runs without them and says why.
func newTemp(srv *api.Server, manager *chats.Manager, rc *runner.Client) {
	dir := env("ASSISTANTS_TEMP", "/run/assistants-temp")
	root, reason := openScratch(dir)
	if reason != "" {
		log.Printf("assistantsd: no temporary chats: %s", reason)
		return
	}
	// The path the bots see the scratch at; as with the home, the same
	// in both containers unless a local run says otherwise.
	files := uploads.NewScratch(root, func(chatID string) uploads.ScratchHome { return rc.Temp(chatID) },
		env("ASSISTANTS_AGENT_TEMP", dir))
	srv.TempUploads = files
	manager.Temp = &chats.Temp{
		Sessions: sessions.NewScratchStore(root),
		Attach:   func(chatID string) chats.Attach { return files.Attach(chatID) },
		Begin:    files.Begin,
		// The chat's directory, made by the runner as the bot's own. A
		// runner that does not answer makes it with the chat's pi.
		BeginFor: func(botID, chatID string) {
			if err := rc.TempBegin(botID, chatID); err != nil {
				log.Printf("assistantsd: the scratch of a temporary chat: %v", err)
			}
		},
		Remove: func(chatID string) error {
			files.Forget(chatID)
			return rc.Temp(chatID).Remove()
		},
		TTL: time.Duration(envFloat("ASSISTANTS_TEMP_TTL_MINUTES", 60) * float64(time.Minute)),
		Max: int(min(max(envInt("ASSISTANTS_TEMP_MAX_CHATS", 5), 1), 50)),
		Off: tempOff,
	}
	if manager.Temp.TTL < time.Second {
		manager.Temp.TTL = time.Hour // 0 would end a chat before its first message
	}
}

// openScratch opens the scratch volume, or says in a sentence why there
// are no temporary chats.
func openScratch(dir string) (*os.Root, string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "This server has no scratch space for temporary chats."
	}
	if !memoryOnly(dir) {
		// A directory on a disk would work, and would make the promise
		// of the feature a lie: "not saved" must not depend on a delete
		// that happens to succeed.
		root.Close()
		return nil, "This server's scratch space for temporary chats is not memory-only."
	}
	return root, ""
}

// tempOff says why no temporary chat can be made right now, "" when
// one can.
func tempOff() string {
	switch {
	case os.Getenv("ASSISTANTS_DEBUG_REQUESTS") != "":
		// The proxy writes every model request, whole conversations,
		// to a directory while this is set (llmproxy's dump).
		return "Temporary chats are off while the server records model requests for debugging (ASSISTANTS_DEBUG_REQUESTS)."
	case !tempWiped.Load():
		return "The server is still starting. Try again in a moment."
	}
	return ""
}

// wipeTemp has the runner empty the scratch, trying until it answers:
// the agent container may come up after the server. A server that
// starts knows no temporary chat, so whatever is there is left over
// from one that stopped without ending its chats.
func wipeTemp(rc *runner.Client) {
	for i := 0; ; i++ {
		err := rc.WipeTemp()
		if err == nil {
			tempWiped.Store(true)
			return
		}
		if i%10 == 0 {
			log.Printf("assistantsd: emptying the scratch of temporary chats: %v", err)
		}
		time.Sleep(time.Second)
	}
}

// sweepTemp ends the temporary chats whose time is over. More often
// than the minute of the other sweeps: "ends after an hour" should not
// be off by much, and a short TTL (a test's) must still work.
func sweepTemp(m *chats.Manager) {
	for range time.Tick(5 * time.Second) {
		m.SweepTemp()
	}
}
