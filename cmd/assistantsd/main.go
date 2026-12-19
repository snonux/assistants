// assistantsd is the server: the API and web UI for the clients, the
// LLM proxy for the agent container, and the manager of the bots'
// chats. It holds the secrets (API keys, the password); the bots run in
// the other container and reach it only through the proxy and the
// runner socket. The wiring is in internal/daemon.
package main

import (
	"log"

	"github.com/snonux/assistants/internal/daemon"
)

func main() {
	log.SetFlags(0)
	if err := daemon.Run(); err != nil {
		log.Fatalf("assistantsd: %v", err)
	}
}
