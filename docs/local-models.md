# Local models on a Mac Studio

**Status: design proposal, not implemented.** The idea, as brainstormed
on 2026-12-20. Nothing here is built yet; this file is the plan to
build from.

Run some bots on local inference on a Mac Studio M5 Max (64 GB unified
memory) beside the cloud providers, and let the server route each
answer: local first, with a fallback chain the bot's owner configures.
The `mac-studio-sim` provider already paces cloud models like that
machine; this is the real thing behind it.

## The constraint

64 GB of unified memory, shared with macOS; a realistic budget for
models is ~48 GB. That is roughly **one big model resident at a time**
(70B q4 ≈ 40 GB) or two mid-size (2× 30B q4 ≈ 18–20 GB). The problem
is not capacity but churn: the bots span several models, and every
switch is an unload plus a 10–60 s load. Model calls are remote today;
on a local provider the first token can be a minute away.

## Shape

Ollama on the Mac Studio is the first choice: the proxy already speaks
the Ollama-style OpenAI API for `ollama.com`, so a `mac-studio`
provider is mostly a new upstream base URL. Ollama does the eviction
itself (`OLLAMA_MAX_LOADED_MODELS`, `OLLAMA_KEEP_ALIVE`, LRU). MLX or
LM Studio are faster on Apple silicon in some benchmarks but are a
second API shape to adapt; revisit if Ollama's throughput disappoints.

The Mac Studio stays a dumb inference box: no keys, no secrets, the
proxy holds everything. It is reachable only from the server container
(the `services` NetworkPolicy blocks egress to private ranges and the
agent container is hostile — a local endpoint must never be reachable
from the agent). It sleeps like a desktop: either it never sleeps on
AC, or "unreachable" becomes a routine state the fallback chain
handles and Gogios reports as degraded.

## Routing: local first, configured fallback

The bot's profile carries the policy; the proxy enforces it. The chain
evaluates at run start (pi reads the profile then anyway):

```
model:    mac-studio/qwen4-32b          ← primary, local-first
fallback:
  loaded: mac-studio/qwen4-14b          ← only if already resident
  cloud:  null                         ← opt-in, see privacy below
```

1. The primary is resident → use it.
2. Not resident → `fallback.loaded` **only if** it is already resident
   (a cached `/api/ps` lookup). The loaded fallback never triggers a
   load; its whole point is avoiding the churn.
3. Otherwise the cloud fallback, if the bot enabled one.
4. Nothing left → wait for the primary to load (with a visible
   "loading" state) or fail with an honest message. Never silently.

A second mode, `wait-then-cloud`, waits up to N seconds for the
primary to load before falling back; some owners want the wait (the
privacy/cost path), some do not.

Fallback happens **before the first token only**. Once streaming has
started and the connection dies, the message fails with a retry
affordance; switching models mid-answer would have two bots answering
in different voices because of a transient.

An explicit in-chat model switch (`/model`) is a statement of intent:
"this model, wait or fail" — the fallback chain belongs to the bot's
default and to scheduled tasks (which already carry per-task models and
inherit the bot's policy verbatim; a task's model changes which local
model, never whether cloud is allowed).

## Privacy: cloud fallback is opt-in per bot

Strict-local is the default; nothing leaves the Studio unless the
bot's owner says otherwise.

- `fallback.cloud` is `null` unless set, and setting it means naming
  the provider/model **and** enabling it — two fields, not a boolean
  with a magic default. Enabling should require naming where the text
  goes.
- The `loaded` fallback needs no gate: it is all inside the Studio.
- Every answer that came via fallback is visibly marked — the chat
  footer already names the model that wrote it ("qwen4-14b via
  fallback: openrouter/…"). The switch enables the fallback;
  disclosure makes it visible.
- The clients only display the policy; the server enforces it. A run
  for a bot with `cloud: null` that would route to OpenRouter is
  refused at the proxy, full stop.

## What the clients grow

This is a new bot-profile field, so per the repo's own pattern it is a
new API level (role was 5, browser 6): older clients drop it without a
word, and `docs/API.md`, all three clients and `testdata/commands.json`
move together.

- **Web/Android bot editor:** the fallback section shows the chain as
  prose ("answers from qwen4-32b@mac-studio; if not loaded,
  qwen4-14b@mac-studio; cloud: off"). Turning cloud on is a deliberate
  act with a one-line consequence.
- **Model picker:** models marked by venue (mac-studio vs cloud) and
  with a state — resident / loading / unloaded / unreachable — from one
  cached `/api/ps` lookup shared by the UI and the router. A
  "switching unloads X" warning on the local models.
- **Terminal:** `bots show` prints the chain; `assistants models`
  (list state, pin, unload) in the style of the `bots` subcommand.
- **Server:** `/api/models` grows a `state`; `/api/info` grows the
  local provider's health (resident model, queue, reachable).

## Cost accounting

Local requests are $0 and do not burn `maxCostUSD`, but still count as
requests toward the daily caps. Cloud fallback counts against
`maxCostUSD` and the caps as today.

## Phases

The LLM proxy dispatches by registered provider prefix. Each upstream
supplies its base URL, allowed routes, optional server-owned key, and
billing policy. A future local provider can use the existing chat
forwarder and request limits with a keyless upstream. Mac Studio
deployment and model residency are deferred.

1. The `mac-studio` provider, Ollama's own eviction, picker states and
   the loading/waiting UX. No new policy code: the router is "use the
   model, show its state".
2. The fallback chain (`loaded` + opt-in `cloud`), the enforcement at
   the proxy, the disclosure marking, the API level and the three
   clients.
3. A model-management admin page (installed models, sizes, RAM used,
   load/unload, pin, keep-alive) only if the simple version actually
   annoys. It is the most work and the least often used; pinning and
   picker states are what would be felt daily.

## Open questions

- When cloud fallback is off and the primary is mid-load: queue the
  message behind the load (answered when it lands, with a visible
  "waiting for model" state and a timeout that surfaces as the
  rejection) or reject immediately? Leaning queue — kinder for chat,
  and the timeout keeps it honest.
- Which models fit the budget and cover the bots' needs: the local
  catalog should stay curated at 2–4 models so churn stays low; the
  catalog is a deployment decision (values), not a feature.
- Concurrency: one generation at a time on the Studio is realistic, a
  few in parallel are not. A small semaphore at the proxy (or Ollama's
  own parallel setting) keeps two chats from thrashing it.
