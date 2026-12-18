# Changelog

## 0.1.1

First release.

- Server (`assistantsd`): bots with profile, avatar and memory; chats as
  pi sessions; one websocket stream per chat that several clients share
  and resume; attachments (images inline, documents converted to text);
  an LLM proxy that holds the API keys and a daily budget.
- Two-container pod with the bots in a container that has no secrets,
  a read-only configuration and a fenced network. Helm chart.
- Web UI, terminal client (`assistants`, with a TUI and a pipe-friendly
  `ask`), Android app.
- Skills and prompts: `/remember`, `/memory`, `/bots`, `/nutrition`,
  `/research`.
- Simulated Mac Studio models (`mac-studio-sim/…`).
