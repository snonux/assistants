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
  paths, puts the real key in, and enforces a daily cap on requests and
  tokens (reserving an estimate per request in flight, and charging an
  estimate when an answer names no usage, because the bots write the
  requests).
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
  text does not identify it (a prompt template arrives expanded).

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
notifications, scheduled tasks, MCP, semantic search, forking or
regenerating an answer, export, a context meter.
