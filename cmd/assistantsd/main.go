// assistantsd is the server: the API and web UI for the clients, the
// LLM proxy for the agent container, and the manager of the bots'
// chats. It holds the secrets (API keys, the password); the bots run in
// the other container and reach it only through the proxy and the
// runner socket. The wiring is in internal/daemon.
package main

import (
	"log"
	"os"

	"git.buetow.org/assistants/internal/daemon"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 {
		if err := daemon.DeviceCommand(os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := daemon.Run(); err != nil {
		log.Fatalf("assistantsd: %v", err)
	}
}
