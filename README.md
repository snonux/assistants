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
commands and reads web pages that may try to instruct it. It holds no
secrets, reaches the models only through the proxy that budgets them,
cannot change its own configuration, and its NetworkPolicy keeps it off
your network. [docs/design.md](docs/design.md) says why, and how each
of those lines is held.

## Try it locally

Needs podman, [just](https://github.com/casey/just), and an API key for
Ollama Cloud (`OLLAMA_API_KEY`) or OpenRouter (`OPENROUTER_API_KEY`) in
your environment.

```sh
just run        # builds the image, starts a pod on http://127.0.0.1:18480
just stop
```

The password of the local pod is printed by `just run`.

## Documentation

**Get started:** [install with Helm](docs/install.md),
[server configuration](docs/configuration.md).

**Use the clients:** [the web UI](docs/web-ui.md), [the terminal
client](docs/terminal.md), the [Android app](assistants-android/README.md).
All three have the same slash commands, themes and way of naming a bot;
they are listed once, in [docs/commands.md](docs/commands.md).

**Understand it:** [the design](docs/design.md) says why it is built
this way, [bots, memory, skills and models](docs/bots.md) describe what
a bot is made of, [the browser daemon](docs/browserd.md) the browser;
the API all three clients use is in [docs/API.md](docs/API.md).
For a secondary server on a Linux VM, see the [plan](docs/vm-plan.md),
[Quadlet installation](docs/quadlet.md) and [trial results](docs/vm-handoff.md).
See [synchronization and activity history](docs/synchronization.md) for optional two-way replication.

**Build and test:** the commands below; agents working here read
[AGENTS.md](AGENTS.md) first.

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

## License

MIT, see [LICENSE](LICENSE). The image installs pi and other software
under their own licenses.
