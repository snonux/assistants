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

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/safefile"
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
	// ticketUser is the manager's word on a ticket; a field so the
	// caller check can be tested without a live chat.
	ticketUser func(ticket string) (uid int, known, uidKnown bool)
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
	proxy.Tools = &tools{manager: manager, srv: srv, next: proxy.Tools, listen: listen, ticketUser: manager.TicketUser}
}

const ticketHeader = "X-Assistants-Ticket"

func (t *tools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ticket := r.Header.Get(ticketHeader)
	// A ticket in another user's hands. Each bot runs as a Linux user
	// of its own and cannot read another's ticket; should one get hold
	// of one all the same (a bot that prints its own into a file it
	// shares), the kernel's word on who holds the connection settles it.
	// Every route below needs a ticket, so an unknown one stops here.
	want, known, uidKnown := 0, false, false
	if t.ticketUser != nil {
		want, known, uidKnown = t.ticketUser(ticket)
	}
	if !known {
		toolError(w, http.StatusUnauthorized, "unknown ticket")
		return
	}
	on, botUsersKnown := t.botUsers()
	switch {
	case botUsersKnown && !on:
		// One Linux user for every bot: there is no user to compare.
		// The ticket is all that names the chat, as before.
	case !botUsersKnown:
		// The runner has not said whether bots have users of their own.
		// Do not guess: refuse until it has.
		t.warn.Do(func() {
			log.Printf("assistantsd: the runner has not said whether the bots have users of their own: tool calls are refused")
		})
		toolError(w, http.StatusUnauthorized, "cannot verify this ticket's user")
		return
	case !uidKnown || want == 0:
		// The pi is starting and the runner has not named its user yet.
		t.warn.Do(func() {
			log.Printf("assistantsd: a tool call arrived before the runner named its bot's user: refused")
		})
		toolError(w, http.StatusUnauthorized, "cannot verify this ticket's user")
		return
	default:
		got, err := callerUID(r.RemoteAddr, t.listen)
		if err != nil {
			// Not known is not allowed: this check is the second lock,
			// and it only works where the kernel can name the caller.
			t.warn.Do(func() {
				log.Printf("assistantsd: who calls the tool routes cannot be told (%v): a tool call was refused", err)
			})
			toolError(w, http.StatusUnauthorized, "cannot verify this ticket's user")
			return
		}
		if got != want {
			log.Printf("assistantsd: a tool call with the ticket of uid %d came from uid %d and was refused", want, got)
			toolError(w, http.StatusUnauthorized, "this ticket is another chat's")
			return
		}
	}
	switch {
	case r.URL.Path == "/tools/laptop":
		t.laptop(w, r, ticket)
	case r.URL.Path == "/tools/mail_send":
		t.sendMail(w, r, ticket)
	case r.URL.Path == "/tools/mail":
		t.mail(w, r, ticket)
	case r.URL.Path == "/tools/oura":
		t.oura(w, r, ticket)
	case r.URL.Path == "/tools/bots":
		t.bots(w, r, ticket)
	case t.next != nil:
		t.next.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// botUsers is the runner's word on whether every bot has a Linux user
// of its own. Unknown counts as neither: the caller check refuses then.
func (t *tools) botUsers() (on, known bool) {
	if t.srv == nil || t.srv.BotUsers == nil {
		return false, false
	}
	return t.srv.BotUsers()
}

// callerUID finds the user that holds the other end of a loopback
// connection: the kernel lists every TCP socket of the network
// namespace with its owner, and the two containers of the pod share
// that namespace. remote is the caller's address, local the listener's.
// Both the IPv4 and the IPv6 table are read: a listener may be either.
func callerUID(remote, local string) (int, error) {
	candidates, localPort, err := procCandidates(remote, local)
	if err != nil {
		return 0, err
	}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(table)
		if err != nil {
			continue
		}
		uid, ok := scanProcNet(f, candidates, localPort)
		_ = f.Close()
		if ok {
			return uid, nil
		}
	}
	return 0, fmt.Errorf("no socket %s in /proc/net/tcp or tcp6", remote)
}

// scanProcNet looks for the caller's socket in one of the kernel's
// tables. The caller made that socket itself, so its local address
// (fields[1]) is the remote address we see, its remote address
// (fields[2]) is the listener's port, and fields[7] is the caller's
// uid. The accepted socket on the server side is the other row.
func scanProcNet(r io.Reader, candidates map[string]bool, localPort string) (int, bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 8 || !candidates[fields[1]] {
			continue
		}
		var port int
		if _, err := fmt.Sscanf(fields[2][strings.LastIndex(fields[2], ":")+1:], "%X", &port); err != nil || fmt.Sprint(port) != localPort {
			continue
		}
		var uid int
		if _, err := fmt.Sscanf(fields[7], "%d", &uid); err != nil {
			return 0, false
		}
		return uid, true
	}
	return 0, false
}

// procCandidates writes the remote address the way either kernel table
// does, and the local port. An IPv4 address has one form in tcp; a
// mapped one can also appear in tcp6.
func procCandidates(remote, local string) (map[string]bool, string, error) {
	host, port, err := net.SplitHostPort(remote)
	if err != nil {
		return nil, "", err
	}
	_, localPort, err := net.SplitHostPort(local)
	if err != nil {
		return nil, "", err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, "", fmt.Errorf("not an IP address: %s", host)
	}
	var p int
	if _, err := fmt.Sscanf(port, "%d", &p); err != nil || p < 1 || p > 65535 {
		return nil, "", fmt.Errorf("bad port in %s", remote)
	}
	portHex := fmt.Sprintf("%04X", p)
	out := map[string]bool{}
	if ip4 := ip.To4(); ip4 != nil {
		out[fmt.Sprintf("%02X%02X%02X%02X:%s", ip4[3], ip4[2], ip4[1], ip4[0], portHex)] = true
		out[ipv6ProcHex(ip.To16())+":"+portHex] = true // a mapped socket in tcp6
		return out, localPort, nil
	}
	ip16 := ip.To16()
	if ip16 == nil {
		return nil, "", fmt.Errorf("not an IP address: %s", host)
	}
	out[ipv6ProcHex(ip16)+":"+portHex] = true
	return out, localPort, nil
}

// ipv6ProcHex is an address as /proc/net/tcp6 writes it: four bytes at
// a time, each 32-bit word in the host's little-endian order.
func ipv6ProcHex(ip []byte) string {
	var b strings.Builder
	for i := 0; i < 16; i += 4 {
		fmt.Fprintf(&b, "%02X%02X%02X%02X", ip[i+3], ip[i+2], ip[i+1], ip[i])
	}
	return b.String()
}

// procAddr is the one address a test expects for a remote: the IPv4
// form where there is one, the IPv6 form otherwise.
func procAddr(addr string) (string, error) {
	candidates, _, err := procCandidates(addr, "127.0.0.1:1")
	if err != nil {
		return "", err
	}
	// The map has the IPv4 form first for an IPv4 address; take the
	// shortest, which is the v4 one.
	best := ""
	for c := range candidates {
		if best == "" || len(c) < len(best) {
			best = c
		}
	}
	return best, nil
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

func (t *tools) laptop(w http.ResponseWriter, r *http.Request, ticket string) {
	c := t.manager.ByTicket(ticket)
	var call struct {
		Run, Name string
		Args      json.RawMessage
	}
	if c == nil || r.Method != "POST" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&call) != nil {
		toolError(w, 400, "invalid laptop request")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if call.Name == "status" {
		json.NewEncoder(w).Encode(map[string]string{"text": c.LaptopID()})
		return
	}
	reply, err := c.LaptopCall(r.Context(), call.Run, call.Name, call.Args)
	if err != nil {
		toolError(w, 403, "laptop unavailable")
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"text": reply})
}
