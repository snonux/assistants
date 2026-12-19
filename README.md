<p align="center"><img src="assets/logo.svg" width="96" alt=""></p>

# assistants

Personal LLM bots that you host yourself. Each bot has a name, a face, a
persona and a memory of its own, and you talk to it from a browser, an
Android phone or a terminal. The same conversation is on all three.

![The web UI: bots on the left, a chat with a table and a source link](assets/screenshot.png)

A bot is useful for the things you would ask a knowledgeable friend:

- plain conversation about anything, with a memory of what you told it
  ("remember that my sister's birthday is 3 May"),
- research on the web with sources (`/research which heat pump …`),
- a photo of a meal for an estimate of calories and nutrients
  (`/nutrition`), a PDF or a document to read and summarise,
- and what one bot knows, another can look up (`/bots Ada what did we
  decide about the roof?`).

Under the hood every chat is a [pi](https://github.com/earendil-works/pi)
agent session (`pi --mode rpc`) with file tools, a shell in a sandbox,
skills and prompt templates. The models come from Ollama Cloud and
OpenRouter through a proxy that keeps the API keys away from the bots.

## How it is built

One pod, two containers, one image:

```
 browser / Android app / terminal
               │  HTTPS (optional basic auth at the ingress)
               ▼
 ┌─────────────────────────── pod ───────────────────────────┐
 │ server (assistantsd, uid 1001)     agent (uid 1000)        │
 │  API, web UI, websocket streams     assistants-runner      │
 │  LLM proxy on 127.0.0.1:8081  ◄───  pi, one per live chat  │
 │  holds the API keys and password    bash, files, web tools │
 │           │   unix socket /run/assistants/runner.sock  ▲   │
 │           └────────────────────────────────────────────┘   │
 │  config volume: rw here, ro there   home volume: ro here,  │
 │  (profiles, skills, prompts)        rw there (memory,chats)│
 └────────────────────────────────────────────────────────────┘
```

The agent container is treated as hostile, because a bot runs shell
commands and reads web pages that may try to instruct it:

- It has no secrets: no API key, no password, no Kubernetes token.
- It reaches the models only through the proxy, which allows a handful
  of paths, puts the real key in, and enforces a daily budget.
- It cannot change what it is: bot profiles, skills, prompts and pi's
  configuration are on a volume it mounts read-only.
- The chart's NetworkPolicy lets the pod reach the internet and DNS,
  and nothing private: not your LAN, not other pods, not the API server.
- The API it could reach on the pod's loopback wants the password,
  which it does not have.
- Web content and attachments are marked as untrusted in the prompt, and
  the web UI builds every message from text nodes under a strict
  Content-Security-Policy.

## Try it locally

Needs podman, [just](https://github.com/casey/just), and an API key for
Ollama Cloud (`OLLAMA_API_KEY`) or OpenRouter (`OPENROUTER_API_KEY`) in
your environment.

```sh
just run        # builds the image, starts a pod on http://127.0.0.1:18480
just stop
```

The password of the local pod is printed by `just run`.

## Install with Helm

```sh
kubectl create secret generic assistants-keys \
  --from-literal=password="$(openssl rand -base64 24)" \
  --from-literal=ollama-api-key="$OLLAMA_API_KEY"

helm install assistants deploy/helm/assistants \
  --set image.repository=registry.example.org/assistants --set image.tag=0.5.1 \
  --set secret.existingSecret=assistants-keys \
  --set persistence.enabled=true \
  --set ingress.enabled=true --set 'ingress.hosts[0]=assistants.example.org'
```

Build and push the image first (`just image`, then tag and push). See
`deploy/helm/assistants/values.yaml` for the rest: basic auth with
Traefik, existing volume claims, budget, time zone. Leave
`networkPolicy.enabled` on, and use a CNI that enforces it.

There is one login: the password. Put the server behind TLS. Wrong
guesses are throttled (ten tries, then one every six seconds per source),
so a password of your own choosing is fine; a reverse proxy login in
front of it is possible and works with all clients, but not needed.

## Clients

All three clients have the same slash commands, the same themes and
the same way of naming a bot ("Dr. Lagos · Nutritionist": its name,
and its optional role). The commands and the themes are listed in
[docs/commands.md](docs/commands.md).

**Web.** Open the server's address and sign in with the password. Bots on
the left, their chats below, the conversation on the right; on a phone
one pane at a time. Attach files by button, paste or drag and drop; type
`/` for commands. A message sent while the bot answers is queued; Stop
ends the run and gives queued text back. A failed upload can be tried
again on its chip. Where the browser has speech recognition (Chrome,
Edge, Safari), a microphone button dictates into the message box; the
browser does the recognising, not this server. Under a message of yours
are its buttons: copy it, ask it again, or edit it. Editing never
rewrites a chat: it opens a branch that ends before the message, with
the message back in the box ("Branched from …" at the top links to the
chat it came from). Asking the last question again sends it once more;
an older one is asked in a branch. Up in the empty message box edits
your last message.

*Pictures.* An SVG document in an answer's code block is shown as a
picture, with its source, an SVG and a PNG download under it. It is
drawn as an image, never as part of the page, and a document that is
too large or declares entities stays code. Pictures a tool made in the
bot's home appear under its tool line. A bot whose profile has "May
generate pictures" on makes a picture when asked for one ("Made a
picture", while it works "Making a picture…"); the switch cannot be
moved on a server that makes no pictures. A click on any picture, a
photo of a message, a generated one or an SVG, opens it large over the
page (Esc or a click closes it; a button downloads the file, a JPEG as
`.jpg`). Next to "Change picture" in the bot editor, "Generate
picture…" makes a profile picture from a prompt, suggested from the
bot's name and persona: Generate, look at the preview, try again or
use it. The usage line counts the day's pictures ("3 of 20 pictures").

*Scheduled tasks.* `/tasks` in a chat (also `/scheduled`, `/cron`), or
"Scheduled tasks" in a chat's menu and in the bot editor, lists the
bot's tasks, with a switch to those of all bots (`/tasks all`, or the
link in the side panel's foot). A task is a message the bot is sent daily at a
time, on chosen days of the week, every N hours or once; clock times
are in the server's time zone, which the page names. Each task shows
its rule, the next run, how the last run went with a link to its chat,
a switch, "Run now", Edit and Delete; one the server switched off says
why ("Switched off after three failures", "Done"). Every run is a new
chat: it has a small clock in the chat list and "From the scheduled
task …" under its head. A task runs with the model its bot has at that
time, unless its editor names one ("Bot's default (currently …)" is the
first entry); when that model is gone from the server the run fails
and says so, rather than answering with another. "Past runs" lists the
last 50 runs of a task: when, how it went, the model, how long it
took, and the chat.

*Files and deep research.* A file the bot wrote for you (a report, a
list) is a chip under its answer; it opens in the bot's files page,
Markdown rendered, with a download. The files page opens every file
that way. `/deepresearch <question>` (also a suggestion in an empty
chat of a bot with web access) reads many pages and writes such a
report; the status line says which source it is at.

*Reading aloud.* Where the browser has speech synthesis, every answer
has a speaker button (again, or Esc, stops it), and "Read answers
aloud" in the side panel reads each answer as it is written, sentence
by sentence; "Voice" beside it picks the voice and the speed. These are
choices of the browser they are made in. Code is not read out ("code
block"), nor are addresses.

*The chat's menu* (the dots in the head) exports the chat as Markdown,
with or without what the tools did, prints it (the browser's print
dialog saves a PDF: the conversation alone, without the page around
it), and shares it. Sharing makes a public, read-only link to a copy of
an answer with its question, or of the whole chat, for a time you
choose; "Shared links" in the side panel lists them and revokes them.
(Only where the server has shares on.)

*Unread.* A chat with an answer you have not seen has a dot in the
list, its bot too, and the tab's title starts with their number.
Opening the chat marks it read, in every client. The usage line under
the lists shows today's cost where the providers report it.

`/clear` starts the conversation over with an empty context (the old
chat goes to the trash; Undo brings it back and opens it again). Picking another model in
a chat that has messages asks whether to continue with it or to start
fresh: fresh is a new chat with an empty context, and the earlier
messages stay on screen above a line, so they can still be copied. All
three clients do both.

*Temporary chats.* The dashed clock beside the + of a bot's chats (or
Ctrl+Shift+L, or "New temporary chat" in the chat's menu) starts a chat
that is not kept: it is in no list and no search, and the server
removes it, with the files sent in it, when it ends. A line under the
dashed head says so for as long as it is open, "Temporary chat · Not
saved on this server. Still sent to the model provider.", with the time
it has left (60 minutes after the last thing said, unless the server is
set otherwise) and "End now". It cannot be shared or branched, so only
its last question can be asked again; the menu still exports it as
Markdown and prints it, which is how you keep one yourself. `/clear`
ends it and opens a new temporary chat, without an Undo. When it has
ended, here or on another device, the message box gives way to the
server's sentence, "New temporary chat" and "Back to chats". The
browser keeps nothing of it either: no draft text, and its id only in
the address, so a reload shows it again while it lives. Where the
server makes no temporary chats right now, the button is greyed and a
click says why.

*Who answered, and how fast.* Under each answer a quiet line names the
model that gave it (a chat's model can be switched), its speed in
tokens per second, the time to the first token and how fast the prompt
was read; the chat's head (the status line in the terminal) shows how
full the context is, as `12.3k / 128k (10%)`. The server measures, so
all clients show the same. The first token waits for the network and
the provider too: the prompt speed is a lower bound. An answer loaded
from the history has its tokens per second over the whole request and
no first-token time.

*Sidebar.* On a wide screen the button at the left of the head, or
Ctrl+\, hides the list of bots and chats and shows it again; this too
is kept on the server.

*Keys.* `?` (outside a text box) lists them: Ctrl+Shift+O starts a new
chat, Ctrl+Shift+L a temporary one, Ctrl+K goes to the search of the bot's chats, Ctrl+\ folds the
sidebar, `/` goes to the message box and Esc stops the answer.

*Thinking.* Next to the model in the chat's head is the thinking level
of this chat, for models that reason; `/thinking low` (or `/effort`)
does the same and completes its levels. A change leaves a quiet line in
the conversation ("Thinking: low"). The bot's own level, which new chats
start with, is in its profile.

*Menu and commands.* The sidebar holds the bots, the open bot's chats
with their search, and "New chat". Everything else is in the menu at
its top (☰), in three groups (This bot, All bots, App), each entry with
its slash command and its shortcut; the arrow keys, Home, End and a
letter move in it, Escape closes it. Every entry is also a command of
the message box: `/settings`, `/newbot`, `/theme`, `/keys vi`, `/help`
for all of them ([docs/commands.md](docs/commands.md)).

*Budget and theme.* The sidebar's foot shows today's requests and
tokens against the day's caps, in amber from 80 % of either. `/theme`
(or "Theme…" in the menu) chooses the colours: System, Light, Dark, or
one of the named themes (Solarized, Cyber, Retro Future, Paper, …),
with a preview while you move through the list. The choice is kept on
the server like the editor keys (the browser keeps a copy to start
with, so the page does not flash in the other theme).

*Editor keys.* `/keys` (or "Editor keys…" in the menu) has a choice of Standard, Vi or Helix
keys for the message box and the persona, memory, skill and prompt
editors. The choice is kept on the server, so it is the same in every
browser and device after signing in (the browser keeps a copy to start
with). The box starts in insert mode and
returns to it after sending; Esc leaves insert mode, Enter sends from
normal mode too, and an indicator shows the mode and a pending count.
Undo, redo and one register (also copied to the clipboard) are its own.

- Vi: `h j k l w b e W B E 0 ^ $ gg G f t F T ;` with counts; `i a I A o O`,
  `x X D dd d`, `s S C cc c`, `yy Y y`, `p P`, `r J ~ u Ctrl-r .`;
  objects `iw aw i" a" i( a( i[ a[ i{ a{`; visual `v V` with `d x y c s`.
- Helix: `h j k l w b e W B E f t F T gh gl gs gg ge x % ; Alt-;` select,
  `v` extends; `i a I A o O d D c y p P r u U J ~`; `mi` `ma` with `( [ { " ' w`.

**Terminal.** `go install github.com/snonux/assistants/cmd/assistants@latest`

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
assistants schedules edit Ada "Morning news" --model ""   # back to the bot's model; also --title, --rule, --keep, --prompt
assistants schedules runs Ada "Morning news"   # its past runs: when, result, model, duration, chat (--json)
assistants schedules run Ada "Morning news"   # run it now and wait; also on, off, rm (by id or title)
assistants skills list                # and prompts: list, show, edit, rm
assistants files bots                 # what the bots wrote; -o saves a file
assistants chats Ada                  # • marks a chat with an answer you have not seen
assistants unread                     # the unread chats of all bots; prints nothing when none (status bars)
assistants fork Ada last              # branch before your last message: prints the new chat and the text
assistants export Ada last -o chat.md # the chat as Markdown; --tools adds what the tools did
assistants share Ada last             # a public link to the last answer (--all, --entry ID, --days 7, --photos)
assistants shares                     # list the links; shares rm <id> revokes one
assistants ask --speak "the weather?" # read the answer aloud when it is complete
assistants ask --temp "a question that should leave nothing behind"   # a temporary chat, deleted afterwards
assistants logout                     # forget the stored password
```

The chat does what the web UI does, with keys and commands (`?` lists
them, `/help` lists every command): `/settings` (or `/bot edit`) edits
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

Editing a sent message never rewrites a chat: Up in an empty message
box (or `/edit`) opens a branch, a new chat that ends before your last
message, with that message and its files in the box; the old chat stays
and the branch says where it came from. In Ctrl-X, `e` does this for
any of your messages, `r` asks a question again (an older one in a
branch), `s` shares the answer and `v` reads it aloud.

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

`/export [--tools] [path]` saves the chat as Markdown (into the
directory the client runs in, like `/files`' Ctrl-S; never over an
existing file). `/share` makes a public, read-only link to the last
answer with its question (`/share chat`: the whole chat; `--days N`
lets it end; `--photos` copies the pictures into it), shows it and
copies it; anyone with the link can read it. `/shares` lists the links
and revokes one with `d`. A dot in the sidebar and in Ctrl-K marks a
chat with an answer you have not seen (per bot: how many); opening the
chat, or watching the answer arrive, marks it read for all clients.
`/usage` and the sidebar's usage line show the day's cost where the
providers report it. All of this needs a server of 0.4.0; an older one
is said to be too old.

`/tasks` (also `/schedules`, `/scheduled`, `/cron`) lists the open
bot's scheduled tasks (`/tasks all`: every bot's; `a` in the list
switches between the two): a prompt the bot gets at set times, each run a new chat
that turns up unread, with a clock (`◷`) in the sidebar and in Ctrl-K
and "From the scheduled task …" at its top. A row has the rule in the
server's words, the next run in the server's time zone and how the
last run went; Enter edits the task, `n` makes one, Space switches it
on or off, `r` runs it now (the list is asked until the run is over),
`d` deletes it, `o` opens the chat of the last run and `h` lists its
past runs (Enter there opens a run's chat). The editor is a
form like the bot's: title, prompt (a line, or Ctrl-E for `$EDITOR` and
several lines), when, the model ("Bot's default (currently …)" first:
whatever the bot has when the task runs), and how many result chats to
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
the others): the status line follows the run ("Reading source 7 of 25:
example.org") and the report it writes is a line under the answer,
`▤ research/2026-12-19-heat-pumps.md`, as is every file a bot writes
for you. `/view [n]` reads one in place of the chat, Markdown rendered
as the answers are (`s` saves it, `e` opens it in `$EDITOR`, Esc
closes; a file that is not Markdown goes to `$EDITOR`, as in `/files`),
and `/save file [n] [path]` writes it into the directory the client
runs in. `/shares` names the bot of each link. These need a server of
0.4.1.

`/temp` (or Ctrl-T in Ctrl-K, for the bot of the chosen row) opens a
temporary chat, made on the server at once. A line at the top says so
for as long as it is open, "Temporary chat · not saved on this server,
still sent to the model provider · ends in 58 min", with the time kept
current by the server, and the status line carries `◌ Temporary`. The
chat is in no list (not in the sidebar, not in Ctrl-K), and the client
writes nothing of it to its state file: not as the last chat, not the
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
These need a server of 0.4.2.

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

**Android.** `assistants-android/` is a Flutter app: bots, chats, photos
from the camera, sharing into a bot from other apps, voice input. See
its README.

## Bots, memory, skills

A bot's profile (name, persona, model, tools, skills, colour, picture)
is edited in the web UI or the Android app. Its memory is plain Markdown
in its own directory: `MEMORY.md` is an index it reads before every
answer, `memory/*.md` are topic files it opens when they matter. You can
read and edit all of it under "What … remembers".

Skills (`agent/skills/`) teach a bot a procedure and are switched on per
bot: `nutrition`, `research`, `bots` (asking the other bots). Prompts
(`agent/prompts/`) are the slash commands: `/remember`, `/memory`,
`/bots`, `/nutrition`, `/research`. Both can be edited in the web UI;
your own survive upgrades, and built-in ones you have not touched are
updated with the image.

## Models

`agent/pi/models.json` lists the models; every model selector says
where a model is hosted, in the row and for the chosen one ("gemma4
31B · Ollama API", "… · OpenRouter API, paced like a Mac Studio M5 Max
64GB" for a simulated one), and shows which see
images, which think, and which have no API key on this server. The
server makes those words (`host` in `GET /api/models`), so a further
host needs no change in a client. A model
without vision is told that it cannot see an attached picture, instead
of guessing.

The `mac-studio-sim/…` models are the same cloud models paced like a Mac
Studio M5 Max with 64 GB running them locally: a wait before the first
token that grows with the conversation, then about 35 tokens per second.
They are for finding out what local hardware would feel like before
buying it. `/macsim` in a chat shows and changes the pacing.

## Configuration

Environment of the server container:

| Variable | Default | |
|---|---|---|
| `ASSISTANTS_PASSWORD` | (required) | the one login of all clients, 12 characters or more (`ASSISTANTS_TOKEN` is its older name) |
| `OLLAMA_API_KEY`, `OPENROUTER_API_KEY` | | at least one |
| `ASSISTANTS_DAILY_REQUESTS` | 3000 | LLM requests per UTC day, 0 for no cap |
| `ASSISTANTS_DAILY_TOKENS` | 30000000 | tokens per UTC day, 0 for no cap |
| `ASSISTANTS_MAX_COST_USD` | 5 | what the per-request-billed providers (OpenRouter) may charge per UTC day, as far as they report it; 0 for no cap. Reached: those models answer 429 until midnight, the others go on |
| `ASSISTANTS_SHARES` | on | `off`: no public share links (`/s/…` answers 404) |
| `ASSISTANTS_PUBLIC_URL` | (none) | the address other people reach the server at; share links are made with it. Without it a link uses the address of the client that made it |
| `ASSISTANTS_DEBUG_REQUESTS` | (off) | a directory the proxy writes every model request to (whole conversations): for debugging what is sent, e.g. whether prompt caches can hit |
| `ASSISTANTS_BROWSER_URL` | (none) | where the browser daemon is (`http://host:8090`; it runs in a pod of its own with one Chromium per bot; its caps are measured for the chart's 2Gi memory limit, see [docs/browserd.md](docs/browserd.md)). Without it the server has no browser and says so in `/api/info` |
| `ASSISTANTS_BROWSER_TOKEN` | (none) | the token the browser daemon was started with, 32 characters or more. Server container only: never in the agent container |
| `ASSISTANTS_VAULT_KEY` | (generated) | the key the saved logins are encrypted with. Unset: the server makes one and keeps it in `<config>/state/vault.key`, on the same volume as the vault. That keeps the passwords from the bots (they cannot read either file) but not from whoever holds a copy of the volume; set the variable from a Secret to keep the key off the volume. A changed or lost key means the saved logins cannot be read any more |
| `ASSISTANTS_TEMP_TTL_MINUTES` | 60 | how long a temporary chat lives after the last thing said in it |
| `ASSISTANTS_TEMP_MAX_CHATS` | 5 | temporary chats open at a time (1 to 50); one more is refused with 429 |
| `ASSISTANTS_TEMP` | `/run/assistants-temp` | the memory-only scratch volume of the temporary chats, mounted in both containers (set it in both). Without it, or when it is not memory, the server makes no temporary chats and says why |
| `ASSISTANTS_AGENT_TEMP` | the same | the path the agent container sees that volume at, where a local run mounts it elsewhere |
| `ASSISTANTS_MAX_PROCS` | 5 | idle pi processes kept (a few hundred MB each) |
| `ASSISTANTS_LISTEN` | `:8080` | |
| `ASSISTANTS_HOME`, `ASSISTANTS_CONFIG` | `/home/agent`, `/config` | the two volumes |

`TZ` in the agent container sets the bots' time zone.

## Development

```sh
just test          # Go, web and chart tests, lint
just run           # the local pod: the server, the agent container and the browser pod
just e2e-local     # chats, memory, stop and resume, with a real model
just e2e-security  # what a bot cannot reach of another bot, the server or the browser pod
just e2e-web       # the web UI in headless Chrome
just browser-accept # the browser tool through a real bot, with small models
just android-test
```

Three more run tests where they need real privileges or the shipped
software: `just runner-test` (one Linux user per bot, in the agent image),
`just browser-test` (the browser daemon with its Chromium and sandbox) and
`just android-e2e` (the Android app against the local pod).
```

The API all three clients use is in [docs/API.md](docs/API.md).
[docs/design.md](docs/design.md) says why it is built this way.

## License

MIT, see [LICENSE](LICENSE). The image installs pi and other software
under their own licenses.
