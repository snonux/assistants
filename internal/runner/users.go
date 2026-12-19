package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sync"
)

// One Linux user per bot.
//
// A bot's pi, and every shell it starts, runs under a uid of its own;
// the bot's directories belong to that uid. So the kernel keeps the
// bots apart the way it keeps the two containers apart: a bot cannot
// open another bot's files, read its environment (where the chat's
// tool ticket is), signal it or trace it.
//
// Who is who:
//
//	runner  uid 1000, gid 1000   this program; owns the top of the home
//	server  uid 1001             reads the home as a member of gid 1000
//	bot n   uid and gid 20000+n  n is the bot's number in the registry
//	convert uid and gid 19999    the document parsers, one at a time
//
// A bot's directory is uid:1000 with mode 0750: the bot through the
// owner bits, the server (and nobody else) through the group, other
// bots not at all. A bot is not a member of gid 1000.

const (
	// RunnerUID and ReaderGID are the image's "agent" account. The
	// server container holds the gid as a supplementary group.
	RunnerUID = 1000
	ReaderGID = 1000
	// ServerUID is the only uid the runner's socket answers.
	ServerUID = 1001
	// ConvertUID runs pdftotext and pandoc: no bot's, not the runner's.
	ConvertUID = 19999
	// BotUIDBase is the first bot's uid. MaxBots numbers are handed
	// out in the life of a home and none twice: a deleted bot's files
	// lie in the trash under its uid. The range ends below 65534
	// (nobody) and inside the 65536 ids a rootless container has.
	BotUIDBase = 20000
	MaxBots    = 40000
)

// cred is who a thread acts as on the filesystem.
type cred struct {
	uid, gid int
	groups   []int
}

// switcher changes the identity of threads. Off (ASSISTANTS_BOT_USERS=off,
// and in unit tests) it changes nothing: every bot is the runner.
type switcher struct {
	on   bool
	self cred
}

// stateDir is the runner's own corner of the home: closed to the bots
// and to the server.
const stateDir = ".assistants"

// registry is the list of bots and their numbers, kept in the home:
// the numbers must live and die with the files they own.
type registry struct {
	mu   sync.Mutex
	root *os.Root // the home
	// Next is the number the next new bot gets; Bots maps a bot's id to
	// its number, for ever.
	data struct {
		Next int            `json:"next"`
		Bots map[string]int `json:"bots"`
	}
}

const registryFile = stateDir + "/users.json"

// ErrBotsFull is returned when every number was handed out.
var ErrBotsFull = fmt.Errorf("this server has made %d bots since its home was created, which is every bot user there is: "+
	"no new bot can be made on this home", MaxBots)

// openRegistry reads the registry, or starts an empty one.
func openRegistry(root *os.Root) (*registry, error) {
	r := &registry{root: root}
	r.data.Bots = map[string]int{}
	data, err := root.ReadFile(registryFile)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &r.data); err != nil {
		// Guessing would hand a bot's files to another bot.
		return nil, fmt.Errorf("%s is damaged (%v): repair or restore it; the bots' files are owned by the uids it lists", registryFile, err)
	}
	if r.data.Bots == nil {
		r.data.Bots = map[string]int{}
	}
	for id, n := range r.data.Bots {
		if n < 0 || n >= MaxBots || n >= r.data.Next {
			return nil, fmt.Errorf("%s: bot %s has the impossible number %d", registryFile, id, n)
		}
	}
	return r, nil
}

// lookup returns a bot's uid, if it has one.
func (r *registry) lookup(bot string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, ok := r.data.Bots[bot]
	return BotUIDBase + n, ok
}

// assign returns a bot's uid, giving it the next number if it has
// none. The number is on the disk before it is used.
func (r *registry) assign(bot string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n, ok := r.data.Bots[bot]; ok {
		return BotUIDBase + n, nil
	}
	if r.data.Next >= MaxBots {
		return 0, ErrBotsFull
	}
	n := r.data.Next
	r.data.Bots[bot], r.data.Next = n, n+1
	if err := r.save(); err != nil {
		delete(r.data.Bots, bot)
		r.data.Next = n
		return 0, err
	}
	return BotUIDBase + n, nil
}

// known reports whether uid is a number the registry handed out.
func (r *registry) known(uid int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return uid >= BotUIDBase && uid < BotUIDBase+r.data.Next
}

// save writes the registry through a temporary file and waits for the
// disk: a number that is forgotten would be given out twice.
func (r *registry) save() error {
	data, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		return err
	}
	if err := r.root.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp := registryFile + ".tmp"
	f, err := r.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = r.root.Remove(tmp)
		return err
	}
	return r.root.Rename(tmp, path.Clean(registryFile))
}
