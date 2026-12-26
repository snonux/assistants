# The terminal client

```sh
go install git.buetow.org/assistants/cmd/assistants@latest
```

```sh
assistants login                      # asks for URL and password, checks both
assistants                            # the chat (TUI); ? lists the keys
assistants ask "why is the sky blue"
git diff | assistants ask "explain this change"
assistants ask -b Chef -a dinner.jpg "/nutrition"
assistants ask -c last "and in fahrenheit?"
assistants memory Ada                 # --edit opens $EDITOR
assistants memory Ada --new family --about "who is who"   # file + index line; --rm removes both
assistants bots list
assistants bots create Editor --browser off  # new bots can browse by default and ask before submitting forms
assistants bots create Chef --model provider/id --thinking low --tools noshell
assistants bots create "Dr. Lagos" --role Nutritionist   # the role is shown beside the name; bots edit … --role "" clears it
assistants models                     # the models, with where each is hosted
assistants bots create Chef --avatar chef.png      # or --avatar-prompt "a friendly cook" (--yes: without asking)
assistants bots edit Chef --persona   # in $EDITOR; also duplicate, delete, avatar
assistants bots edit Chef --images    # the bot may make pictures (--no-images: not)
assistants bots avatar Chef --generate "a friendly cook, flat colours"   # preview, then "Use this picture?"; --yes
assistants schedules                  # the scheduled tasks of all bots (schedules Ada: one bot's; --json)
assistants schedules add Ada --title "Morning news" --rule "daily 07:30" What happened overnight?
assistants schedules add Ada --rule "every 6 hours" --model ollama-cloud/kimi-k3:cloud Check the feeds   # its own model
assistants schedules add Ada --rule "daily 07:30" --thinking off Morning news   # off is a level, not the bot's
assistants schedules edit Ada "Morning news" --deepresearch --thinking high
assistants schedules edit Ada "Morning news" --deepresearch=false   # keep the question and thinking level
assistants schedules edit Ada "Morning news" --model ""   # back to the bot's model; also --title, --rule, --keep, --prompt, --thinking
assistants schedules runs Ada "Morning news"   # its past runs: when, result, model, duration, chat (--json)
assistants schedules run Ada "Morning news"   # run it now and wait; also on, off, rm (by id or title)
assistants oura connect               # one-time browser consent
assistants oura status                # check stored authorization
assistants oura enable Ada            # disable Ada to remove access
assistants skills list                # and prompts: list, show, edit, rm
assistants files bots                 # what the bots wrote; -o saves a file
assistants chats Ada                  # • marks a chat with an answer you have not seen
assistants unread                     # the unread chats of all bots; prints nothing when none (status bars)
assistants fork Ada last              # branch before your last message: prints the new chat and the text
assistants export Ada last -o chat.md
assistants export Ada last --format html --tools -o chat.html
assistants share Ada last             # a public link to the last answer (--all, --entry ID, --days 7, --photos)
assistants shares                     # list the links; shares rm <id> revokes one
assistants ask --speak "the weather?" # read the answer aloud when it is complete
assistants ask --temp "a question that should leave nothing behind"   # a temporary chat, deleted afterwards
assistants logout                     # forget the stored password
```

To configure the terminal client directly, add these settings to
`~/.config/assistants/config.toml` (or
`$XDG_CONFIG_HOME/assistants/config.toml`).

```toml
url = "https://assistants.example.org"
password = "your-server-password"
```

Keep the file readable only by your user (`chmod 600`). Running
`assistants login` writes the same settings with that permission.
For a password-manager lookup, use `password_cmd`. The client runs it
only when neither the environment nor the `password` field supplies a
password.

### Switching servers

With one server, keep using `assistants login`. To add a second, run
`assistants login --secondary-url https://backup.example.org` while the
primary is selected. Enter the primary address and shared password as
usual. Login checks the selected server only, so the secondary can be off.
You can also add these lines to the same config file, keeping `url` as
the primary address.

```toml
secondary_url = "https://backup.example.org"
backend = "primary"
```

Files that still say `fallback_url` and `backend = "fallback"`, the names
used before, keep working. The next `assistants login` or `assistants
backend` rewrites them.

Run `assistants backend` to see the saved selection. Use
`assistants backend secondary` or `assistants backend primary` to change it
for subsequent commands, even when the current server is down. Unset
`ASSISTANTS_URL` first if it overrides the saved address. The primary
proxy login stays on the primary. Both addresses use the same password
or password command. With the secondary selected, `assistants login` checks
and edits that address and the shared password.

In chat press **F7**, check the destination and press **y** to reopen
on the other server. End temporary chats first. Each server has its own
last chat, drafts and Direct mode history. Offer a laptop workspace again
if you need one. An unreachable server can prompt you to switch at startup.
Only you choose when to switch. F6 still controls Direct mode.

Changing clients does not start, stop or sync servers. Confirm the
[secondary is ready](quadlet.md) and there is only one writer before switching.

### Direct mode

When the server cannot be reached, the open chat goes on with OpenRouter.
It is the same chat on the same screen: a line across the transcript shows
where the server was left, and `Direct mode` stands in the status line for
as long as it lasts. When the server is back, what was said is added to
the chat there and the line goes away.

It needs your own OpenRouter key and an entry in your local `config.toml`:

```toml
direct_key_cmd = "pass show openrouter/api-key"  # or set OPENROUTER_API_KEY, which wins
direct_model = "google/gemma-4-31b-it"           # the default
```

With either line a chat goes over by itself, after about three seconds
without the server, and the client can also start without it: it opens the
last chat with what this machine remembers of it. With only the key in the
environment nothing happens by itself. F6 switches Direct mode on and off
by hand; switched on that way it stays until you press F6 again. During an
answer, F6 goes back when the answer is finished.

- **What leaves for OpenRouter:** the bot's persona, your message and up to
  40 earlier turns of the chat. It bills you directly; the server's limits
  do not apply.
- **The web works.** A bot with web access can search, open pages and
  follow links. OpenRouter runs both, so a page cannot reach into your own
  network. A search costs about a cent, reading a page only the tokens.
  There is no browser: no scripts, forms or sign-ins. A model without tool
  support answers without the web, and is told to say so and not to make
  up what is on a page.
- **What does not work:** the bot's files, memory, skills, mail, schedules
  and commands, attachments, and temporary chats. Sharing, and editing a
  sent message, wait until you are back on the server, which does not have
  these turns yet. A [laptop workspace](#laptop-files) does work: approve it
  again when asked.
- **A message that was already sent** when the connection broke waits for
  the server, because it may have arrived. One typed later is answered.
- **If the chat went on elsewhere meanwhile,** your turns are added at its
  end, below a line that says so. If it was deleted, they become a new
  chat.

Turns that the server does not have yet, the end of the last chat and the
bots' names, roles and personas are kept in private files under
`$XDG_STATE_HOME/assistants` (default `~/.local/state/assistants`), so
nothing is lost when you quit. The next start with the server brings the
turns over. Logging out deletes these files, of the primary and the
secondary server.

`assistants direct` is Direct mode without the chat screen, also without a
server, a login or a bot. Scripts ask for it with `--direct`.

```sh
assistants direct refresh                   # remember the bots now
assistants direct bots                      # list the remembered names
assistants direct -b Ada                    # a session of its own as Ada
assistants chat --direct -m provider/model  # with another model
assistants ask --direct "Explain tides"     # one answer, also accepts piped text
```

Such a session stays in memory. `/sync` saves its turns to a new server
chat, and again later to the same one (without `-b`, name the bot once:
`/sync Ada`). `/new` starts over and discards unsynced turns. If the chat
was continued on the server in the meantime, `/sync` shows both
continuations; `/sync merge` then adds your turns at its end and
`/sync branch` saves them as a separate chat. If it was deleted,
`/sync new` saves the whole conversation to a new one.

Ctrl-C clears the line. On an empty line it leaves, like Ctrl-D and
`/quit`. With unsynced turns the first request only warns, and repeating
it discards them. A paste of several lines shows `↵` for each line break
and is sent as one message when you press Enter.

### Laptop files

In interactive chat, use `/workspace ~/project` or start with
`assistants chat --workspace .` or `assistants direct --workspace .`.
The terminal shows the directory and asks for approval once. Any bot
in this chat can then list, search, read, create and edit text files there
automatically. Use `/workspace status` to see the folder and
`/workspace off` to revoke access. Switching chats, disconnecting or
leaving the session also ends access. After a lost connection the chat
says so, and asks you to approve the same folder again before your next
message goes out. Editing a message with Up creates
a branch. If you had a workspace open, the new branch asks you to
approve it again. Press `y` to enable it, then Enter to send the draft.
Run one prompt at a time: messages and commands for the bot wait until
the run is finished.

Choose a trusted project with no secrets. Your home directory and the
directories that contain it are refused. Hidden and ignored files are
included. The terminal skips symlinks, Git internals, common credential
paths and recognizable keys. A source file such as `token.go` is judged
by its text: a literal password or key hides it, a type, a call or a
variable does not. A refusal names the rule, and a listing or search says
how many entries it left out. These filters cannot identify every secret.
The model sees tool results. In server chat, the server and bot receive
them too, and results may stay in history. Direct mode uses OpenRouter.
Only completed prompts and answers are brought to the server from there.

Use relative paths within existing directories. Files must be UTF-8 text
up to 512 KiB. Read before editing or overwriting. The terminal checks
for intervening changes. Search matches literal text and filenames.
It looks through the project's own files first and then through dependency
and build directories such as `node_modules`, `vendor`, `target` and
`.venv`, unless the path names one. A search stops after 4000 entries,
8 MiB of text or 48 KiB of results and then says what it did not search.
Long results are truncated. There is no local shell or delete tool.
Temporary chats, group chat, scheduled jobs and `ask` have no laptop tools.

### Group chat

`/group` opens the room with all bots. It has a message box of its own;
what you were writing to a bot stays where it is. Enter sends, Tab
completes an `@name`, the arrows (in an empty box), PgUp and PgDn scroll,
Esc closes. Ctrl-S opens the
settings: the room on or off, how likely an answer and a follow-up are,
how many bots a message is put to, handing over, the reply length, and
which bots take part. They are kept on the server and hold for every
client. From a shell, `assistants group [message…]` reads the room or
sends to it and prints the replies.

### Commands you run yourself

Type `!ls` to run a command in the current bot's server environment.
The bot needs Bash enabled and a regular server chat. Pi saves the command
and output in that chat with model context excluded, and the other windows
that have the chat open show both when the command ends. In Direct mode there is
no server to run it. An `assistants direct` session accepts `!` with a
bot selected with `-b` and an available server, and
creates a separate server chat for the commands. Direct messages and
laptop files are never sent with them. A server failure does not run
the command locally.

Use `/lcd ~/project` to change the local working directory for this terminal
session. Relative paths, `..`, and spaces work. Use `/lcd` to show the
directory, `/lcd ~` for home and `/lcd -` to return to the previous one.
This sets the directory for `!!` and relative local paths in commands
such as `/attach`, `/save`, `/export` and `/workspace`. It leaves the bot's
approved folder and the server directory unchanged.

Type `!!ls` to run a local shell command in either interactive mode. It
runs as your user in the directory chosen with `/lcd`. Before the first
`/lcd` change, it starts in the selected workspace or the terminal's
starting directory. This is a regular shell with your laptop permissions.
Workspace file restrictions apply only to model tools. Laptop commands
and output stay in the terminal. Use only commands you trust.

Both shortcuts take a single line and print combined output, with a
nonzero exit code on failure. Each command starts a new shell, has no
interactive input and has a time and output limit. Ctrl-C cancels.
Switching chats stops a running command. A lost connection stops only a
server command. The command's line says when either happens.
A `!!` command ends when its shell exits. What it started with `&` keeps
running as long as the client does, but its later output is not shown.
Neither shortcut is a model tool. `assistants ask` has no shell shortcuts.

### Server chat

The chat does what the web UI does, with keys and commands (`?` shows
the keys, `/help` lists every command, and typing in either searches both,
typing mistakes forgiven): `/settings` (or `/bot edit`) edits
the open bot field by field, `/bot [name]` switches to another bot by
its name or role (`/bot new [name]`
opens the same rows for a bot to be, picture included, and makes it
with "Create bot"; `duplicate`, `delete`, `avatar <picture>`), Alt-M or `/model` picks a
model from a list that says where each is hosted, what it can do and
why one is unavailable, `/theme` chooses the colours (kept in
`config.toml`; the default is the terminal's own), `/thinking <level>` sets how much the model reasons,
`/skills`, `/prompts`, `/mem` and `/files` open the lists the web UI
has pages for. `/mem` lists the bot's memory files (`n` adds a topic
with its line in the index, `d` deletes one and its line) and Enter
edits one on the whole screen with the keys of the message box
(standard, Vi or Helix): Enter is a line break there, Ctrl-S saves,
Ctrl-E takes the text to `$EDITOR` and back, Esc closes (in Vi and
Helix from normal mode; Ctrl-Q from any) and asks before unsaved text
is dropped. If the bot wrote to the file meanwhile, nothing is saved:
its text is shown above yours, and saving again replaces it. Ctrl-K switches bot or chat, and there Ctrl-R renames and
Ctrl-D deletes a chat (`/undo` or Ctrl-Z brings it back). Ctrl-L or
`/later <text>` sends a message for after the answer in flight, where
Enter steers it. Ctrl-X chooses a message, a code block or a link to
copy. `r` sends again what failed or got no answer. `/usage` shows the
day's requests and tokens against the limits. The text of an unsent
message stays with its chat and survives a restart. When the server
refuses the password, the chat asks for it and goes on.

Up and Down scroll the conversation a few lines, PgUp and PgDn a screen,
Home and End (in an empty box) go to its ends. In a message of several
lines Up and Down move the cursor first, and scroll from its first and
last line on; in a list of completions they choose.

To edit a sent message, press Alt-E (or `/edit`): your last message is
marked in the conversation. Alt-E again or Up and Down go to the others,
Enter takes the marked one with its files into the box, and what followed
it is dimmed. Sending it never rewrites the chat: it goes on in a branch,
a new chat that ends before the original; the old chat stays, and the
branch says where it came from. Until you send it nothing is made, and
Esc gives back what the box held. In Ctrl-X, `e` edits a message in the
same way, `r` asks a question again (an older one in a branch), `s`
shares the answer and `v` reads it aloud.

A chat that has branches says so at its top. `/branches` (or `/tree`)
shows the tree: every chat below the one it left, with the message it
goes its own way with, and the open one marked "you are here". Enter
goes to a chat; typing filters.

A picture in an answer (an SVG block) is one line, `▣ SVG picture
240×160 (1.2 kB)`; Ctrl-O shows its source. `/save [n] [path]` writes
it to a file, `/open [n]` shows it: an SVG is first drawn to a PNG with
`rsvg-convert` (it is never handed to the desktop as it is, where a
browser would run its scripts), a picture a tool made is fetched and
opened with `xdg-open` (`open` on macOS). `n` counts the chat's
pictures from the top; without it the last one is meant.

`/speak` reads the last answer aloud, `/speak on` every new answer when
it is complete, Esc stops the reading. The text goes to the standard
input of `spd-say -e` or `espeak-ng --stdin` (`say` on macOS),
whichever is installed, or of the command in the config file, an
argument list that no shell ever sees:
`speak_command = ["espeak-ng", "--stdin", "-v", "en"]`. Code is read as
"code block", a table as "Table, 3 rows", links by their text.

`/export [--html] [--tools] [path]` saves the chat as Markdown by default.
Use `--html` for a standalone HTML file. The terminal client saves to
the current directory by default and keeps existing files. `/share` makes a public, read-only link to the last
answer with its question (`/share chat`: the whole chat; `--days N`
lets it end; `--photos` copies the pictures into it), shows it and
copies it; anyone with the link can read it. `/shares` lists the links
and revokes one with `d`. A dot in the sidebar and in Ctrl-K marks a
chat with an answer you have not seen (per bot: how many); opening the
chat, or watching the answer arrive, marks it read for all clients.
Opening a bot that has such chats opens the most recent of them. An
answer that arrives while another window has the keyboard counts as seen
once you come back to the terminal, if the terminal reports its focus
(in tmux: `set -g focus-events on`).
`/usage` and the sidebar's usage line show the day's cost where the
providers report it. All of this needs API level 2 or newer; an older
one is said to be too old.

`/tasks` (also `/schedules`, `/scheduled`, `/cron`) lists the open
bot's scheduled tasks (`/tasks all`: every bot's; `a` in the list
switches between the two): a prompt the bot gets at set times, each run a new chat
that turns up unread, with a clock (`◷`) in the sidebar and in Ctrl-K
and "From the scheduled task …" at its top. A row has the rule in the
server's words, the next run in the server's time zone and how the
last run went; Enter edits the task, `n` makes one, Space switches it
on or off, `r` runs it now (the list is asked until the run is over),
`d` deletes it, `o` opens the chat of the run in flight, to watch it
work, or else of the last run, and `h` lists its
past runs (Enter there opens a run's chat). The editor is a
form like the bot's: title, prompt (a line, or Ctrl-E for `$EDITOR` and
several lines), when, the model ("Bot's default (currently …)" first:
whatever the bot has when the task runs), the thinking level (the same
default, and Off as a level of its own), Deep research (requires web access), and how many result chats to
keep. When is typed
in words, `daily 07:30`, `weekdays mon,wed 07:30` (without days: Monday
to Friday), `every 6 hours`, `once 2026-12-24 18:00`; what cannot be
read is asked for again with the reason. `assistants schedules` takes
the same words in `--rule`.

A bot with "Pictures" on in `/bot` (`--images` on the command line)
makes a picture when asked: the tool's line reads "Made a picture",
with the picture under it for `/open` and `/save`, and `/usage` and the
sidebar count the day's pictures. "Generate picture" in `/bot` makes a
profile picture from a prompt: the server suggests one, Enter makes the
picture, and then "Open preview" shows it in the desktop's viewer, "Try
again" makes another and "Use" gives it to the bot. Both rows say so
where the server makes no pictures.

`/deepresearch <question>` is a command of the bots (it completes like
the others): each search, page and note is a line as it happens, the
notes with their text until the run is over, the status line follows
the run ("Reading source 7 of 25: example.org", "Writing… 4200
characters") and the report it writes is a line under the answer,
`▤ research/2026-12-19-heat-pumps.md`, as is every file a bot writes
for you. `/view [n]` reads one in place of the chat, Markdown rendered
as the answers are (`s` saves it, `e` opens it in `$EDITOR`, Esc
closes; a file that is not Markdown goes to `$EDITOR`, as in `/files`),
and `/save file [n] [path]` writes it into the directory the client
runs in. `/shares` names the bot of each link. These need API level 3
or newer.

The line above the message box says of every chat which kind it is, and
how to get to the other: `● Saved · /temp: a temporary chat`, or
`◌ Temporary, not saved · /saved: back to the saved chats`. `/saved`
opens the saved chat that was open before, and leaves the temporary one
open.

`/temp` (or Ctrl-T in Ctrl-K, for the bot of the chosen row) opens a
temporary chat, made on the server at once. A line at the top says so
for as long as it is open, "Temporary chat · not saved on this server,
still sent to the model provider · ends in 58 min", with the time kept
current by the server, and the status line carries `◌ Temporary`. The
chat is not among the saved ones; while it is open, the sidebar and
Ctrl-K have a row for it (`◌ Temporary · 58 min`). The client writes
nothing of it to its state file: not as the last chat, not the
text in the message box (Ctrl-E hands it to the editor from `/dev/shm`
where the system has one). `/end` ends it after a question (y, or
anything else for no); `/clear` ends it and opens a new one, without
an undo. `/export` works, and is how you keep one. `/share` and `/edit`
answer with the server's sentence ("A temporary chat cannot be
shared: …"); Up does not offer an edit there, and Ctrl-X offers `r` for
the last question only. Files are attached for that chat alone
(`/attach` sends them with it, and they go with it). Another chat can
be opened over it: it stays open on the server until its time is up,
and `/temp` goes back to it, with the text and the files that waited
there. When it has ended (ended elsewhere, nothing said for the
server's time, the server restarted) the server's sentence is shown,
what was said stays on screen, and nothing more can be sent: "/temp
for a new temporary chat, Ctrl-K for your chats". The server keeps at
most five open; `/temp list` shows them (Enter opens, `d` ends one, `D`
ends all) and `/temp end-all` ends them, which is also the way out when
the limit is reached (the web UI and the app show the same list). Quitting with one
open asks once, "End the temporary chat? It is lost when you quit.",
and ends it on the server. `assistants ask --temp` asks one question
in a temporary chat and deletes it afterwards, also on an error and on
Ctrl-C (`-c` with it is a usage error; `--json` has
`"temporary":true`); a delete that fails makes the command fail.
`assistants chats` never lists one. The server's refusals are shown
as it words them (it makes none right now; five are open already).
These need API level 4 or newer.

In the chat, Ctrl-E or `/editor` writes the message in `$VISUAL` or
`$EDITOR`. The message box has the same Vi or Helix keys as the web UI
and takes the same setting from the server: `/keys vi` (or `helix`,
`standard`) changes it there, for all clients. `editor_keys = "vi"` in
the config file wins on that machine. Redo is `U` in the terminal,
because Ctrl-R searches. What a bot
or a web page sends is stripped of terminal control sequences before it
is printed.

`ask` writes only the answer to stdout, so it pipes. Exit codes: 0 ok,
1 failed, 2 usage, 3 not signed in, 4 unreachable, 5 a confirmation
(send a form, sign in) waited and nobody answered in time (the answer
is still printed), 124 timeout, 130 interrupted.

## Sync and timeline

Press **F8** to inspect this server's sync status and recent activity.
**F7** still switches servers manually. The CLI uses the selected backend.

```
assistants timeline [chat-id]
assistants sync status
assistants sync now
assistants sync review ID
assistants sync resolve ID local
assistants sync resolve ID remote
assistants sync resolve ID edit < reviewed.txt
```

Use the coordinator for transfers and decisions. Choose one resolution.
Local means coordinator and remote means peer. An edit replaces memory
or the persona, or appends a note to a chat. A profile choice keeps
the whole portable profile even though review shows only its persona.
See [synchronization](synchronization.md) for scope and recovery.

A persistent **SYNC PAUSED** banner in the TUI shows the number of
conflicting items. Press **F8** for details. Interactive CLI commands
also warn on stderr. Other items keep syncing. A disconnected peer
shows the most recently reported count until the next successful pass.

### Delete a saved message

In selection mode choose a saved question or answer, press `d` and
confirm. Reopen the chat first for messages that arrived live. The CLI
accepts `assistants delete-message <bot> <chat-id> <entry-id> --yes`.
Later replies and shared snapshots stay. The edited session syncs to
the other server.
