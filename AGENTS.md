# Notes for agents working in this repository

## Layout

- `cmd/assistantsd` (server), `cmd/assistants-runner` (in the agent
  container), `cmd/assistants` (terminal client). Keep `main.go` small;
  code lives in `internal/`.
- `internal/api` HTTP and websocket; `internal/chats` live chats and pi
  processes; `internal/sessions` reads pi's session files;
  `internal/pirpc` pi's RPC protocol; `internal/runner` the socket
  between the containers; `internal/llmproxy` the key-holding proxy;
  `internal/bots`, `internal/uploads`, `internal/auth`, `internal/skeleton`;
  `internal/safefile` every server read of the home; `internal/daemon` the
  server's wiring; `internal/shares` public share links; `internal/speech`
  the read-aloud text rules (shared fixture in `testdata/`).
- `internal/client`, `internal/cli`, `internal/tui`: the terminal client.
- `web/src` TypeScript (no framework, no bundler; `tsc` to `web/dist`),
  `web/static` page and styles, `web/test` node tests.
- `agent/`: what the bots run with: pi settings and extensions, skills,
  prompts. Copied to the config volume by `internal/skeleton`.
- `assistants-android/`: the Flutter app.
- `deploy/helm/assistants`, `tests/chart_test.py`.
- `e2e/`: Go tests behind the `e2e` build tag, and the browser check.
- `docs/`: `API.md` (the clients' contract) and `design.md` (why it is
  built this way). New documents go there, not into the root.

## Rules

- docs/API.md is the contract of three clients. Change the server, the
  document and the clients together.
- The agent container is hostile. Nothing secret may reach it: not in
  its environment, not on a volume it can read, not in an error text.
  Every write to the home goes through the runner; the server only reads
  it (through `os.Root`). The bots must not be able to write to the
  config volume. A change that touches these lines needs
  `just e2e-security`.
- The web UI never builds HTML from strings: `dom.ts` and `md.ts` make
  elements and text nodes. Keep it so.
- Comments say why. Update them with the code. Functions stay under
  about 50 lines.
- No site-specific names, hosts or keys in this repository.

## Checks

`just test` before every commit. `just run && just e2e-local && just
e2e-web` for anything that touches chats, the stream or the web UI
(needs an API key in the environment and talks to a real model).
