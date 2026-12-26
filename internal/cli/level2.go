package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/speech"
)

// The commands of API level 2: chats with unread marks, unread, fork,
// export, share. Each asks the server first what it can do: an older
// one would answer these routes with a bare 404.

// runLevel2 connects, checks the level and runs the command.
func runLevel2(cmd string, args []string, stdout, stderr io.Writer) error {
	c, err := connect()
	if err != nil {
		return err
	}
	info, err := c.Info()
	if err != nil {
		return err
	}
	if !info.Supports(2) {
		return client.ErrTooOld
	}
	switch cmd {
	case "chats":
		return runChats(c, args, stdout)
	case "unread":
		return runUnread(c, args, stdout, stderr)
	case "delete-message":
		const usage = "usage: assistants delete-message <bot> <chat> <entry-id> --yes"
		if len(args) != 4 || args[3] != "--yes" || args[1] == "last" || args[2] == "" {
			return usagef(usage)
		}
		bot, chat, err := botAndChat(c, args[:2], usage)
		if err != nil {
			return err
		}
		return c.DeleteMessages(bot, chat, []string{args[2]})
	case "fork":
		return runFork(c, args, stdout, stderr)
	case "export":
		return runExport(c, args, stdout, stderr)
	}
	if !info.Shares {
		return client.ErrSharesOff
	}
	if cmd == "share" {
		return runShare(c, args, stdout, stderr)
	}
	return runShares(c, args, stdout)
}

// botAndChat resolves the two words every chat command starts with.
// "last" is the chat the bot would continue (the one last active),
// else its newest.
func botAndChat(c *client.Client, words []string, usage string) (botID, chatID string, err error) {
	if len(words) != 2 {
		return "", "", usagef(usage)
	}
	list, err := c.BotList()
	if err != nil {
		return "", "", err
	}
	for _, b := range list {
		if b.ID != words[0] && !strings.EqualFold(b.Name, words[0]) {
			continue
		}
		if words[1] != "last" {
			return b.ID, words[1], nil
		}
		if b.LastChat != "" {
			return b.ID, b.LastChat, nil
		}
		chats, err := c.ChatList(b.ID)
		if err != nil || len(chats) == 0 {
			return "", "", errors.Join(err, fmt.Errorf("%s has no chats", b.Name))
		}
		return b.ID, chats[0].ID, nil
	}
	return "", "", fmt.Errorf("no bot named %q", words[0])
}

// runChats is `assistants chats [bot]`: the chats of one bot or of
// all, newest first, with a dot on those with an answer not seen yet.
func runChats(c *client.Client, args []string, stdout io.Writer) error {
	if len(args) > 1 {
		return usagef("usage: assistants chats [bot]")
	}
	list, err := c.BotList()
	if err != nil {
		return err
	}
	found := false
	for _, b := range list {
		if len(args) == 1 && b.ID != args[0] && !strings.EqualFold(b.Name, args[0]) {
			continue
		}
		found = true
		chats, err := c.ChatList(b.ID)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			fmt.Fprintf(stdout, "%s (%s)\n", client.Printable(b.Name), b.ID)
		}
		for _, ch := range chats {
			mark := " "
			if ch.Unread {
				mark = "•"
			}
			fmt.Fprintf(stdout, "%s %s  %s  %3d messages  %s\n", mark, ch.ID, ch.Modified.Local().Format("2006-01-02 15:04"),
				ch.Messages, oneLine(first(ch.Name, ch.Preview)))
		}
	}
	if !found {
		return fmt.Errorf("no bot named %q", args[0])
	}
	return nil
}

// oneLine makes server text fit one row of a listing.
func oneLine(s string) string { return strings.Join(strings.Fields(client.Printable(s)), " ") }

// runUnread is `assistants unread`: one line per unread chat, bot,
// chat and where to find it, tab-separated; nothing at all when
// everything is read, so a status bar can show the output as it is.
func runUnread(c *client.Client, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("unread", flag.ContinueOnError)
	fs.SetOutput(stderr)
	count := fs.Bool("count", false, "print only how many there are (nothing for none)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("usage: assistants unread [--count]")
	}
	chats, err := c.Unread()
	if err != nil {
		return err
	}
	if *count {
		if len(chats) > 0 {
			fmt.Fprintln(stdout, len(chats))
		}
		return nil
	}
	for _, ch := range chats {
		fmt.Fprintf(stdout, "%s\t%s\t%s/%s\n", oneLine(bots.Label(ch.BotName, ch.BotRole)), oneLine(first(ch.Name, ch.LastPreview)), oneLine(ch.Bot), oneLine(ch.Chat))
	}
	return nil
}

// runFork is `assistants fork <bot> <chat> [--entry ID | --last]`.
func runFork(c *client.Client, args []string, stdout, stderr io.Writer) error {
	const usage = "usage: assistants fork <bot> <chat|last> [--entry ID | --last]"
	fs := flag.NewFlagSet("fork", flag.ContinueOnError)
	fs.SetOutput(stderr)
	entry := fs.String("entry", "", "the id of the user message to branch at")
	last := fs.Bool("last", false, "branch at the last user message (the default)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if *entry != "" && *last {
		return usagef("--entry and --last cannot be combined")
	}
	bot, chat, err := botAndChat(c, words, usage)
	if err != nil {
		return err
	}
	if *entry == "" {
		sess, err := c.Messages(bot, chat)
		if err != nil {
			return err
		}
		users := client.UserEntries(sess.Entries)
		if len(users) == 0 {
			return errors.New("the chat has no message of yours to branch at")
		}
		*entry = users[len(users)-1]
	}
	fork, err := c.Fork(bot, chat, *entry)
	if err != nil {
		return busyError(err)
	}
	fmt.Fprintln(stdout, oneLine(fork.Chat.ID))
	for _, a := range fork.Attachments {
		fmt.Fprintf(stderr, "attachment %s (%s): send it with the upload id as before\n", oneLine(a.Name), oneLine(a.ID))
	}
	return writeDownload([]byte(strings.TrimRight(fork.Text, "\n")+"\n"), "", stdout)
}

// busyError says the server's 409 the way the other clients do.
func busyError(err error) error {
	if client.IsBusy(err) {
		return errors.New("the chat is answering: wait until the answer is finished")
	}
	return err
}

// runExport is `assistants export <bot> <chat|last> [--format md|html] [--tools] [-o file]`.
func runExport(c *client.Client, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tools := fs.Bool("tools", false, "add what the tools did")
	format := fs.String("format", "md", "export format: md or html")
	out := fs.String("o", "", "write the export here (default: stdout)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if *format != "md" && *format != "html" {
		return usagef("export format must be md or html")
	}
	bot, chat, err := botAndChat(c, words, "usage: assistants export <bot> <chat|last> [--format md|html] [--tools] [-o file]")
	if err != nil {
		return err
	}
	_, data, err := c.ExportFormat(bot, chat, *format, *tools)
	if err != nil {
		return err
	}
	return writeDownload(data, *out, stdout)
}

// shareFlags is the parsed command line of `assistants share`.
type shareFlags struct {
	entry, title    string
	lastAnswer, all bool
	days            int
	photos          bool
	words           []string
}

func parseShareFlags(args []string, stderr io.Writer) (*shareFlags, error) {
	var f shareFlags
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.entry, "entry", "", "share the answer this entry belongs to, with its question")
	fs.BoolVar(&f.lastAnswer, "last-answer", false, "share the last answer with its question (the default)")
	fs.BoolVar(&f.all, "all", false, "share the whole chat")
	fs.IntVar(&f.days, "days", 0, "the link ends after this many days (0: it stays until revoked)")
	fs.BoolVar(&f.photos, "photos", false, "copy the pictures of the shared messages into the share")
	fs.StringVar(&f.title, "title", "", "the share's title (default: the chat's name)")
	var err error
	if f.words, err = parseInterleaved(fs, args); err != nil {
		return nil, err
	}
	chosen := 0
	for _, on := range []bool{f.entry != "", f.lastAnswer, f.all} {
		if on {
			chosen++
		}
	}
	if chosen > 1 || f.days < 0 {
		return nil, usagef("use one of --entry ID, --last-answer and --all; --days is 0 or more")
	}
	return &f, nil
}

// runShare makes a public link and prints it, alone, on stdout: the
// warning that anyone can read it goes to stderr.
func runShare(c *client.Client, args []string, stdout, stderr io.Writer) error {
	f, err := parseShareFlags(args, stderr)
	if err != nil {
		return err
	}
	bot, chat, err := botAndChat(c, f.words, "usage: assistants share <bot> <chat|last> [--entry ID | --last-answer | --all] [--days N] [--photos] [--title T]")
	if err != nil {
		return err
	}
	req := client.ShareRequest{Bot: bot, Chat: chat, Title: f.title, ExpiresDays: f.days, Photos: f.photos}
	if !f.all {
		sess, err := c.Messages(bot, chat)
		if err != nil {
			return err
		}
		question := "" // the last one
		if f.entry != "" {
			if question = client.QuestionOf(sess.Entries, f.entry); question == "" {
				return fmt.Errorf("the chat has no entry %q with a question before it", f.entry)
			}
		}
		if req.Entries = client.AnswerEntries(sess.Entries, question); len(req.Entries) == 0 {
			return errors.New("the chat has nothing to share yet")
		}
	}
	sh, err := c.CreateShare(req)
	if err != nil {
		return busyError(err)
	}
	link := sh.Link(c.URL)
	if link == "" {
		return errors.New("the share was made, but the server gave no usable address for it (see `assistants shares`)")
	}
	fmt.Fprintln(stdout, link)
	fmt.Fprintln(stderr, "Anyone with this link can read it.")
	return nil
}

// runShares is `assistants shares` (list) and `assistants shares rm <id>`.
func runShares(c *client.Client, args []string, stdout io.Writer) error {
	switch {
	case len(args) == 2 && (args[0] == "rm" || args[0] == "revoke"):
		if err := c.RevokeShare(args[1]); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "revoked", oneLine(args[1]))
		return nil
	case len(args) != 0:
		return usagef("usage: assistants shares | assistants shares rm <id>")
	}
	list, err := c.Shares()
	if err != nil {
		return err
	}
	for _, sh := range list {
		until := "stays"
		if sh.Expires != nil {
			until = "until " + sh.Expires.Local().Format("2006-01-02")
		}
		// The bot's name ends the row (a server before 0.4.1 names
		// none): the columns scripts read stay where they were.
		title := oneLine(sh.Title)
		if sh.BotName != "" {
			title += "  (" + oneLine(bots.Label(sh.BotName, sh.BotRole)) + ")"
		}
		fmt.Fprintf(stdout, "%s  %s  %-16s  %3d messages  %s  %s\n", oneLine(sh.ID), sh.Created.Local().Format("2006-01-02"),
			until, sh.Messages, sh.Link(c.URL), title)
	}
	return nil
}

// speakAnswer is `ask --speak`: read the finished answer through the
// configured (or first installed) speech command and wait for it;
// Ctrl-C stops the reading.
func speakAnswer(markdown string, interrupt <-chan os.Signal) error {
	cfg, err := readConfigFile() // the file alone: no password command needs to run for this
	if err != nil {
		return err
	}
	sp := &speech.Speaker{Argv: cfg.SpeakCommand}
	if err := sp.Say(speech.Text(markdown)); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { sp.Wait(); close(done) }()
	select {
	case <-done:
	case <-interrupt:
		sp.Stop()
	}
	return nil
}
