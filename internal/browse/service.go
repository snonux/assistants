package browse

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/secrettext"
	"git.buetow.org/assistants/internal/vault"
)

// Caller is the chat a tool call is for, as the ticket named it.
type Caller struct {
	BotID, ChatID string
	// Temp: a temporary chat; its files go to its scratch, not the home.
	Temp bool
	// Unattended reports whether the run in flight has nobody watching
	// (a scheduled task).
	Unattended func() bool
	// RunDone identifies the active owner or scheduled run.
	RunDone func() <-chan struct{}
	// Note puts an event on the chat's stream.
	Note func(typ string, fields map[string]any)
}

// Reply is what the tool gets back: the result's text as the model is
// to read it, and the files to name in the result's details, where the
// clients find them (images are shown, files are offered to open).
type Reply struct {
	Text   string    `json:"text"`
	Images []FileRef `json:"images,omitempty"`
	Files  []FileRef `json:"files,omitempty"`
}

// FileRef names a file in the agent's home, relative to it.
type FileRef struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Service is the forwarder. The fields are set once, before Handler.
type Service struct {
	Daemon   *Client
	Confirms *Confirms
	// Lookup resolves a ticket to its chat; nil for an unknown one.
	Lookup func(ticket string) *Caller
	// Bot reads a bot's profile as it is now: a switch that was turned
	// off stops the next call, not the next chat.
	Bot func(id string) (*bots.Bot, error)
	// Vault holds the saved logins; nil when the server has none.
	Vault *vault.Store
	// Place says where a chat's browser files are kept.
	Place func(c *Caller) *Place
	// HomeRoot is the agent's home, read-only, and AgentHome its path
	// as the bots see it: for the files a bot wants a page to get.
	HomeRoot  *os.Root
	AgentHome string
	// LoginWait is how long a login confirmation waits; 0: two minutes.
	LoginWait time.Duration
	// minWait is the shortest a submit confirmation waits, whatever the
	// daemon says is left; 0: five seconds. Shorter in tests.
	minWait time.Duration

	mu    sync.Mutex
	chats map[string]*session
}

// session is what the server remembers of one chat's browser. It ends
// with the chat (Close).
type session struct {
	botID string
	// run serialises the chat's calls: a login is several steps on the
	// page, and nothing else may act on it in between.
	run chan struct{}

	mu sync.Mutex
	// Browser calls wait for run, but only a few can wait at once.
	budgetRun <-chan struct{}
	calls     int
	pending   int
	// allowed are the vault entries the user agreed to in this chat.
	allowed map[string]bool
	// grants counts, per origin, the sign-in requests that need no
	// second question: the user has just allowed that login.
	grants map[string]int
	// secrets are the passwords of the logins the bot may use (see
	// learnSecrets). The daemon scrubs what it typed from its results;
	// this is the second pass, over everything that leaves this package.
	secrets []string
	// signedIn: a saved login was used. From then on every request the
	// browser holds is asked about, whatever the bot's policy.
	signedIn bool
	// shared maps a file of the home (path, size, time) to its name in
	// the browser, so it is copied once.
	shared map[string]string
	// written counts the bytes kept for the chat, against Place.MaxTotal.
	written int64
}

func (s *Service) session(botID, chatID string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats == nil {
		s.chats = map[string]*session{}
	}
	sess := s.chats[chatID]
	if sess == nil {
		sess = &session{botID: botID, run: make(chan struct{}, 1),
			allowed: map[string]bool{}, grants: map[string]int{}, shared: map[string]string{}}
		s.chats[chatID] = sess
	}
	return sess
}

// Close ends a chat's browser: the daemon's context with its cookies
// and files, what waits for an answer, and what is remembered here.
// Called for every chat that ends, whether it ever used the browser or
// not, so it must be cheap for the ones that did not.
func (s *Service) Close(chatID string) {
	s.Confirms.Cancel(chatID)
	s.mu.Lock()
	sess := s.chats[chatID]
	delete(s.chats, chatID)
	s.mu.Unlock()
	if sess == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := s.Daemon.Close(ctx, sess.botID, chatID); err != nil {
			log.Printf("assistantsd: closing browser context for chat %q: %v", chatID, err)
		}
	}()
}

// CloseBot ends the browser of a bot that is deleted: what is
// remembered here of its chats, and the bot's Chromium in the daemon
// with every context in it. The daemon is told even when no chat of
// the bot is known here (a server that restarted has forgotten them;
// the daemon has not).
func (s *Service) CloseBot(botID string) {
	s.forgetBot(botID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := s.Daemon.CloseBot(ctx, botID); err != nil {
			log.Printf("assistantsd: closing browser for bot %q: %v", botID, err)
		}
	}()
}

func (s *Service) forgetBot(botID string) {
	s.mu.Lock()
	var ids []string
	for id, sess := range s.chats {
		if sess.botID == botID {
			delete(s.chats, id)
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.Confirms.Cancel(id)
	}
}

// The refusals a model can do something about are results, not HTTP
// errors: their text reaches the model as it stands.
const (
	offText     = "Error: the browser is switched off for this bot. Tell the user; they can switch it on in the bot's settings."
	downText    = "Error: the browser is not available right now. Tell the user; do not try again in this answer."
	badArgsText = `Error: the arguments were not valid JSON. Example: {"action":"open","url":"https://example.org"}`
)

// policy is what the daemon is told for this call: the bot's submit
// policy, or "ask" once a saved login was used in the chat.
func policy(bot *bots.Bot, sess *session) Policy {
	sess.mu.Lock()
	signedIn := sess.signedIn
	sess.mu.Unlock()
	switch {
	case signedIn:
		return Policy{Mode: "ask"}
	case bot.BrowserSubmit == bots.SubmitAllowAll:
		return Policy{Mode: "never"} // the daemon's word for "never ask"
	case bot.BrowserSubmit == bots.SubmitAllowDomains:
		return Policy{Mode: "allow-domains", Domains: bot.BrowserDomains}
	}
	return Policy{Mode: "ask"}
}

// call is one tool call on its way through: who asked, with which
// profile, and what is gathered for the answer.
type call struct {
	ctx    context.Context
	caller *Caller
	bot    *bots.Bot
	sess   *session
	place  *Place
	reply  Reply
}

// Act runs one call of the `browser` tool. args is the model's argument
// object; it is forwarded as it is, except for what is the server's to
// say (the policy) and what no model may say (a secret and its origin).
func (s *Service) Act(ctx context.Context, caller *Caller, args map[string]any) Reply {
	bot, err := s.Bot(caller.BotID)
	if err != nil || !bot.Browser {
		return Reply{Text: offText}
	}
	sess := s.session(caller.BotID, caller.ChatID)
	done, why := sess.admit(caller)
	if why != "" {
		return Reply{Text: why}
	}
	defer sess.release()
	if !sess.acquire(ctx, done) {
		return Reply{Text: browserRunEnded}
	}
	defer func() { <-sess.run }()
	c := &call{ctx: ctx, caller: caller, bot: bot, sess: sess, place: s.Place(caller)}
	s.learnSecrets(bot, sess)
	for _, key := range []string{"policy", "value", "origin"} {
		delete(args, key)
	}
	action, _ := args["action"].(string)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "fill_secret":
		// The daemon's verb for this package alone. To the model it does
		// not exist, in the words the daemon has for any unknown verb.
		c.reply.Text = `Error: unknown action "fill_secret". The actions are: open, read, outline, find, click, fill, back, screenshot.`
	case "login":
		c.reply.Text = s.login(c, args)
	case "fill":
		s.shareFiles(c, args)
		fallthrough
	default:
		c.reply.Text = s.forward(c, args)
	}
	c.reply.Text = sess.scrub(c.reply.Text)
	return c.reply
}

// forward sends a verb to the daemon and follows it to its end: the
// confirmations it needs, the files it produced.
func (s *Service) forward(c *call, args map[string]any) string {
	res, err := s.act(c, args)
	if err != nil {
		return downText
	}
	return s.finish(c, res)
}

// act is one request to the daemon, with the policy of this moment.
func (s *Service) act(c *call, args map[string]any) (*Result, error) {
	args["policy"] = policy(c.bot, c.sess)
	return s.Daemon.Act(c.ctx, c.caller.BotID, c.caller.ChatID, args)
}

// learnSecrets tells the chat's scrubber the passwords of every login
// the bot may use, before anything is forwarded: a page that prints a
// password (its own account page, or one written to) shows dots to the
// model whether or not the login was used in this chat.
func (s *Service) learnSecrets(bot *bots.Bot, sess *session) {
	if s.Vault == nil {
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	for _, id := range bot.Vault {
		if secret, err := s.Vault.Secret(id); err == nil && !contains(sess.secrets, secret) {
			sess.secrets = append(sess.secrets, secret)
		}
	}
}

func (sess *session) redactor() secrettext.Redactor {
	sess.mu.Lock()
	secrets := append([]string(nil), sess.secrets...)
	sess.mu.Unlock()
	return secrettext.New(secrets)
}

var untrustedTag = regexp.MustCompile(`(?m)^<untrusted-content source="(?:web page|downloaded file)">$|^</untrusted-content>$`)

// scrub masks recognized copies of a password while retaining the
// delimiters already added by the browser or download text reader.
func (sess *session) scrub(text string) string {
	redactor := sess.redactor()
	var out strings.Builder
	start := 0
	for _, span := range untrustedTag.FindAllStringIndex(text, -1) {
		out.WriteString(redactor.Text(text[start:span[0]]))
		out.WriteString(text[span[0]:span[1]])
		start = span[1]
	}
	out.WriteString(redactor.Text(text[start:]))
	return out.String()
}

func (sess *session) scrubRequests(raw json.RawMessage) json.RawMessage {
	var requests []heldRequest
	if json.Unmarshal(raw, &requests) != nil || requests == nil {
		return nil
	}
	redactor := sess.redactor()
	for i := range requests {
		r := &requests[i]
		r.Origin = redactor.Text(r.Origin)
		r.Path = redactor.Text(r.Path)
		for j := range r.Fields {
			r.Fields[j].Label = redactor.Text(r.Fields[j].Label)
			r.Fields[j].Value = redactor.Text(r.Fields[j].Value)
		}
		for j := range r.Files {
			r.Files[j] = redactor.Text(r.Files[j])
		}
		for j := range r.OtherFields {
			r.OtherFields[j] = redactor.Text(r.OtherFields[j])
		}
	}
	encoded, _ := json.Marshal(requests)
	return encoded
}

// ticketHeader carries the ticket of the calling chat's pi.
const ticketHeader = "X-Assistants-Ticket"

// Handler serves the tool routes for the agent container, on the
// server's loopback port beside the model proxy:
//
//	POST /tools/browser  one call of the browser tool
//	POST /tools/vault    one call of the vault tool
//
// The caller is known by its ticket and by nothing it says about
// itself. Without a known ticket there is no answer but 401.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tools/browser", s.tool(s.Act))
	mux.HandleFunc("POST /tools/vault", s.tool(s.VaultTool))
	return mux
}

func (s *Service) tool(run func(context.Context, *Caller, map[string]any) Reply) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		caller := s.Lookup(r.Header.Get(ticketHeader))
		if caller == nil {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unknown ticket"})
			return
		}
		var args map[string]any
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&args); err != nil || args == nil {
			_ = json.NewEncoder(w).Encode(Reply{Text: badArgsText})
			return
		}
		_ = json.NewEncoder(w).Encode(run(r.Context(), caller, args))
	}
}

// VaultTool is the `vault` tool: it lists the saved logins the bot may
// use, by label and site. That is all a model ever learns of them.
func (s *Service) VaultTool(_ context.Context, caller *Caller, _ map[string]any) Reply {
	bot, err := s.Bot(caller.BotID)
	if err != nil || !bot.Browser {
		return Reply{Text: offText}
	}
	var mine []vault.Info
	if s.Vault != nil {
		for _, in := range s.Vault.List() {
			if contains(bot.Vault, in.ID) {
				mine = append(mine, in)
			}
		}
	}
	if len(mine) == 0 {
		return Reply{Text: "This bot has no saved logins. Tell the user: they can add one in the vault and allow it for this bot. Never ask for a password in the chat."}
	}
	var b strings.Builder
	b.WriteString("Saved logins you may use:\n")
	for _, in := range mine {
		fmt.Fprintf(&b, "- %q for %s\n", in.Label, strings.Join(in.Origins, ", "))
	}
	b.WriteString("\nTo sign in: open the site's sign-in page with the browser tool, then call the browser tool with action \"login\" and the login's label. " +
		"The password is typed for you; you never see it. Never ask the user for a password in the chat.")
	return Reply{Text: b.String()}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
