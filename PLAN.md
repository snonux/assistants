# assistants: personal LLM bots with a web UI, an Android app and a terminal client

## Context

The app is called **assistants**, because it hosts several bots. The binaries are
`assistantsd` (server) and `assistants` (terminal client), the Helm chart is
`assistants`, and the Flutter app is `assistants-android`. "ultran" will be one of the
bots you create, not the product name. Work happens in the empty repo
`/home/paul/git/assistants` (no commits yet). The first step is to write this plan
there as `PLAN.md`, with no commit until you ask for one.

Goal: a personal, general-purpose knowledge and chat assistant (not a coding tool),
running as a container on f3s k3s like `../webterm`.
- Several **bots**. Each has a name, avatars, a persona, an LLM backend (OpenRouter
  or Ollama Cloud), chat history and memory. A bot can read another bot's chats and
  memory when you ask.
- Bots run on the pi tool set (read, bash, edit, write, grep, find, ls) plus web
  search. They have a file system and Markdown memory, accept attachments (text,
  images, PDFs), and support skills and slash commands.
- Three clients use one API: a web UI, a Flutter Android app (structured like
  `webterm-android`) and a Go terminal app.

Decisions (your answers): a Go server driving `pi --mode rpc`; Ollama Cloud
`web_search`/`web_fetch` plus OpenRouter `:online` for search; a single user on f3s
behind Traefik basic auth; memory as Markdown files. A Fable 5.2 review of the first
draft fed into this version: the two-container split, a read-only pi config, the
pirpc details, the phase 0 spike and the security tests.

## Architecture: two containers in one pod

The bots run arbitrary bash and read untrusted web pages, so the **agent container
is treated as hostile**. Anything secret or authoritative lives in the other
container, under a different uid. One container with two uids would need
CAP_SETUID, and with one shared uid the agent could read `/proc/<pid>/environ` and
every file.

```
 web UI ───┐                    ┌─ pod ─────────────────────────────────────────────┐
 Android ──├─ HTTPS, Traefik ──▶│ [assistantsd] uid 1001, Secret: API keys, token   │
 assistants┘  basic auth +      │   REST+WS API (bearer/cookie auth), web UI embed  │
  (Go TUI)    app token         │   bots/chats manager, JSONL session reader        │
                                │   llmproxy :8081 (allowlisted paths, daily cap)   │
                                │   config vol (rw): pi agent dir, skills, prompts  │
                                │        │ unix socket (shared emptyDir)            │
                                │ [agent] uid 1000, no secrets                      │
                                │   assistants-runner: spawns `pi --mode rpc` per   │
                                │   chat, pipes stdio to assistantsd                │
                                │   home PVC (rw): ~/bots/<id>/…, uploads           │
                                │   config vol (ro): extensions, models.json, skills│
                                └───────────────────────────────────────────────────┘
```

- **Keys:** only `assistantsd` mounts the Secret. pi's `models.json` points
  providers at `http://127.0.0.1:8081/{openrouter,ollama}` with a dummy literal
  apiKey, never `$ENV` or `!command`. The proxy adds the real header and allows only
  `POST …/chat/completions`, `GET /models`, `/models/user` and Ollama
  `web_search`/`web_fetch`. It enforces a daily request and token cap. Set a spend
  limit on the OpenRouter key as well.
- **API auth:** `assistantsd` does its own authentication even behind Traefik.
  Native clients send `Authorization: Bearer`, the browser gets a cookie from a
  login endpoint, and requests without either get a 401. This matters because
  agent bash shares the pod network and can reach the port. Every mutating route
  and the WS check `Origin`, as a CSRF guard.
- **Read-only pi config:** `--agent-dir` points at the read-only config mount, and
  pi always runs with `--no-approve`, `PI_OFFLINE=1` and explicit `--skill`,
  `--prompt-template` and `-e` paths. The persona and memory index are injected by
  our extension, not by an `AGENTS.md` in the bot's cwd, so a bot cannot
  reprogram itself. You edit skills, prompts and bot profiles through the API and
  clients.
- **Network:** a mandatory NetworkPolicy blocks RFC1918 addresses and the k8s API,
  so `web_fetch` and curl cannot reach the f3s LAN.

## Repo layout (webterm conventions)

| Path | What |
|------|------|
| `cmd/assistantsd/`, `cmd/assistants-runner/`, `cmd/assistants/` | Thin mains: server, the runner in the agent container, terminal client (Bubble Tea TUI, `assistants ask "…"` one-shot, `assistants bots …`). |
| `internal/pirpc/` | pi RPC client. Splits frames on LF only (no default `bufio.Scanner`: base64 images exceed 64 KB). Typed commands and events. A run is done at `agent_settled`, not `agent_end`; disposition `handled` means no run started. Mid-run prompts carry `streamingBehavior`. Shutdown closes stdin, waits, then kills. Extension UI requests go to clients and auto-cancel when no client is attached. |
| `internal/runner/` | Socket protocol between assistantsd and the runner: spawn with allowlisted args, stdio streaming, exit status. |
| `internal/sessions/` | Go reader for pi session JSONL (`docs/session-format.md`, active branch). Serves chat lists, history, search and cross-bot reads without a live pi. |
| `internal/bots/` | Profiles, avatars (validated and re-encoded with ImageMagick, size cap), per-bot dirs. Bot ids are immutable uuids, because sessions record their cwd. Deleting a bot moves it to `~/trash/`. |
| `internal/chats/` | Live chats: at most about 5 pi processes, LRU eviction that never touches a running chat, fan-out to many WS clients, ring buffer for the in-flight run only. Settled history comes from JSONL. |
| `internal/api/`, `internal/auth/`, `internal/uploads/`, `internal/llmproxy/` | Handlers and WS. Token and cookie auth plus Origin. Uploads: images become `images[]`, text, PDF and docx become files referenced by path (pdftotext, pandoc). `httputil.ReverseProxy` with allowlist and caps. |
| `internal/client/` | Go API client, used by `assistants` and the e2e tests. |
| `web/` | Embedded UI (vanilla TS): bot home screen with avatars, chats per bot, streaming markdown (sanitised), tool-call cards, attachments (drag, paste, camera), `/` autocomplete, model picker, bot editor, file browser. Agent files are served with `Content-Disposition: attachment`, `nosniff` and a strict CSP. |
| `assistants-android/` | Flutter app laid out like `webterm-android` (Riverpod, secure storage, fake-server tests). Bot picker and editor, share intent, voice input. |
| `agent/` | Baked config: the `assistants` extension (persona and MEMORY.md injection in `before_agent_start` with a size cap, `web_search` and `web_fetch` through the proxy, untrusted-content wrapping), `models.json` (Ollama Cloud as an `openai-completions` custom provider with vision flags, OpenRouter through the proxy), default skills, and prompts (`/remember`, `/memory`, `/bots`). |
| `image/` | Two images, or one image with two entrypoints: Fedora by digest, node, pinned pi, tools (curl, jq, ripgrep, python3, poppler-utils, pandoc, ImageMagick, git). Skeleton sync as in webterm, keeping user skills on upgrade. |
| `deploy/helm/assistants/` | Built from the webterm chart: two containers, home PVC (`resource-policy: keep`), config volume, Secret, NetworkPolicy, Traefik basic auth. |
| `assets/logo.svg` | Hand-made original SVG logo, readable at 16px on light and dark backgrounds, shown at the top of `README.md` as in webterm. It is also the favicon, the Android launcher icon (via `tool/make_icon.py`) and the default bot avatar. `assets/screenshot.png` comes from `just screenshot`. |
| `e2e/`, `Justfile`, `AGENTS.md`, `README.md`, `CHANGELOG.md` | As in webterm. |

## Bots

- **Profile:** `~/bots/<uuid>/bot.json` holds name, avatar(s), persona, provider and
  model, thinking level, tool, skill and extension toggles, web search on or off,
  and an accent colour. A seeded starter bot comes with every install, and
  "duplicate bot" serves as the template mechanism.
- **Per-bot pi process:** cwd `~/bots/<uuid>`, plus `--session-dir …/sessions`,
  `--model`, `--thinking`, `--tools`/`--exclude-tools`, and `-ns --skill …` for the
  enabled skills. A profile edit applies to new processes, so assistantsd restarts
  idle chats after one. A model change applies to new chats. An existing chat
  keeps its model until you switch it.
- **Memory:** `~/bots/<uuid>/memory/*.md` plus `MEMORY.md`. The extension re-reads
  the index before every run, so `/remember` takes effect at once, even in a
  running chat.
- **Cross-bot access:** all bots share the agent uid, so access is a convention
  rather than enforcement, which is fine for one user who owns all the data. The
  `/bots` skill and the `assistants bots list|memory|search|show` CLI read other
  bots' memory and chats through the JSONL reader. Output comes wrapped as quoted,
  untrusted data, because it is a path for poisoning one bot's memory from another.
  The bot uses it only when you ask ("what did Ada tell me about X?").
- **Chat routes:** each chat is a pi session in its bot's session dir and is named
  with `set_session_name`. There is no separate registry.

## API v1

- Bots: `GET/POST/PATCH/DELETE /api/bots[/id]`, `PUT` and `GET /api/bots/{id}/avatar[/n]` (ETag), `GET/PUT /api/bots/{id}/memory`.
- Chats: `GET/POST/PATCH/DELETE /api/bots/{bot}/chats[/id]`, `GET …/chats/{id}/messages` (from JSONL), `PUT …/chats/{id}/model`.
- Stream: `WS /api/bots/{bot}/chats/{id}/stream?since=<seq>`. The client sends prompt (text and attachment ids), steer, abort, and dialog answers. The server sends seq-tagged pi events. A reconnect gets history from JSONL plus a replay of the in-flight run.
- `POST /api/uploads`. `GET /api/models` with vision flags; an image sent to a text-only model gets a warning. `GET /api/commands` (pi `get_commands`). `GET/PUT /api/skills`, `/api/prompts`. `GET /api/files`. `GET /api/info` (API level).
- Slash commands map one-to-one to RPC: `/new` → `new_session`, `/compact` → `compact`, `/model` → `set_model`. Everything else is a pi prompt template or skill.

## Cut from v1 (later)

Avatar galleries and expressions, `~/shared/`, OCR, ntfy notifications, git
auto-commit (PVC snapshots are enough), scheduled tasks, MCP, semantic search.

## Phases

0. **Spike:** run real `pi --mode rpc` through a throwaway proxy. Record a
   transcript of a text prompt, an image prompt, an extension tool, `get_commands`,
   a dialog request and `:online`. Check that `--agent-dir` can be read-only and
   that `set_model` does not write shared settings. The transcript becomes the
   fake-pi fixture.
1. **Engine:** pirpc, runner, sessions reader, bots, chats, llmproxy, auth, both
   images, `just run` (two containers in a podman pod).
2. **Go client** `assistants`, which doubles as the e2e driver.
3. **Web UI.**
4. **Helm and deploy to f3s** (Secret, NetworkPolicy, PVC).
5. **Attachments, web search, memory, cross-bot access.**
6. **Android app.**
7. **Logo, screenshot, README.**

## Verification

- `just test`: Go unit tests (pirpc against the recorded fixture, framing of large
  images, settle and handled semantics, JSONL reader, chats LRU and fan-out,
  proxy allowlist and caps, auth), web headless-Chrome check (reuse
  `webterm/e2e/devtools.py`), helm lint and render tests.
- `just e2e-local` against the pod with a cheap model:
  - Create a bot, chat, `web_search`, and image description.
  - `/remember`, then recall in a new chat and in a running chat.
  - Cross-bot recall.
  - Two clients on one chat both get the stream.
  - Disconnect mid-run and resume.
  - Kill pi mid-run: the client gets an error event and the chat resumes.
- Security e2e:
  - Agent bash `curl 127.0.0.1:<api>/api/bots` returns 401.
  - A proxy path outside the allowlist is refused.
  - A LAN IP is unreachable.
  - A write to the agent config dir fails.
  - `env`, `/proc/*/environ` and the session JSONL contain no key.
  - A planted-instruction page fetched by `web_fetch` does not cause a memory write.
- Upgrade: skeleton sync keeps user skills. `just android-test` and `android-e2e`.
  After the deploy, run the e2e against the f3s ingress.
