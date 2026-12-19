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

## Two containers in one pod

A bot runs arbitrary shell commands and reads web pages that may try to
instruct it. So the container the bots run in is treated as hostile,
and everything secret or authoritative lives in the other one, under
another uid. (One container with two uids would need CAP_SETUID; with
one shared uid the bots could read `/proc/<pid>/environ` and every
file.)

- **server** (`assistantsd`, uid 1001): API, web UI, the chats manager,
  the reader of pi's session files, and the model proxy. The only
  container with the Secret.
- **agent** (`assistants-runner`, uid 1000): starts one pi per live chat
  on the server's request and pipes its stdio through a unix socket on a
  shared emptyDir.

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
  memory edits, trash) goes through the runner. The server reads it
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
- Which chats are unread is one read mark per chat on the config
  volume (`state/read.json`), set by the clients. The server does not
  guess who is looking at what.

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
  model the same thing with every restart. For the same reason a
  schedule is never run twice to make up for missed times, and a time
  missed by a day or more is skipped.
- A run is bounded: a timeout stops it (pi's abort), three failures in
  a row switch the schedule off, the day's caps skip it rather than
  fail it, and only so many result chats are kept.
- The scheduler follows a run with `Chat.Wait`, not with a
  subscription. A subscriber is somebody who can answer an extension's
  dialog: with one present, dialogs wait instead of being cancelled,
  and a run nobody watches would hang on the first question.
- Clock times are in one zone, the server's (`ASSISTANTS_TZ`), computed
  day by day with the zone's rules rather than by adding 24 hours.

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
- pages cut to 12,000 characters by default, so that many of them fit
  the context of a local model;
- notes go through one tool, `research_note(text)`, which files them
  under the page they belong to; the model never has to append to a
  file;
- the report is refused until pages were read: three, or half the cap
  when that is less. In a real run a model searched once, fetched
  nothing and wrote a report that cited "[1, 3, 4]". Now the `write`
  answers "You have read 0 pages. Read at least 3 before the report:
  …", and the last web calls are kept for pages (a search that would
  leave too few is refused, uncounted). Two ways out, both honest: a
  budget spent on pages that failed, and three refusals in a row (a
  model that will not read is not made to by a fourth, and it would
  otherwise write the same long report for ever). The report then
  says "Only N sources could be read.";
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
- All bots share the agent uid, so one bot reading another's notes is a
  convention, not a wall: fine for one person who owns all of it. The
  `bots` skill does it on request, and what it returns is marked as
  untrusted.

## Deviations from the first plan

- Bot profiles and avatars live on the config volume, not in the home.
- Avatars are re-encoded in Go, not with ImageMagick.
- One image with two commands instead of two images.
- The password travels in `X-Assistants-Token` as well as in
  `Authorization: Bearer`, so that a reverse proxy can use the latter.
- The command list comes per bot from the files and per chat from pi.
- Images are not inline in history: clients load attachments by id.
- `/new` and `/clear` are done by the clients, not by an RPC call.

## Not built

Avatar galleries, a shared directory between bots, OCR of scans, push
notifications, MCP, semantic search, a context meter. Schedules that
write into an existing chat, bots that make their own schedules,
editing a picture, a local image model.
Regenerating an answer in place: asking again is a branch.
