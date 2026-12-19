package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/snonux/assistants/internal/api"
	"github.com/snonux/assistants/internal/chats"
	"github.com/snonux/assistants/internal/llmproxy"
	"github.com/snonux/assistants/internal/safefile"
)

// The tool routes on the model proxy's loopback listener, /tools/...:
// what a bot's tools ask of the server. Every bot in the pod can reach
// the listener, so a call says which chat it is from with that chat's
// ticket, and two things are checked here for all of them before the
// route's own handler sees the call.

// tools is the front of the tool routes.
type tools struct {
	manager *chats.Manager
	srv     *api.Server
	// next serves the routes that are not this file's (the browser and
	// the vault); nil without them.
	next http.Handler
	// listen is the listener's own address, to find a caller's socket.
	listen string
	warn   sync.Once
}

// newTools puts the checks and the bots route in front of whatever
// serves the tool routes so far.
func newTools(srv *api.Server, manager *chats.Manager, proxy *llmproxy.Proxy, listen string) {
	proxy.Tools = &tools{manager: manager, srv: srv, next: proxy.Tools, listen: listen}
}

const ticketHeader = "X-Assistants-Ticket"

func (t *tools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ticket := r.Header.Get(ticketHeader)
	// A ticket in another user's hands. Each bot runs as a Linux user
	// of its own and cannot read another's ticket; should one get hold
	// of one all the same (a bot that prints its own into a file it
	// shares), the kernel's word on who holds the connection settles it.
	if want := t.manager.TicketUID(ticket); want != 0 {
		got, err := callerUID(r.RemoteAddr, t.listen)
		switch {
		case err != nil:
			// Not known is not refused: this check is the second lock.
			t.warn.Do(func() {
				log.Printf("assistantsd: who calls the tool routes cannot be told (%v): tickets are not bound to their bot's user", err)
			})
		case got != want:
			log.Printf("assistantsd: a tool call with the ticket of uid %d came from uid %d and was refused", want, got)
			http.Error(w, `{"error":"this ticket is another chat's"}`, http.StatusUnauthorized)
			return
		}
	}
	switch {
	case r.URL.Path == "/tools/bots":
		t.bots(w, r, ticket)
	case t.next != nil:
		t.next.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// callerUID finds the user that holds the other end of a loopback
// connection: the kernel lists every TCP socket of the network
// namespace with its owner, and the two containers of the pod share
// that namespace. remote is the caller's address, local the listener's.
func callerUID(remote, local string) (int, error) {
	want, err := procAddr(remote)
	if err != nil {
		return 0, err
	}
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	_, localPort, _ := net.SplitHostPort(local)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid ...
		fields := strings.Fields(sc.Text())
		if len(fields) < 8 || fields[1] != want {
			continue
		}
		var port, uid int
		if _, err := fmt.Sscanf(fields[2][strings.LastIndex(fields[2], ":")+1:], "%X", &port); err != nil || fmt.Sprint(port) != localPort {
			continue
		}
		if _, err := fmt.Sscanf(fields[7], "%d", &uid); err != nil {
			return 0, err
		}
		return uid, nil
	}
	return 0, fmt.Errorf("no socket %s in /proc/net/tcp", remote)
}

// procAddr writes an IPv4 address and port the way /proc/net/tcp does:
// the address as the kernel holds it in memory, in hex, and the port.
func procAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	ip := net.ParseIP(host).To4()
	var p int
	if _, err := fmt.Sscanf(port, "%d", &p); err != nil || ip == nil {
		return "", fmt.Errorf("not an IPv4 address: %s", addr)
	}
	return fmt.Sprintf("%02X%02X%02X%02X:%04X", ip[3], ip[2], ip[1], ip[0], p), nil
}

// botsSkill is the skill that offers a bot the other bots' notes. The
// owner switches it per bot; without it the route refuses.
const botsSkill = "bots"

var botIDRE = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// bots answers the `assistants bots` command of a bot's shell: another
// bot's memory, its chats, one chat, a search in its chats. The bots
// cannot open each other's files; a bot whose profile has the bots
// skill may read them through here, where the server reads them, and
// only read. What comes back is that other bot's text: the command
// wraps it as untrusted before the model sees it.
func (t *tools) bots(w http.ResponseWriter, r *http.Request, ticket string) {
	var req struct{ Action, Bot, Chat, Query string }
	c := t.manager.ByTicket(ticket)
	switch {
	case c == nil:
		toolError(w, http.StatusUnauthorized, "unknown ticket")
		return
	case r.Method != http.MethodPost || json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req) != nil || !botIDRE.MatchString(req.Bot):
		toolError(w, http.StatusBadRequest, "bad request")
		return
	}
	if me, err := t.srv.Bots.Get(c.BotID); err != nil || !slices.Contains(me.Skills, botsSkill) {
		toolError(w, http.StatusForbidden, "this bot does not have the bots skill")
		return
	}
	if _, err := t.srv.Bots.Get(req.Bot); err != nil {
		toolError(w, http.StatusNotFound, "no such bot")
		return
	}
	answer, err := t.readBot(req.Action, req.Bot, req.Chat, req.Query)
	if err != nil {
		toolError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func toolError(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": text})
}

// readBot reads one thing of a bot for another bot.
func (t *tools) readBot(action, bot, chat, query string) (any, error) {
	switch action {
	case "memory":
		return map[string]any{"files": t.memory(bot)}, nil
	case "chats":
		list, err := t.srv.Sessions.List(bot)
		return map[string]any{"chats": list}, err
	case "search":
		hits, err := t.srv.Sessions.Search(bot, query, 50)
		return map[string]any{"hits": hits}, err
	case "messages":
		if !botIDRE.MatchString(chat) {
			return nil, fmt.Errorf("bad chat id")
		}
		sess, err := t.srv.Sessions.Read(bot, chat)
		return map[string]any{"session": sess}, err
	}
	return nil, fmt.Errorf("unknown action %q", action)
}

type memoryFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// memory reads a bot's MEMORY.md and memory/*.md through the home's
// root, like every server read of the home.
func (t *tools) memory(bot string) []memoryFile {
	base := path.Join("bots", bot)
	names := []string{"MEMORY.md"}
	entries, _ := fs.ReadDir(t.srv.HomeRoot.FS(), path.Join(base, "memory"))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, "memory/"+e.Name())
		}
	}
	files := []memoryFile{}
	for _, name := range names {
		f, _, err := safefile.Open(t.srv.HomeRoot, path.Join(base, name))
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(f, 256<<10))
		f.Close()
		files = append(files, memoryFile{Name: name, Content: string(data)})
	}
	return files
}
