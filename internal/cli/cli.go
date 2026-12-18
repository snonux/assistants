// Package cli implements the `assistants` command.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"github.com/snonux/assistants/internal/client"
	"io"

	"github.com/snonux/assistants/internal/version"
)

const usage = `assistants: talk to your bots from the terminal

  assistants                         open the chat screen (the last chat)
  assistants chat [-b bot] [-c chat] the same, starting with a bot or chat
  assistants ask [flags] ["prompt"]  ask once, print the answer on stdout
      -b bot        bot name or id (default: the first bot)
      -c chat       continue this chat id, or "last" (this bot's last ask)
      -a file       attach a file (repeatable)
      -m model      switch the chat to provider/id first
      --name text   name the chat
      --json        print one JSON object at the end
      --jsonl       print the stream's records as JSON lines
      --quiet       no progress or chat id on stderr
      --timeout 2m  stop the run after this long
      Piped text alone is the prompt; next to a prompt it is attached as
      stdin.txt:  git diff | assistants ask "explain this"
      Exit codes: 0 ok, 1 failed, 2 usage, 3 auth, 4 server unreachable,
      124 timeout, 130 interrupted.
  assistants login                   set up the server URL and password
  assistants logout                  forget the stored password
  assistants memory <bot> [file] [--edit]
  assistants memory <bot> --new <topic> [--about text]   a topic file and its index line
  assistants memory <bot> --rm <topic>                   delete both
  assistants bots list
  assistants bots memory <bot>
  assistants bots search <bot> <words...>
  assistants bots show <bot> [chat-id]
  assistants bots create <name> | edit <bot> | duplicate <bot> | delete <bot> | avatar <bot> <picture>
      --persona ($EDITOR), --persona-file, --model, --thinking, --web=false,
      --skills a,b, --tools full|noshell|chat, --accent '#rrggbb'; edit also --name
  assistants skills  list | show <name> | edit <name> | rm <name>
  assistants prompts list | show <name> | edit <name> | rm <name>
  assistants files [path] [-o file]  list the agent's home, or download a file
  assistants version

Settings live in ~/.config/assistants/config.toml (url, password, password_cmd,
basic_user, basic_pass, basic_pass_cmd, editor_keys); ASSISTANTS_URL, ASSISTANTS_PASSWORD,
ASSISTANTS_BASIC_USER and ASSISTANTS_BASIC_PASS override them. Inside a
bot's own container, "bots" reads the files directly and needs neither.
`

// Main runs the command and returns its exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := "chat"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "chat":
		err = runChat(args, stderr)
	case "ask":
		return runAsk(args, stdin, stdout, stderr)
	case "login":
		err = runLogin(stdin, stdout)
	case "logout":
		err = runLogout(stdout)
	case "skills", "prompts":
		err = runLibrary(cmd, args, stdout)
	case "files":
		err = runFiles(args, stdout, stderr)
	case "memory":
		err = runMemory(args, stdin, stdout, stderr)
	case "bots":
		err = runBots(args, stdin, stdout, stderr)
	case "config":
		// A password on the command line lands in ps output and shell history.
		err = usagef("`assistants config` is gone: run `assistants login`, which asks for the password without echoing it")
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "assistants", version.Version)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	if errors.Is(err, flag.ErrHelp) {
		return exitUsage
	}
	if err != nil {
		fmt.Fprintln(stderr, "assistants:", client.Printable(err.Error()))
	}
	return exitCode(err)
}
