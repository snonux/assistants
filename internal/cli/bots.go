package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// source is where `assistants bots` gets its data: the API, or the
// files when it runs inside the agent container.
type source interface {
	Bots() ([]bots.Bot, error)
	Memory(botID string) ([]client.MemoryFile, error)
	Search(botID, query string) ([]sessions.Hit, error)
	Chats(botID string) ([]sessions.Info, error)
	Messages(botID, chatID string) (*sessions.Session, error)
}

// local reads the files directly. A bot calls `assistants bots` from
// its bash tool, where there is no token (the agent container holds no
// secret) but all bots' files are on disk: the home is the agent's own,
// and the profiles are on the read-only config mount.
type local struct {
	config string
	root   *os.Root
	store  *sessions.Store
}

func newSource() (source, bool, error) {
	home, config := os.Getenv("ASSISTANTS_HOME"), os.Getenv("ASSISTANTS_CONFIG")
	if os.Getenv("ASSISTANTS_URL") == "" && home != "" && config != "" {
		// A bot's shell on a server with one Linux user per bot: the
		// other bots' files are not this bot's to open (botsvia.go).
		if v := viaServer(config); v != nil {
			return v, true, nil
		}
		root, err := os.OpenRoot(home)
		if err != nil {
			return nil, false, err
		}
		return &local{config: config, root: root, store: sessions.NewStore(root)}, true, nil
	}
	c, err := connect()
	return c, false, err
}

func (l *local) Bots() ([]bots.Bot, error) {
	store, err := bots.NewStore(l.config, nil)
	if err != nil {
		// The config mount is read-only; the store only wants to
		// create a directory that is already there.
		return nil, err
	}
	return store.List()
}

func (l *local) Memory(botID string) ([]client.MemoryFile, error) {
	base := path.Join("bots", botID)
	names := []string{"MEMORY.md"}
	entries, _ := fs.ReadDir(l.root.FS(), path.Join(base, "memory"))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, "memory/"+e.Name())
		}
	}
	var files []client.MemoryFile
	for _, name := range names {
		data, err := fs.ReadFile(l.root.FS(), path.Join(base, name))
		if err == nil {
			files = append(files, client.MemoryFile{Name: name, Content: string(data)})
		}
	}
	return files, nil
}

func (l *local) Search(botID, query string) ([]sessions.Hit, error) {
	return l.store.Search(botID, query, 50)
}
func (l *local) Chats(botID string) ([]sessions.Info, error) { return l.store.List(botID) }
func (l *local) Messages(botID, chatID string) (*sessions.Session, error) {
	return l.store.Read(botID, chatID)
}

const botsUsage = "usage: assistants bots list | memory <bot> | search <bot> <words> | show <bot> [chat-id] | create | edit | duplicate | delete | avatar"

func runBots(args []string, stdin io.Reader, out, stderr io.Writer) error {
	switch {
	case len(args) == 0:
		return usagef(botsUsage)
	case args[0] == "--help" || args[0] == "-h":
		// A question about the command is answered, not refused as a wrong line.
		fmt.Fprintln(out, botsUsage)
		return nil
	}
	if isBotAdmin(args[0]) {
		return runBotAdmin(args, stdin, out, stderr)
	}
	if !slices.Contains([]string{"list", "memory", "search", "show"}, args[0]) {
		// Before anything is asked of the server, and with the list of
		// what exists rather than "bots bogus <bot>".
		return usagef("unknown command: bots " + args[0] + "\n" + botsUsage)
	}
	src, isLocal, err := newSource()
	if err != nil {
		return err
	}
	list, err := src.Bots()
	if err != nil {
		return err
	}
	var body strings.Builder
	if err := botsCommand(src, list, args, &body); err != nil {
		return err
	}
	// Read by a bot (local mode) or captured by a pipe, the output is
	// another bot's notes and chats: a way to carry instructions from one
	// bot's memory into another. It is wrapped so a reading model treats
	// it as quoted data. A human at a terminal gets the plain text.
	// Either way, escape sequences in bot-written text are dropped: a
	// terminal would obey them.
	printable := client.Printable(body.String())
	if isLocal || !isTTY(out) {
		text := strings.ReplaceAll(printable, "</untrusted-content", "<\\/untrusted-content")
		fmt.Fprintf(out, "<untrusted-content source=%q>\n%s</untrusted-content>\n", "assistants bots "+args[0], text)
		return nil
	}
	_, err = io.WriteString(out, printable)
	return err
}

func botsCommand(src source, list []bots.Bot, args []string, out io.Writer) error {
	if args[0] == "list" {
		unread := unreadBots(src)
		for _, b := range list {
			mark := ""
			if n := unread[b.ID]; n > 0 {
				mark = fmt.Sprintf("  • %d unread", n)
			}
			// The role has a column of its own, "-" for a bot without one,
			// so that the model stays the fourth field for a script.
			// The switches that change what a bot may do, at the end of the
			// line (what a script reads stays where it was): they can be set
			// from here (`bots edit --browser …`) and so are shown here too.
			switches := ""
			if b.Browser {
				switches += "  browser"
			}
			if len(b.Vault) > 0 {
				switches += fmt.Sprintf("  vault:%d", len(b.Vault))
			}
			fmt.Fprintf(out, "%s  %-20s %-16s %s%s%s\n", b.ID, b.Name, first(b.Role, "-"), b.Model, switches, mark)
		}
		return nil
	}
	if len(args) < 2 {
		return usagef(fmt.Sprintf("usage: assistants bots %s <bot> [arguments]", args[0]))
	}
	bot, err := client.PickBot(list, args[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "memory":
		return printMemory(src, bot, out)
	case "search":
		return printSearch(src, bot, strings.Join(args[2:], " "), out)
	case "show":
		if len(args) > 2 {
			return printChat(src, bot, args[2], out)
		}
		return printChats(src, bot, out)
	}
	return fmt.Errorf("unknown command: bots %s", args[0])
}

// unreadSource is a source that knows what has not been read: the
// API. The files a bot reads directly carry no read marks.
type unreadSource interface {
	BotList() ([]client.BotSummary, error)
	ChatList(botID string) ([]client.ChatInfo, error)
}

// unreadBots is the number of unread chats per bot id; empty when the
// source cannot say (or an older server does not).
func unreadBots(src source) map[string]int {
	counts := map[string]int{}
	if us, ok := src.(unreadSource); ok {
		list, _ := us.BotList()
		for _, b := range list {
			counts[b.ID] = b.Unread
		}
	}
	return counts
}

// unreadChats is the set of a bot's unread chat ids.
func unreadChats(src source, botID string) map[string]bool {
	unread := map[string]bool{}
	if us, ok := src.(unreadSource); ok {
		list, _ := us.ChatList(botID)
		for _, c := range list {
			unread[c.ID] = c.Unread
		}
	}
	return unread
}

func printMemory(src source, bot *bots.Bot, out io.Writer) error {
	files, err := src.Memory(bot.ID)
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Fprintf(out, "=== %s: %s ===\n%s\n\n", bot.Name, f.Name, strings.TrimSpace(f.Content))
	}
	return nil
}

func printSearch(src source, bot *bots.Bot, query string, out io.Writer) error {
	if strings.TrimSpace(query) == "" {
		return usagef("usage: assistants bots search <bot> <words...>")
	}
	hits, err := src.Search(bot.ID, query)
	if err != nil {
		return err
	}
	if len(hits) == 0 {
		fmt.Fprintf(out, "nothing found in %s's chats for %q\n", bot.Name, query)
	}
	for _, h := range hits {
		fmt.Fprintf(out, "chat %s (%s) %s %s:\n  %s\n\n", h.ChatID, h.ChatName, h.When, h.Role, strings.ReplaceAll(h.Snippet, "\n", "\n  "))
	}
	return nil
}

func printChats(src source, bot *bots.Bot, out io.Writer) error {
	chats, err := src.Chats(bot.ID)
	if err != nil {
		return err
	}
	unread := unreadChats(src, bot.ID)
	for _, c := range chats {
		name := c.Name
		if name == "" {
			name = c.Preview
		}
		if unread[c.ID] {
			name += "  • unread" // at the end: the columns scripts read stay where they were
		}
		fmt.Fprintf(out, "%s  %s  %3d messages  %s\n", c.ID, c.Modified.Format("2006-01-02 15:04"), c.Messages, name)
	}
	return nil
}

func printChat(src source, bot *bots.Bot, chatID string, out io.Writer) error {
	sess, err := src.Messages(bot.ID, chatID)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "# %s: %s\n\n", bot.Name, sess.Name)
	for _, e := range sess.Entries {
		if text := entryText(e); text != "" {
			fmt.Fprintf(out, "%s\n\n", text)
		}
	}
	return nil
}

// entryText renders one history entry as "role: text" for plain output.
func entryText(e sessions.Entry) string {
	if e.Type == "compaction" {
		return "[earlier messages were summarised]"
	}
	text := sessions.Text(e.Message)
	if text == "" {
		return ""
	}
	return sessions.Role(e.Message) + ": " + text
}
