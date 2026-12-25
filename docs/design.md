# Design

Why assistants is built the way it is. The protocol of the clients is in
[API.md](API.md); this page is about the server and the two containers.

## What it is

A personal, general-purpose chat and knowledge assistant, not a coding
tool. Several bots, each with a name, a picture, a persona, a model and
a memory of its own. Every chat is a session of the
[pi](https://github.com/earendil-works/pi) agent (`pi --mode rpc`): the
bots get pi's tools (read, write, edit, bash, grep, find, ls), web search
and fetch, skills and prompt templates. One API serves a web UI, an
Android app and a terminal client.

## Direct mode

While the server is unreachable, the Android app and the terminal client
continue the open chat with OpenRouter. It is a state of the chat, not a
chat of its own: same screen, same transcript, a line where the server was
left and a mark for as long as it lasts. The user turns it on once (in the
app's Settings, or with a line in the terminal's config file). That is
their consent to send the chat to OpenRouter, so a key that is merely
present starts nothing by itself. It begins only after several failed
attempts to reconnect, since most outages are a blip.

On Android a custom key stays on the phone.
[Device pairing](API.md#device-provisioning) allows a trusted phone to
obtain the server's real key over HTTPS, separately from chat and bot
configuration. A device can use the key independently of the proxy and its
spending limits. Revoking the device prevents a refresh. Rotate the key at
OpenRouter if the phone is lost.

**Nothing is answered twice.** Direct messages never enter the prompt
queue, and a message that was sent to the server and not acknowledged
waits for it: it may have arrived. Only what never left the device is
answered directly.

**The way back.** A completed exchange waits on the device for import, with
its own id (encrypted SQLite on Android, private files in the terminal).
The server checks the last visible entry before it writes a continuation
through the runner. If the chat changed meanwhile, both clients merge
without asking: the turns are appended below a marker, so both sequences
stay intact and nobody has to decide about a chat they are in the middle
of. The original timestamps can therefore go backwards at the boundary. A
deleted chat becomes a new one. The import route still offers `branch`,
which the line-oriented `assistants direct` uses.

**The web runs at OpenRouter.** Its `web_search` and `web_fetch` are server
tools: the model calls them and OpenRouter executes them. Every model with
tool support has them, neither client needs a search service or an HTML
reader, and a page that names an address in a private network is fetched
from OpenRouter's side, where it leads nowhere. They follow links, but run
no scripts and fill in no forms: that stays with the server's
[browser](browserd.md). A bot whose web switch is off has no web here
either. With a laptop workspace open the model has both, as it has with
the server: text from a page can then ask it to read a file and to put it
into an address. The workspace's own rules on secrets are the limit, so
open one only on a project whose text may leave the machine.

## Two containers in one pod

A bot runs arbitrary shell commands and reads web pages that may try to
instruct it. So the container the bots run in is treated as hostile,
and everything secret or authoritative lives in the other one, under
another uid. Inside the agent container every bot is a Linux user of
its own ([One user per bot](#one-user-per-bot)).

- **server** (`assistantsd`, uid 1001): API, web UI, the chats manager,
  the reader of pi's session files, and the model proxy. The only
  container with the Secret.
- **agent** (`assistants-runner`, uid 1000, and one uid per bot): starts
  one pi per live chat on the server's request, under that chat's bot's
  uid, and pipes its stdio through a unix socket on a shared emptyDir.

What follows from that:

- **Keys.** pi's `models.json` points every provider at the proxy on
  `127.0.0.1:8081` with a dummy key. The proxy allows a handful of
  paths, puts the real key in, and enforces a daily cap on requests,
  tokens and money (reserving an estimate per request in flight, and
  charging an estimate when an answer names no usage or no cost,
  because the bots write the requests). It forwards a chat request
  only for a model that is in `models.json`: without that, every model
  the provider sells is one `curl` away for a bot, at any price. The
  body's top level is read key by key for this, not decoded into a
  struct, so that two spellings of `model` cannot mean one thing to
  the proxy and another to the provider. And it refuses what a browser
  sends for a web page (an `Origin` or `Sec-Fetch-Site` header, a
  `Host` that is not its loopback address): the proxy has no login,
  and a page opened in the same network namespace is behind its only
  wall. pi's own requests (node's fetch) carry none of these marks.
- **Web tools.** `web_search` and `web_fetch` use the proxy's own
  `/web/search` and `/web/fetch` routes. Search uses the Mwmbl JSON
  endpoint by default. Operators can set `ASSISTANTS_WEB_SEARCH_URL`
  to a SearXNG `/search` URL, or to several services separated by
  spaces; `?engines=yahoo` names the engine of a SearXNG, so that one
  instance can be several of them. The first is used until it fails (an
  engine that asks for a CAPTCHA, a service that is down): the same
  search then goes to the next, which stays the preferred one until the
  server restarts, and the log says so. A service that finds nothing has
  not failed, but the others are asked as well. The server sends only
  the query and format to these fixed endpoints and refuses redirects. Search has its own
  upstream limits and uses no model credits.
  Fetch reads a public page directly. It rejects loopback, private,
  link-local, metadata and reserved addresses, checks redirects,
  and connects only to a checked address. Both tools wrap retrieved
  text as untrusted content.
- **Authentication.** The server checks the password itself, also
  behind a reverse proxy: the bots share the pod's network and can
  reach the port on loopback. Wrong guesses are throttled per source,
  and loopback counts as one source. Requests that change something
  and websocket upgrades check `Origin`.
- **Configuration is read-only for the bots.** Bot profiles, skills,
  prompts and pi's own configuration are on a volume the agent
  container mounts read-only. pi needs a writable agent directory, so
  each process gets a scratch copy. The persona and the memory index
  are injected by the `assistants` extension before every run, not read
  from a file in the bot's directory: a bot cannot reprogram itself.
- **The home is read-only for the server.** Every write to it (uploads,
  memory edits, trash) goes through the runner, which does it as the
  owner of the place it is for. The server reads it
  through `os.Root`, so a symlink planted by a bot leads nowhere, and
  only opens regular files without blocking (`internal/safefile`), so a
  FIFO or a huge sparse file cannot hang or bloat it. What the agent
  side sends is bounded everywhere: record size, replay buffer, open
  dialogs, the runner's replies, the time a spawn may take.
- **Network.** The chart's NetworkPolicy lets the pod reach DNS and the
  public internet and nothing private.
- **Untrusted text.** Web pages, attachments and other bots' notes are
  wrapped as untrusted content in the prompt. The web UI builds every
  message from text nodes under a strict Content-Security-Policy; the
  terminal client strips control sequences before it prints.

## One user per bot

The two containers keep the bots from the server. This keeps the bots
from each other: every bot is a Linux user of its own in the agent
container. A bot's pi, and every shell it starts, runs under that
bot's uid, and the bot's directories belong to it. One bot's bash
cannot read another bot's files, memory, sessions or temporary chats,
cannot read its processes' environment or memory, cannot signal or
trace them, and so cannot get the ticket that names another bot's chat
to the server's tool routes.

Who is who (`internal/runner/users.go`):

| who | uid:gid | |
|---|---|---|
| runner | 1000:1000 | `assistants-runner`; owns the top of the home |
| server | 1001, with group 1000 | the other container; reads the home, never writes it |
| bot *n* | 20000+*n* : 20000+*n* | *n* is the bot's number in the registry; in no other group |
| converters | 19999:19999 | `pdftotext` and `pandoc`, one at a time |

### The mechanism

To start a process as another user a process needs CAP_SETUID and
CAP_SETGID, and a container gets capabilities only when it starts as
uid 0. So the agent container starts as uid 0 with exactly these two
(everything else dropped, also from the bounding set; no privilege
escalation; the default seccomp profile). The runner is uid 0 for a
few system calls: mount points that came as root's (an emptyDir) are
given to group 1000 and a mode, which root may do with what it owns.
Then it sets `no_new_privs` again itself, becomes uid 1000 for good
and keeps the two capabilities. It never touches a file as uid 0
after that. With the two capabilities it does three things:

- **It starts pi as the bot.** The kernel clears all capabilities at
  that exec (the bot's uid is not 0, nothing is inheritable or
  ambient), and `no_new_privs` means no setuid bit or file capability
  brings one back. Measured in the pod: `CapPrm`, `CapEff` 0,
  `NoNewPrivs` 1, `setuid(0)` and `setgroups` refused.
- **It does the server's file operations as the owner.** A write for
  bot A is done on a thread whose filesystem uid is A's (`setfsuid`,
  the call file servers use for this). The kernel then makes the new
  file A's and checks every step of the path with A's rights. That is
  the whole answer to the classic danger of a privileged process
  walking a tree that hostile processes laid out: there is no
  privileged walk. The runner has no CAP_CHOWN, CAP_DAC_OVERRIDE or
  CAP_FOWNER; a symlink a bot planted leads, at worst, to what that
  bot could write itself, and `os.Root`, opened on the bot's own
  directory, keeps the operation inside that directory besides. It
  also means a volume on which root cannot chown (NFS with root
  squash) works: nothing is ever chowned.
- **It signals a bot's processes as the bot.** For the moment of one
  `kill` a thread takes the bot's effective uid. It needs no CAP_KILL.
  `kill(-1)` as a bot is one call in which the kernel signals every
  process of that uid: none is left to fork another.

Neither changes who may signal or trace the runner's thread: the
kernel decides that by the real and saved uid, which stay 1000.

What was not chosen:

- *User namespaces* (`hostUsers: false`): the cluster runs such pods,
  with idmapped mounts on an emptyDir, but a volume must support
  idmapped mounts, and NFS does not. It would also only change what
  uid 0 in the pod is worth on the node, not replace the mechanism.
- *A setuid helper or file capabilities*: they need privilege
  escalation allowed for the whole container, bots included.
- *The runner staying uid 0*: possible, but then every file it makes
  is root's, it does not work under root squash, and a mistake writes
  as root.
- *CAP_CHOWN and a walk that hands files over*: see above. The one
  case where files change owners, the migration, copies instead.
- *CAP_KILL*: not needed, see above.

### Who owns what

`bot` is the bot's own uid.

| path | owner:group | mode | |
|---|---|---|---|
| `<home>` | 1000:1000 | 0751 | bots pass, and cannot list |
| `<home>/.assistants` | 1000:1000 | 0700 | the registry of bot users, the layout marker |
| `<home>/bots` | 1000:1000 | 0771 | |
| `<home>/bots/<bot>` | bot:1000 | 0750 | the bot's directory and HOME; below it everything is the bot's, with its own umask (022) |
| `<home>/bots/<bot>/uploads/<id>` | bot | | the bot's copy of what was attached to its chats |
| `<home>/uploads` | 1000:1000 | 0750 | attachments as they were sent: the server serves them from here; no bot reads or changes them |
| `<home>/trash` | 1000:1000 | 0771 | |
| `<home>/trash/<stamp>-<bot>` | bot:1000 | 0750 | a deleted bot, under a uid nobody gets again |
| `<home>/trash/chats` | 1000:1000 | 0771 | |
| `<home>/trash/chats/<bot>` | bot:1000 | 0750 | the bot's deleted chats |
| `/run/assistants-temp` | 1000:1000 | 0771 | memory |
| `/run/assistants-temp/<chat>` | bot:1000 | 0750 | a temporary chat of that bot |
| `/tmp`, `/var/tmp`, `/dev/shm` | | read-only mounts | empty in the agent when bot users are enabled |
| `/run/assistants-scratch` | 1000:1000 | 0751 | bots can traverse to their directories |
| `/run/assistants-scratch/bots` | 1000:1000 | 0771 | |
| `/run/assistants-scratch/bots/<bot>` | bot:bot | 0700 | pi's agent directory, `TMPDIR`, `XDG_RUNTIME_DIR` of that bot |
| `/run/assistants` | 1000:1000 | 0750 | the runner's socket (0660) |
| `/config` | 1001 | read-only mount | profiles, skills, prompts, extensions: world-readable, as before |

A directory that came as root's stays root's with group 1000 and the
group gets the owner's bits; the table shows the usual case.

The bot's directory is the wall, and it is one directory: owner the
bot, group 1000, mode 0750. The server is in group 1000 and reads
everything below as group or as "other"; another bot is in neither
and does not get in, whatever the modes below are. So nothing depends
on a umask or on a setgid bit surviving `tar` or `chmod`, and a file
is readable to the server exactly when it was before. A 0771 parent
is where the runner makes such a directory: on a thread that is the
bot on the filesystem and holds group 1000, so the directory is the
bot's from its first moment. The server's group cannot be a bot's:
the server names no uid or gid, the runner derives them.

The bot owns its wall and can open it (`chmod o+rx`), or close it to
the server. Both hurt only the bot that does it; the runner puts the
mode back at every start of a pi and every file operation.

What the bots share on purpose goes through the server: attachments
(a copy per bot, made when the file is attached to that bot's chat)
and the `bots` skill (Bots and memory).

### The registry

`<home>/.assistants/users.json` maps a bot's id to its number, and
holds the next number. It is in the home because the numbers must
live and die with the files they own; it is written and synced
before a number is used. A number is never given twice: a deleted
bot's files lie in the trash under its uid, and moving them back is
still how a mistaken delete is undone. So 40,000 bots can be made in
the life of a home (uids 20000 to 59999, inside the 65,536 ids a
rootless container has); after that a create fails with a sentence
that says so. A damaged registry stops the runner: guessing would
hand one bot's files to another.

### The socket

With one uid for all, the runner's socket offered a bot nothing it
could not do itself. Now it would: "start pi as bot A", "write this
into bot A's directory". So its directory is closed to the bots
(0750, group 1000), the socket is 0660, and the runner asks the
kernel for the peer of every connection (`SO_PEERCRED`) and answers
only uid 1001. What the server may ask for is a short list: a path
must be in a bot's directory, in its deleted chats or in the uploads,
a move stays inside one bot, and a bot's directory itself is only
ever moved to the trash.

### Deleting a bot

The move of `bots/<id>` to the trash is the deletion. The runner
kills every process of the bot's uid first (one `kill(-1)` as the
bot), moves the directory, removes the bot's scratch. The uid is
retired with the directory. The same sweep runs whenever a bot's
last pi ends, which also catches what left pi's process group.

### Migration

A home from before has every file owned by uid 1000, and every bot
could write every other bot's tree. At its start, before it takes a
request (no bot runs), the runner copies each bot's tree: it reads as
uid 1000, which owns the old tree, and writes as the bot, into a new
directory that is the bot's. Regular files, directories and symlinks
are copied (a symlink as its text, never followed; a hard link as a
file of its own), with modes and times; anything else is left out
and counted in the log. Then the new tree takes the old one's name
and the old one is removed. The steps are renames
(`<id>.new`, `<id>.ready`, `<id>.old`), each start looks at what is
there, and a start after a crash goes on from the step it finds; a
half-written copy is thrown away. A bot's "directory" that is a
symlink or a file is left alone, and that bot is not started. Deleted
bots in the trash and anything else at the top of the home have no
bot to go to: "others" lose their access to them. A tree that cannot
be copied (a full disk: the copy needs the tree's size once) is left
as it was, its bot cannot be started and the log says so in capitals;
the next start tries again. When all is done a marker
(`.assistants/layout`) is written and later starts do not look.

`just e2e-migration` seeds an old home and starts the runner and
server from the local image in isolated Podman containers. It checks
that the API still serves chats, memory and files, that the bots have
separate access to their files, and that restarting leaves the migrated
files and layout marker in place. The check uses synthetic data and
needs no model key.

Attachments of chats from before the upgrade stay in `uploads/`: the
clients still show them, a bot can no longer open them (they were
everybody's). Attach the file again where a bot must read it again.

### Without it

`ASSISTANTS_BOT_USERS=off` (chart: `botUsers.enabled: false`) is the
pod of before: the agent container as uid 1000 without capabilities,
all bots that uid. It is for a place that cannot give the container
the two capabilities. The runner says so in capitals at every start,
the server once, and `/api/info` has `"bot_users": false`. There is no
quiet fallback: a runner that is to switch users and cannot refuses
to start and names the setting. A home that was used with bot users
cannot be used without them until its files are chowned back.

### What is left

- **The runner is worth more.** A bug in it that a bot can reach is
  now a way to every bot's uid and to uid 0 inside the container
  (with only these two capabilities, behind seccomp and
  `no_new_privs`): the other bots' files, not the server's secrets,
  which are in the other container, and no capability that reaches
  the node. What a bot can make it read is small on purpose: it does
  not parse pi's output (pi's stdout is the server's socket itself),
  it keeps the last bytes of stderr, it takes no request from a bot,
  and it reads a bot's tree only as that bot. A namespace with the
  "restricted" Pod Security Standard refuses the container;
  "baseline" allows it.
- **Process names are public.** `/proc` shows every user the list of
  all processes and their command lines (no `hidepid`: a container
  cannot remount `/proc`). A bot sees that another bot runs and what
  commands its shell started, including a secret somebody puts on a
  command line. Environment, memory, working directory and open
  files are closed (tested). pi's own command line holds the ids of
  the bot and the chat and no ticket.
- **Temporary files are per bot.** The chart and local Podman pod mount
  empty, read-only directories at `/tmp`, `/var/tmp` and `/dev/shm` in
  the agent when bot users are enabled. Tools get the bot's private
  `TMPDIR` and `XDG_RUNTIME_DIR`; tools with hard-coded temporary paths
  need to be configured to use them. Temporary chats use their own
  memory-backed scratch. Custom container deployments need the three
  read-only mounts and a writable scratch volume at
  `/run/assistants-scratch`. Upgrade the chart and runner image together
  so the runner uses the new scratch mount.
- **Loopback is shared.** Every bot reaches the model proxy and the
  tool routes; the caps are global, and a bot that listens on a port
  can be reached by another.
- **Chats of one bot are one user**, as they are one memory.
- **Resources are shared**: one memory and CPU limit for the
  container, no quota per bot on the home.

## Chats

- A chat is a pi session file in its bot's `sessions/` directory. There
  is no other registry: lists, history and search are read from the
  files, without a running pi.
- At most a few pi processes are kept (`ASSISTANTS_MAX_PROCS`); the
  least recently used idle one is stopped, a running one never.
- The events of a run in flight are kept in a bounded ring, so several
  clients can watch one chat and a client that lost its connection
  resumes where it was (`since` and `epoch`). Settled history comes from
  the session file.
- A run ends at pi's `agent_settled`, not at `agent_end`: after
  `agent_end` pi may still retry, compact or take a queued message.
- A prompt carries a client id. It is delivered once however often it
  is resent, and its user message comes back with that id, because the
  text does not identify it (attachments are cut from it, and a prompt
  template is given back as typed only when it is recognised).

- Editing an earlier message makes a branch, never a rewrite. pi's
  `fork` writes a new session file with the history before the message
  and then switches the process that ran it to the new session, so it
  is never run on a chat's own pi: a helper process is started on the
  chat's file for that one command and closed again. A branch at a
  chat's first message has nothing to copy and no file (pi writes a
  session with its first answer); it is a draft like any new chat.
  The clients ask for the branch when the edited message is sent, not
  when the editing begins: every change of mind used to leave a chat in
  the list.
- Where a branch came from is in the header of its session file, which
  pi writes. A branch at the first message has no such header, so the
  server notes its origin itself, beside the read marks
  (`state/read.json`). The tree of a chat's branches is put together
  from both whenever it is asked for: nothing about it is stored, so
  nothing can disagree with the files. A deleted chat stays in it as an
  empty place while it has branches.
- Which chats are unread is one read mark per chat on the config
  volume (`state/read.json`), set by the clients. The server does not
  guess who is looking at what.

### What another client does shows at once

An open chat has its own stream. The lists and the group room are read
with ordinary requests, and a second stream (`/api/events`,
`internal/changes`) says when to read them again. It carries no content:
what is shown comes from one route however the client learned of the
change, and a notice that was missed costs no more than the wait for the
next slow poll, which all clients keep. The changes of a client that is
slow wait in a set, so nobody has to be cut off for lagging. The server
publishes them in two places: in front of the bot routes, for every
request that succeeded and was not a read, so that a new route cannot
forget it, and in the chats, for runs that begin and end.

A user's `!command` is no run and pi sends no event for it, so the
server tells the chat's clients itself (`user_shell`), in the shape the
command has in the history.

## Temporary chats

A chat that is not kept: "Not saved on this server. Still sent to the
model provider." Two ways to build it were tried against a running
pod.

`pi --no-session` keeps the conversation in the pi process alone. But
this server reads a chat from its session file: the opening of a
stream, a reload, a second device. Without a file a reload shows an
empty chat, and everything that stops a process (the cap on idle
processes, the idle sweep, a profile or skill edit, a crash) ends the
conversation without a word. It would have needed a second transcript
in the server's memory, pinned processes and new failure signals: a
second kind of chat.

So a temporary chat is an ordinary session, written by pi as always,
in another place: a directory of its own on a **memory-only volume**
(the scratch: an emptyDir of medium Memory in the chart, a tmpfs
volume in the local pod), mounted read-write in the agent container
and read-only in the server, like the home. The spike showed that pi
writes one file per session, into the session directory it is given,
and nothing else that outlives its process, and that a second process
continues from that file. History, reload, eviction, respawn and a
killed pi then work unchanged, through a second `os.Root` and a
`sessions` store that finds a chat by its id and lists nothing.

- **Only the manager knows it.** A temporary chat is an entry in the
  chats manager's map and nowhere else. Lists, search, unread marks
  and the bot's preview are read from the sessions directories, where
  it never is. The server does not look into the scratch to find
  chats: after a restart it knows none, and has the runner empty the
  scratch before it makes a new one. The runner empties it at its own
  start as well.
- **The server names the chat, the runner the place.** A spawn carries
  `temp: true` and the chat's id; a file operation carries the id.
  Where the scratch is, is the runner's setting. The server cannot aim
  either at a path, and only write, convert and remove are offered
  there.
- **Its files go with it.** The working directory and home of a
  temporary pi are in the chat's workspace. Ordinary file tools,
  generated pictures and research notes use it. Uploads bound to the chat
  (`POST /api/uploads?chat=`) go beside the workspace, and the
  whole directory is removed when the chat ends: on delete, or when
  nothing was said for the time to live (`ASSISTANTS_TEMP_TTL_MINUTES`,
  default 60; looking at a chat is not saying something). It is
  removed after the chat's pi has gone, never before: a pi that is
  leaving would write its file again. The binding of uploads is strict,
  so that a file meant for a temporary chat cannot land in the home
  because the chat ended a moment earlier.
- **Nothing beside the file.** No read mark, no entry in the log of
  delivered prompts, no share, no branch, no trash; the info cache of
  the session store is not used for the scratch. The server remembers
  the ids of the last chats that ended, in memory, to answer "this
  temporary chat has ended" instead of "not found".
- **Not while requests are recorded.** `ASSISTANTS_DEBUG_REQUESTS`
  makes the proxy write every model request to a disk; no temporary
  chat is made while it is set. Nor on a scratch that is not a tmpfs:
  the server checks, and a pod without the volume simply has no
  temporary chats.
- **Bounded.** A handful at a time (`ASSISTANTS_TEMP_MAX_CHATS`, 5), 25
  MB of uploads each, and a size limit on the volume, whose content
  counts against the agent container's memory.
- **Memory.** In a temporary chat the extension refuses `write` and
  `edit` on `MEMORY.md` and `memory/` (of every bot), and a section of
  the system prompt says that nothing is to be remembered. The bot
  still reads its memory. The runner excludes the Bash tool and
  loads an extension that refuses Pi shell commands in temporary
  chats.

What it does not promise, and the clients' line does not claim:

- The conversation goes to the model provider with every message, and
  queries go to the web search. Usage is counted as always (numbers,
  no text).
- A temporary chat is not among the owner's saved chats, in no search
  and not unread; the clients list the open ones apart from them, from
  memory or from the server's list, and every chat says which kind it
  is. It is hidden from the
  other bots: its directory in the scratch belongs to its bot's uid
  and no other bot can enter it. Another chat of the same bot can read
  it while it lives, as it can read that bot's sessions. (Without bot
  users, `ASSISTANTS_BOT_USERS=off`, every bot can.)
- Memory-only means tmpfs: on a node with swap, pages can reach the
  swap device. The agent container's own `/tmp` (tool output that pi
  spills to a file, in the bot's private `TMPDIR` there) is a
  disk-backed emptyDir, as for every chat.
- A server that is killed leaves the scratch as it is until the pod
  goes or the server starts again; nothing can reach it meanwhile, as
  the ids are gone with the server's memory.
- What a client has on its screen, in its scrollback or in an export
  is the person's.

## Scheduled tasks

A schedule is a prompt, a bot and a rule (daily, on week days, every N
hours, once). Each run is a new chat, so a result is an unread chat
like any other and no client needs a second inbox.

- Only the owner makes schedules, through the API. They are one file
  on the config volume (`schedules.json`, readable by the server's uid
  only): a bot can neither write nor read it, and has no tool for it.
  A bot that could schedule itself could keep itself running.
- One run at a time, through one queue. A run is a pi process and a
  model request like a chat's; five tasks set for 07:00 must not be
  five of them at once.
- The start of a run is written to the file before the prompt is sent,
  together with the time of the run after it. A server that dies
  during a run finds the mark when it comes up, records the run as
  failed and does not make it again: a crash loop does not ask the
  model the same thing with every restart. Startup advances schedules
  past slots missed during downtime and writes one unread question per
  affected schedule in the bot's chats. The owner's explicit reply in
  that chat can queue one run outside the regular plan. The decision is
  saved before the worker starts the run.
- A run is bounded: a timeout stops it (pi's abort), three failures in
  a row switch the schedule off, the day's caps skip it rather than
  fail it, and only so many result chats are kept.
- The scheduler follows a run with `Chat.Wait`, not with a
  subscription. A subscriber is somebody who can answer an extension's
  dialog: with one present, dialogs wait instead of being cancelled,
  and a run nobody watches would hang on the first question.
- A run can be watched from its start. Its chat is made and noted
  before the prompt is sent, the lists name it (`running_chat`), and the
  question a missed run was approved in sends its clients there. The
  result alone was not enough: a research works for many minutes, and
  the row said "running" and nothing more.
- Clock times are in one zone, the server's (`ASSISTANTS_TZ`), computed
  day by day with the zone's rules rather than by adding 24 hours.
- A schedule may name a model; without one it stores none, and the
  run's chat is started from the bot's profile as it is at that moment.
  Nothing is copied when the task is made, so a bot that is given
  another model takes its tasks along, which is what "the bot's
  default" means to a person. A model of the task's own is checked
  against the model list when it is saved and again before every run.
  When it has gone by then, the run fails with a sentence and no chat:
  running it with the bot's model instead would put an answer of
  another model under a task whose owner chose one (for its price, its
  speed or what it may see), and nobody reads a log to find out. As a
  failure it switches the task off after three, like a prompt that
  cannot work.
- The last 50 runs of a schedule are kept in the same file, in the
  schedule's entry: when, how long, how it went, the model, the chat.
  They are a list of the schedule's own and not read from the chats,
  because the chats go (retention, the person) and a run that made no
  chat (skipped, a model that is gone) is the one worth finding. They
  are not in the list answers, which every client polls, but on a
  route of their own. Whether a run's chat still exists is looked up
  when the history is asked for, so no client links to a 404.

## Pictures

The bots make pictures with `generate_image`. As with chat requests the
bot writes the request and the proxy decides what it may be, only more
so, because a picture costs a hundred times a chat turn:

- The proxy has a route of its own, `POST /images/generate`, that takes
  a prompt and a shape. It builds the upstream request from those two
  and nothing else. The model is the server's setting; there is no
  field for a count, a size or an address to fill in. The image model
  is not in `models.json`, so it cannot be asked through the chat
  route either.
- Only a picture that comes back inline is taken. It is decoded and
  encoded again in Go (as with avatars), so what reaches the bot's
  home and later a browser is pixels this program produced. An address
  is never fetched and never passed on.
- One request at a time, a timeout, a bound on the answer, a cap on
  pictures per day and the day's money cap. A picture is counted
  before it is asked for and given back when none was made.
- The extension, which runs as the bot, writes the file into the bot's
  directory: the home's one writer is still the agent side. The model
  gets text; the clients get the file's path in `details.images`.
- The bot's `images` switch decides whether it is offered the tool, not
  whether the route answers: every process in the agent container can
  reach the proxy. The caps are therefore global, and they are the
  wall.
- A profile picture from a prompt is the same path, called by the API
  for the owner, with a preview that is stored only when taken.

## Deep research

`/deepresearch` is a prompt template plus code in the extension. The
steps are told to the model; what has to hold whatever the model does
is not left to it:

- a cap on web calls per run, after which the tools answer "Source
  limit reached: write the report now.";
- the work is shown while it is done: a run writes its first words
  after minutes, so the clients keep the list of steps open until the
  answer is complete, with the text of the notes in it, and count the
  characters of the report while the model writes that;
- pages cut to 12,000 characters by default, so that many of them fit
  the context of a local model;
- notes go through one tool, `research_note(text)`, which files them
  under the page they belong to; the model never has to append to a
  file;
- the report is refused until pages were read: three when the user
  named no depth, the `--depth N` they asked for otherwise, and never
  more than half the cap (the other half is searches). In a real run
  a model searched once, fetched nothing and wrote a report that
  cited "[1, 3, 4]". Now the `write` answers "You have read 0 pages.
  Read at least 3 before the report: …", and the last web calls are
  kept for pages (a search that would leave too few is refused,
  uncounted). Two ways out, both honest: a budget spent on pages
  that failed, and three refusals in a row (a model that will not
  read is not made to by a fourth, and it would otherwise write the
  same long report for ever). The report then says "Only N sources
  could be read.";
- the report's list of sources is the pages that were really fetched,
  written by the extension, always: a list the model made up is
  replaced, a missing one is added, and a page that could not be
  fetched is not on it;
- after each note the tool counts for the model: the numbered
  sub-questions of its plan against the pages it has notes on. Which
  note answers which sub-question the code cannot know, so it says
  only what it does know ("at least 2 sub-questions have no note
  yet"). Small models stopped after two or three pages with most of
  the budget left;
- a run that wants to end without a report is sent back to write it,
  or to read first.

## What was typed, not what pi made of it

pi expands a prompt template before the text enters the chat, and
keeps only the expansion. A client that watched the message being sent
shows `/nutrition`; after a reload the history showed the template's
paragraph. `sessions.Lean`, which every message passes on its way to a
client (history, live events, fork, export, shares), finds the way
back: a user message that is exactly a template's body with something
in the placeholders' place becomes `/<name> <arguments>` again. Only
an exact structural match counts, read against the templates as they
are now: a wrong guess would put words in the person's mouth, a missed
one only leaves the text as pi wrote it. Storing what was typed beside
the session would be exact, but it would be a second record of the
chat that forks, restores and pi's own compaction would all have to
keep in step.

## The browser

A bot with the `browser` switch gets a headless Chromium. Three
decisions shape it.

**Its own pod.** A browser renders whatever a page sends, and a page
that breaks out of it owns the container. In the agent container that
would be no worse than the bot's bash; but there the browser could also
reach the server's loopback (the model proxy) as a web page, and its
cookies and saved sessions would lie in reach of every bot. So the
daemon (`assistants-browserd`, `docs/browserd.md`) runs in a pod with
nothing in it: no home, no config, no keys but its own token, its own
NetworkPolicy, Chromium's sandbox on.

**A Chromium per bot, a context per chat.** In that pod every bot has
a browser process of its own, started on its first use, stopped five
minutes after its last chat context went and at once when the bot is
deleted; inside it every chat has its own BrowserContext. A page that
takes over or crashes a browser process finds one bot's pages there,
not everybody's, and the daemon can give memory back by stopping the
browser nobody is using. Memory is what bounds it: the pod has one
limit (2 GiB), so the daemon caps the live browsers (4), the contexts
per browser (3) and the pages over all (8), stops the browser that was
idle the longest when another bot needs the place, never one with a
call in flight or an unanswered confirmation, and otherwise tells the
newcomer's model to try again in a minute. The figures and what
one-process-per-bot does not give (all browsers are one uid in one
container; distinct uids would need privileges the pod does not have
and is not given) are in `docs/browserd.md`. Browser state stays per
chat and is forgotten with it: a bot does not carry a sign-in from one
chat to the next.

**The server in between.** The bot's tool does not talk to the daemon.
It posts to `/tools/browser` on the server's loopback listener (the one
of the model proxy, behind the same guard against requests a web page
made), and the server (`internal/browse`) calls the daemon with a token
only the server container has. That is where everything that must not
be left to a model is decided: whether this bot has a browser at all,
what its submit policy is, which chat's browser session a call belongs
to, whether the person said yes, where a download is written, and what
is typed into a password field. The tool's arguments pass through as
the model wrote them, minus the ones that are the server's to set
(`policy`, `fill_secret` and its `value`).

A call says which chat it is from with a **ticket**: 32 random hex
characters the server makes per chat and gives to that chat's pi in its
environment. It is not a secret of the server, only a name that is hard
to guess, and it is worth what the chat's bot is allowed. Each bot runs
under its own account in the agent container, so a bot's bash cannot
read another bot's ticket from `/proc`; and the server asks the kernel
which user holds the connection a ticket comes over (IPv4 or IPv6), and
refuses one that comes from another bot's user. A caller the kernel
cannot name, a ticket whose user the runner has not reported yet, and
a server that does not know whether the bots have users are all refused
too: the check fails closed. With `ASSISTANTS_BOT_USERS=off` there is
only one user, so the ticket is all there is to check. Two chats of one
bot are one user: between them the ticket is a name again, worth that
same bot's browser session and policy, and no token, no password, and
never a yes.

The network cannot keep the agent container off the daemon's port: it
shares the server's pod and address. The token does. A request without
it gets 401 and nothing else.

**A yes for what is sent.** Reading is free; sending is not. The daemon
holds every request that carries data (a form, a POST, a script's
request with a body) before it leaves and describes it; the server
shows that description to the person as a `browser_confirm` event and
waits for `POST …/confirmations/{id}`. Only a signed-in client can post
it; nothing in the agent container can. No answer by the deadline is a
no, a stopped run or a deleted chat is a no, and a scheduled run, where
nobody is there, gets its no at once. What the confirmation covers is
what the daemon's check of the outgoing requests covers
(`docs/browserd.md`, "What is held"): it is a net for honest mistakes
and for pages that talk a model into something, and it is as good as
that check. It does not cover what a GET can carry in its address
beyond what the daemon holds, and it does not make the content of a
page trustworthy. Page text reaches the model as the browser read it,
marked as what it is: everything in a tool result that comes from the
page (its title, text, labels, dialogs, file names) stands inside the
`<untrusted-content>` wrapper the bots know from `web_fetch`, and the
daemon's own sentences stand outside it. That is a label a model is
told to respect, not a barrier.

**Files** come back through the runner like every write to the home:
downloads to `browser/downloads/`, screenshots to
`browser/screenshots/`, with names made safe on the server, never
executable, bounded in size. The text of a PDF or document is extracted
in the agent container (the runner's `convert`), where a hostile file
meets a parser that has no secrets; it comes back wrapped as untrusted
content with the sentence that tells the model to answer from it.

### The vault

Saved logins live in `<config>/vault/vault.enc`: AES-256-GCM, the key
derived with PBKDF2 from `ASSISTANTS_VAULT_KEY`, in a directory only
the server's account can enter. Without the variable the server
generates a key into `<config>/state/vault.key` (0600). That is said
at every start and in [configuration.md](configuration.md), because it
is weaker in one plain way:
whoever copies the volume has both. Against the bots the two setups are
the same; the agent container can read neither file.

A password has one way out of the server: the daemon's `fill_secret`,
which types it into a field of a page whose origin is exactly one the
entry lists, after the person allowed that entry in that chat. The
server finds the fields itself (the model may point at the password
field, nothing more), so a model cannot have the password typed into a
search box, and a look-alike host does not match. The reply to the
model is "Filled the saved login for …". Every result that goes back to
the bot, and every confirmation event, is searched for the passwords of
that bot's entries and they are cut out, in case a page echoes one.
After a login the chat's submit policy is `ask` whatever the bot's
says, with one exception: the sign-in request itself, to the same
origin and with the password field masked, is covered by the yes the
person just gave.

What this does not do: it does not stop a site from showing the
password back in a form the cut does not recognise (transformed or
split), and it does not protect the session the login creates: the
signed-in browser belongs to the chat, and what the bot does there
after the login is held to the confirmation rule, not prevented.

## Easy enough for a small model

The bots here are often local-class models (gemma4, qwen4). Every tool
they are given follows the same rules, and a feature is not done until
both of them use it right in a live run:

- few tools, plain names, one to three flat arguments;
- one call does a whole step (`generate_image` makes, stores and shows
  the picture; `research_note` finds the file and the heading);
- forgiving input: an unknown `aspect` is a square picture with a note,
  not an error;
- every result ends by saying what to do next, and every error says
  what happened and whether to try again, in words that can be passed
  on to the user as they are;
- whatever can be enforced in code is, instead of asked for in words.

## Public share links

Everything else here is behind the password; a share is not, on
purpose: it is how an answer is shown to somebody who has no account
and should not get one. So that this one open door leads nowhere:

- A share is a snapshot, made when the link is made, stored on the
  config volume (`shares/`, files of the server's uid only: the bots
  can neither write nor read them). Looking at a share reads that
  snapshot and nothing else: no session file, no file of the agent's
  home, no running pi.
- The snapshot is built by an allowlist (`internal/shares`): the text
  of user messages, with the attachment note cut off, and the text
  blocks of assistant messages, with the model's display name.
  Thinking, tool calls and their results, compaction summaries, the
  system prompt, memory and persona have no way into it. Pictures are
  copied only when asked for, only if their bytes are a PNG, JPEG, GIF
  or WebP, and are served under numbers, not names. The ids of the bot
  and the chat are cut out of the text, and the public data has no ids
  at all.
- The id is 128 random bits and the only secret. The pages tell search
  engines to stay away, send no referrer, are not cached, set no
  cookie, and the page's policy allows it its own script, style and
  data and nothing else. The three routes are registered one by one,
  outside the authenticated mux; they are rate limited per source.
- A share can expire (checked on every read; a sweep removes the
  files) and can be revoked. `ASSISTANTS_SHARES=off` removes the door.
- What it cannot protect: whoever has the link has the text. The user
  chooses what to share; the server only makes sure it is no more than
  that.

## Bots and memory

- A profile is `bots/<uuid>/bot.json` on the config volume. Ids never
  change, because sessions record their directory. Deleting moves a bot
  or a chat to a trash directory.
- Memory is Markdown in the bot's own directory: `MEMORY.md`, an index
  shown to the bot before every run, and `memory/*.md`, which it opens
  when a question may touch them. People edit the same files through
  the API; a save says which version it is based on, so it cannot
  silently undo what the bot wrote meanwhile.
- A bot cannot open another bot's notes: they are another user's
  files. The `bots` skill still reads them on request, through the
  server: the `assistants bots` command in a bot's shell posts to
  `/tools/bots` on the loopback listener with its chat's ticket, the
  server checks that the calling bot's profile has the skill (the
  owner's switch) and reads the other bot's memory or chats itself.
  Read only, and what it returns is marked as untrusted.

## One list for three clients

Three things are the same in the web UI, the terminal client and the
Android app, and each has one source that tests hold the clients to.

**Slash commands** (`testdata/commands.json`, `docs/commands.md`).
Every client keeps its own table, in its own language, and a test
compares it with the file; a command that one client lacks says so in
the file (`clients`) instead of being forgotten. The clients run these
commands themselves and never send them to the bot: a model must not
decide what "/logout" means. A command the server cannot serve is
listed with the reason, because a command that is silently missing
looks like a typo.

**Themes** (`testdata/themes.json`). A theme is sixteen named colours
(roles), not a stylesheet: the web UI sets CSS custom properties from
them, the terminal client makes its styles and paints the screen, the
Android app makes a Material colour scheme. The contrast test runs on
the file, so a theme that cannot be read fails in all three at once.
Light and Dark are in the file too, but each client keeps the look it
had for them. The choice follows the account in the browser and on the
phone, and stays in `config.toml` in the terminal: there the default is
the terminal's own colours, which the account knows nothing about.

**Where a model is hosted.** The server makes the words (`host`,
`hosted`, `hosted_short` on a model) in one table, and the clients
show them. A third host, a Mac in the room, is then one line on the
server. The clients keep a two-entry table of their own only for a
server that is too old to say.

**A bot's name and role.** One rule everywhere: name first, role
second ("Dr. Lagos · Nutritionist"), so that a line that is cut keeps
the name. The server sends `bot_role` beside every `bot_name`, so no
list needs a second request to show it.

## Deviations from the first plan

- Bot profiles and avatars live on the config volume, not in the home.
- Avatars are re-encoded in Go, not with ImageMagick.
- One image with two commands instead of two images.
- The password travels in `X-Assistants-Token` as well as in
  `Authorization: Bearer`, so that a reverse proxy can use the latter.
- The command list comes per bot from the files and per chat from pi.
- Images are not inline in history: clients load attachments by id.
- `/new` and `/clear` are done by the clients, not by an RPC call.
- A temporary chat is a session file on a memory-only volume, not
  `pi --no-session` (see Temporary chats).

## Not built

Avatar galleries, a shared directory between bots, OCR of scans, push
notifications, MCP, semantic search, a context meter. Schedules that
write into an existing chat, bots that make their own schedules,
editing a picture, a local image model.
Regenerating an answer in place: asking again is a branch.
