# Synthetic MCP catalog fixture

Start the development pod with `ASSISTANTS_MCP_FIXTURE=1 just run` to enable the built-in fixture. For a directly managed `assistantsd` process, set `ASSISTANTS_MCP_FIXTURE=1` in its environment.

1. Open a bot's settings, enable the `mcp` skill, and save.
2. Start a new chat for that bot.
3. Ask the bot to list the MCP fixture tools and look up `paper` in `lookup_catalog`. The lookup returns the synthetic record **Paper Atlas**.

The fixture implements the JSON responses for `tools/list` and `tools/call` over stateless MCP Streamable HTTP. It runs on a private Unix socket in the server container and requires no MCP credentials. Pi sends the current chat ticket to the daemon's existing tool proxy. The daemon checks the caller and the bot's current `mcp` skill before forwarding a request. The bot profile's `disabled_tools` list can block `mcp_list` and `mcp_call` individually. The fixture has one read-only operation and the proxy marks all results as untrusted content.
