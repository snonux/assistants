# Configuration

The server takes its setup from the environment of its container:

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
| `ASSISTANTS_BROWSER_URL` | (none) | where the browser daemon is (`http://host:8090`; it runs in a pod of its own with one Chromium per bot; its caps are measured for the chart's 2Gi memory limit, see [docs/browserd.md](browserd.md)). Without it the server has no browser and says so in `/api/info` |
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
