package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"
)

// Server is the runner side: it serves requests from assistantsd.
type Server struct {
	Home    string // the agent's home, read-write here
	Config  string // the config volume, read-only here
	Scratch string // where pi's agent directories and the bots' TMPDIR are made
	// Temp is the scratch of the temporary chats: one directory per
	// chat, with its session file and its uploads. It is meant to be a
	// memory-only volume, so that nothing of such a chat outlives the
	// pod. Empty: this runner starts no temporary chats.
	Temp  string
	PiBin string // "pi"
	Proxy string // URL of the LLM proxy, passed to the extension
	// Grace is how long pi gets to exit after its stdin closed.
	Grace time.Duration
	// BotUsers: every bot runs under a uid of its own (see users.go).
	// Without it all bots are the runner's uid and can read each
	// other's files, environment and tickets.
	BotUsers bool
	// PeerUID is the one uid whose connections are answered, the
	// server's. 0: anybody who can reach the socket (tests, and a pod
	// without bot users, where the socket offers a bot nothing new).
	PeerUID int

	sw          switcher
	reg         *registry // nil without BotUsers
	root        *os.Root
	tempRoot    *os.Root // nil without Temp
	scratchRoot *os.Root

	mu   sync.Mutex
	bots map[string]*botState
	// convertMu: one document parser at a time, see convert.
	convertMu sync.Mutex
}

// botState is what the runner knows of a bot while it runs: how many
// of its pi processes live. Its lock is held while one starts and
// while the bot's processes are cleared away, so that the clearing
// never meets a pi that has just started.
type botState struct {
	mu   sync.Mutex
	live int
}

func (s *Server) state(bot string) *botState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bots == nil {
		s.bots = map[string]*botState{}
	}
	if s.bots[bot] == nil {
		s.bots[bot] = &botState{}
	}
	return s.bots[bot]
}

// Serve accepts connections until the listener closes.
func (s *Server) Serve(l net.Listener) error {
	if err := s.open(); err != nil {
		return err
	}
	defer s.close()
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go s.handle(conn.(*net.UnixConn))
	}
}

// open brings the home, the scratch and the temporary chats' scratch
// into the state the requests rely on.
func (s *Server) open() error {
	if !s.sw.on {
		s.sw.self = cred{uid: os.Getuid(), gid: os.Getgid(), groups: []int{os.Getgid()}}
	}
	if err := os.MkdirAll(s.Home, modeHome); err != nil {
		return err
	}
	var err error
	if s.root, err = os.OpenRoot(s.Home); err != nil {
		return err
	}
	if err := s.prepare(); err != nil {
		return err
	}
	if s.sw.on {
		if s.reg, err = openRegistry(s.root); err != nil {
			return err
		}
	}
	s.migrate()
	if err := s.openScratch(); err != nil {
		return err
	}
	if s.Temp != "" {
		// What is left of the chats of a runner that ran before this one
		// belongs to nobody: their processes are gone.
		if err := s.WipeTemp(); err != nil {
			return err
		}
		if s.tempRoot, err = os.OpenRoot(s.Temp); err != nil {
			return err
		}
	}
	return nil
}

// openScratch empties the scratch of what the processes of the last
// runner left, and opens it.
func (s *Server) openScratch() error {
	if err := os.MkdirAll(s.Scratch, modeParent); err != nil {
		return err
	}
	if fi, err := os.Lstat(s.Scratch); err != nil || !fi.IsDir() {
		return fmt.Errorf("the scratch %s is not a directory", s.Scratch)
	} else if uid, _ := owner(fi); uid != s.sw.self.uid {
		// A pre-existing path must belong to the runner before it is emptied.
		return fmt.Errorf("the scratch %s belongs to uid %d", s.Scratch, uid)
	}
	if err := os.Chmod(s.Scratch, modeParent); err != nil {
		return err
	}
	if err := s.empty(s.Scratch); err != nil {
		log.Printf("runner: emptying the scratch: %v", err)
	}
	var err error
	s.scratchRoot, err = os.OpenRoot(s.Scratch)
	return err
}

func (s *Server) close() {
	for _, r := range []*os.Root{s.root, s.tempRoot, s.scratchRoot} {
		if r != nil {
			r.Close()
		}
	}
}

func (s *Server) handle(conn *net.UnixConn) {
	defer conn.Close()
	if err := s.allowed(conn); err != nil {
		// Said to nobody: who is not the server learns nothing here.
		log.Printf("runner: %v", err)
		return
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		reply(conn, err)
		return
	}
	switch req.Op {
	case "spawn":
		s.spawn(conn, br, req.Spawn)
	case "spawn_group":
		if req.Spawn != nil {
			req.Spawn.Group = true
		}
		s.spawn(conn, br, req.Spawn)
	case "info":
		send(conn, Reply{OK: true, BotUsers: s.sw.on})
	default:
		reply(conn, s.fileOp(&req, br))
	}
}

// allowed checks who is calling. The socket's directory is closed to
// the bots already (0750, the runner's group); the kernel's word on
// the peer is the second lock on the one door through which a bot
// could ask to be started as another bot.
func (s *Server) allowed(conn *net.UnixConn) error {
	if s.PeerUID == 0 {
		return nil
	}
	uid, err := peerUID(conn)
	if err != nil {
		return fmt.Errorf("a connection whose peer cannot be told: %w", err)
	}
	if uid != s.PeerUID {
		return fmt.Errorf("a connection from uid %d was refused: only the server (uid %d) is answered", uid, s.PeerUID)
	}
	return nil
}

func reply(w io.Writer, err error) {
	r := Reply{OK: err == nil}
	if err != nil {
		r.Error = err.Error()
	}
	send(w, r)
}

func send(w io.Writer, r Reply) {
	line, _ := json.Marshal(r)
	_, _ = w.Write(append(line, '\n'))
}

// WipeTemp empties the scratch of the temporary chats: at the runner's
// start, and when a server that starts asks for it. A chat that is
// temporary must not be found again by whoever comes next.
func (s *Server) WipeTemp() error {
	if s.Temp == "" {
		return nil
	}
	// The directory itself stays: it is a mount point.
	if err := os.MkdirAll(s.Temp, modeParent); err != nil {
		return err
	}
	// Where it is the runner's own (a mount point that came as root's
	// was seen to by claim, and this changes nothing there).
	_ = os.Chmod(s.Temp, modeParent)
	return s.empty(s.Temp)
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

var errNoTemp = errors.New("this runner has no scratch for temporary chats")
