// Package cli implements the `assistants` command.
package cli

import (
	"fmt"
	"io"

	"git.buetow.org/assistants/internal/version"
)

const usage = `assistants: talk to your bots from the terminal

  assistants                         open the chat screen (the last chat)
  assistants chat [-b bot] [-c chat] the same, starting with a bot or chat
  assistants direct [-b bot] [-m provider/model]  a chat of its own through OpenRouter
      --workspace dir   offer one project folder in interactive chat or direct
      !command runs in the server chat, !!command on your laptop
  assistants direct refresh | bots   cache bot profiles from the server or list the cache
  assistants ask [flags] ["prompt"]  ask once, print the answer on stdout
      --direct      use OpenRouter without the server (also: chat --direct)
      -b bot        bot name or id (default: the first bot)
      -c chat       continue this chat id, or "last" (this bot's last ask)
      -a file       attach a file (repeatable)
      -m model      switch the chat to provider/id first
      --name text   name the chat
      --json        print one JSON object at the end
      --jsonl       print the stream's records as JSON lines
      --quiet       no progress or chat id on stderr
      --timeout 2m  stop the run after this long
      --speak       read the answer aloud when it is complete (speak_command)
      When the bot's browser wants to send something, ask shows the question
      and takes y or n on a terminal (Enter alone is no answer); in a script
      it prints how to answer (assistants confirm) and goes on waiting.
      --temp        ask in a temporary chat: not saved on the server (still
                    sent to the model provider) and deleted afterwards,
                    also on an error or Ctrl-C; not together with -c
      Piped text alone is the prompt; next to a prompt it is attached as
      stdin.txt:  git diff | assistants ask "explain this"
      Exit codes: 0 ok, 1 failed, 2 usage, 3 auth, 4 server unreachable, 5 a confirmation nobody answered,
      124 timeout, 130 interrupted.
  assistants login [--secondary-url URL]  set up the server addresses and password
  assistants backend [primary|secondary]  show or select the server (F7 in chat)
  assistants sync [status|now|review ID|resolve ID local|remote|edit]
  assistants timeline [chat-id]           recent events (F8 in chat)
  assistants logout                  forget the stored password
  assistants oura status | connect | enable <bot> | disable <bot>
  assistants memory <bot> [file] [--edit]
  assistants memory <bot> --new <topic> [--about text]   a topic file and its index line
  assistants memory <bot> --rm <topic>                   delete both
  assistants bots list
  assistants bots memory <bot>
  assistants bots search <bot> <words...>
  assistants bots show <bot> [chat-id]
  assistants bots create <name> | edit <bot> | duplicate <bot> | delete <bot> | avatar <bot> <picture>
      --persona ($EDITOR), --persona-file, --model, --thinking, --web=false,
      --images | --no-images (the bot may make pictures),
      --skills a,b, --tools full|noshell|chat, --accent '#rrggbb'; edit also --name
      --browser on|off (a headless browser), --browser-submit ask|allow-domains|allow-all,
      --browser-domains a.org,b.org, --vault-entries Label,… (the saved logins it may use)
  assistants bots avatar <bot> --generate ["prompt"] [--yes]
                                     a profile picture from a prompt: shows a preview and asks
  assistants schedules [bot] [--json]   the scheduled tasks (all bots without a name)
  assistants schedules add <bot> --rule "daily 07:30" [--title T] [--keep N] [--thinking L] [--deepresearch] [--disabled] <prompt…>
  assistants schedules edit <bot> <id> [--deepresearch=true|false] [--thinking L] [--prompt P]
      rules: "daily 07:30", "weekdays mon,wed 07:30", "every 6 hours",
      "once 2026-12-24 18:00"; clock times are in the server's time zone
  assistants schedules run|on|off|rm <bot> <id>   run it now (and wait), switch it, delete it
  assistants vault [list] | add <label> --site URL [--user U] | edit <label> … | rm <label>
                                     the saved logins; a password is asked for, never an argument
  assistants confirm <bot> <chat|last> [yes|no] [--id ID] (ID required for email approval)
                                     what the bot's browser asks before it sends something, and the answer
  assistants skills  list | show <name> | edit <name> | rm <name>
  assistants prompts list | show <name> | edit <name> | rm <name>
  assistants files [path] [-o file]  list the agent's home, or download a file
  assistants chats [bot]             list the chats; • marks an answer not seen yet
  assistants group [message…]        read the group chat, or send and wait for replies
                                     (in the chat screen: /group, with its settings)
  assistants unread [--count]        the unread chats of all bots (nothing when none)
  assistants fork <bot> <chat|last> [--entry ID | --last]
  assistants delete-message <bot> <chat> <entry-id> --yes
                                     branch before one of your messages (default: the last);
                                     prints the new chat's id, then the message's text
  assistants export <bot> <chat|last> [--format md|html] [--tools] [-o file]
  assistants share <bot> <chat|last> [--entry ID | --last-answer | --all]
                                     [--days N] [--photos] [--title T]
                                     make a public link and print it (default: the last answer)
  assistants shares                  list the links; shares rm <id> revokes one
  assistants models                  the models, with where each is hosted (the ids --model takes)
  assistants version

Settings live in ~/.config/assistants/config.toml (url, secondary_url, backend, password, password_cmd,
basic_user, basic_pass, basic_pass_cmd, editor_keys, speak_command, theme, theme_light,
theme_dark, direct_model, direct_key_cmd: with one of these two an open chat goes on
through OpenRouter while the server is away, F6 switches by hand); ASSISTANTS_URL, ASSISTANTS_PASSWORD,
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
	case "direct":
		err = runDirect(args, stdout, stderr)
	case "chat":
		err = runChat(args, stderr)
	case "ask":
		return runAsk(args, stdin, stdout, stderr)
	case "group":
		err = runGroup(args, stdout, stderr)
	case "login":
		err = loginWithOptions(args, stdin, stdout)
	case "sync", "timeline":
		err = syncCommand(cmd, args, stdin, stdout)
	case "backend":
		err = runBackend(args, stdout)
	case "oura":
		err = runOura(args, stdin, stdout)
	case "logout":
		err = runLogout(stdout)
	case "skills", "prompts":
		err = runLibrary(cmd, args, stdout)
	case "files":
		err = runFiles(args, stdout, stderr)
	case "chats", "unread", "fork", "delete-message", "export", "share", "shares":
		err = runLevel2(cmd, args, stdout, stderr)
	case "schedules":
		err = runSchedules(args, stdout, stderr)
	case "vault":
		err = runVault(args, stdin, stdout, stderr)
	case "confirm":
		err = runConfirm(args, stdout, stderr)
	case "models":
		err = runModels(args, stdout)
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
	return reportExit(err, stderr)
}
