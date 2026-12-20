package cli

import (
	"errors"
	"flag"
	"fmt"
	"git.buetow.org/assistants/internal/client"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// askOptions is a parsed `assistants ask` command line.
type askOptions struct {
	direct                 bool
	bot, chat, model, name string
	files                  stringList
	asJSON, asJSONL, quiet bool
	speak                  bool // read the answer aloud when it is complete
	// temp: the question runs in a temporary chat, which is deleted
	// when the command ends, however it ends.
	temp    bool
	timeout time.Duration
	prompt  string
	// stdin is the piped text that goes up as the attachment stdin.txt;
	// it is empty when stdin was the prompt itself or not piped.
	stdin string
}

// isTTY reports whether a writer or reader is a terminal.
func isTTY(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// parseAsk reads the flags, which may come before or after the prompt,
// and settles what stdin means: with no prompt argument it is the
// prompt, with one it is an attachment.
func parseAsk(args []string, stdin io.Reader, stderr io.Writer) (*askOptions, error) {
	var o askOptions
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&o.direct, "direct", false, "send directly to OpenRouter without the Assistants server")
	fs.StringVar(&o.bot, "b", "", "bot name or id")
	fs.StringVar(&o.chat, "c", "", "chat id to continue, or `last`")
	fs.StringVar(&o.chat, "chat", "", "same as -c")
	fs.Var(&o.files, "a", "file to attach (repeatable)")
	fs.StringVar(&o.model, "m", "", "switch the chat to this model (provider/id) first")
	fs.StringVar(&o.name, "name", "", "name the chat")
	fs.BoolVar(&o.asJSON, "json", false, "print one JSON object at the end")
	fs.BoolVar(&o.asJSONL, "jsonl", false, "print the stream's records as JSON lines")
	fs.BoolVar(&o.quiet, "quiet", false, "no progress and no chat id on stderr")
	fs.BoolVar(&o.quiet, "q", false, "same as --quiet")
	fs.BoolVar(&o.speak, "speak", false, "read the answer aloud when it is complete")
	fs.BoolVar(&o.temp, "temp", false, "ask in a temporary chat: not saved on the server, deleted afterwards")
	timeout := fs.String("timeout", "", "stop after this long, e.g. 90s or 5m")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return nil, err
	}
	if o.timeout, err = parseTimeout(*timeout); err != nil {
		return nil, err
	}
	if o.asJSON && o.asJSONL {
		return nil, usagef("--json and --jsonl cannot be combined")
	}
	if o.temp && o.chat != "" {
		// A temporary chat is new and is gone afterwards: there is none
		// to continue, and an ordinary chat cannot become one.
		return nil, usagef("--temp and -c cannot be combined: a temporary chat is made for the one question and deleted afterwards")
	}
	o.prompt = strings.Join(words, " ")
	return &o, readPrompt(&o, stdin)
}

// parseInterleaved parses flags that may follow the prompt
// (`ask "why?" -b Ada`), which the standard flag package does not do on
// its own. Everything after "--" is prompt text.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for i, a := range args {
		if a == "--" {
			words = append(words, args[i+1:]...)
			args = args[:i]
			break
		}
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usagef(err.Error())
		}
		args = fs.Args()
		if len(args) > 0 {
			positional, args = append(positional, args[0]), args[1:]
		}
	}
	return append(positional, words...), nil
}

func parseTimeout(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	if secs, err := strconv.Atoi(s); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, usagef("--timeout: use a duration like 90s or 5m")
	}
	return d, nil
}

// readPrompt decides what stdin is. A terminal is not input. A pipe
// alone is the prompt; next to a prompt argument it is attached as
// stdin.txt, so `git diff | assistants ask "explain"` sends the diff as
// a file and the question as the message.
func readPrompt(o *askOptions, stdin io.Reader) error {
	readStdin := !isTTY(stdin) || o.prompt == "-"
	var piped string
	if readStdin && stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		piped = string(data)
	}
	switch {
	case o.prompt == "-" || o.prompt == "":
		o.prompt = strings.TrimSpace(piped)
	case strings.TrimSpace(piped) != "":
		o.stdin = piped
	}
	if o.prompt == "" {
		return usagef(`no prompt: give one as an argument or pipe it in (assistants ask "question")`)
	}
	return nil
}

// runAsk is the entry point of `assistants ask`: it returns the exit
// code. Only the answer goes to stdout, so the command can sit in a
// pipeline; everything else goes to stderr.
func runAsk(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, err := parseAsk(args, stdin, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK // a question about the command, answered
		}
		fmt.Fprintln(stderr, "assistants:", client.Printable(err.Error()))
		return exitCode(err)
	}
	if o.direct {
		return reportExit(directAsk(o, stdout, stderr), stderr)
	}
	c, err := connect()
	if err != nil {
		fmt.Fprintln(stderr, "assistants:", client.Printable(err.Error()))
		return exitCode(err) // not signed in is 3; a failing password_cmd is 1
	}
	r := newAskRun(o, c, stdout, stderr)
	if isTTY(stdin) && isTTY(stderr) {
		r.confirmIn = stdin // somebody is there to answer the browser's questions
	}
	r.sig = notifyInterrupt()
	defer r.stopSignals()
	err = r.run()
	if err == nil && o.speak {
		err = speakAnswer(r.out.text(), r.sig)
	}
	if err != nil {
		fmt.Fprintln(stderr, "assistants:", client.Printable(err.Error()))
	}
	return exitCode(err)
}
