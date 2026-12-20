// assistants-runner runs in the agent container. It starts pi processes,
// each under its bot's own Linux user, and changes files in the agent's
// home when assistantsd asks over the shared unix socket. See package
// runner.
package main

import (
	"log"
	"os"
	"strings"

	"git.buetow.org/assistants/internal/runner"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(0)
	// One user per bot unless it is switched off by name. There is no
	// quiet fallback: a runner that cannot switch users refuses to
	// start and says what to change.
	users := !strings.EqualFold(os.Getenv("ASSISTANTS_BOT_USERS"), "off")
	scratch := "/tmp/assistants"
	if users {
		scratch = "/run/assistants-scratch/bots"
	}
	s := &runner.Server{
		Home:    env("ASSISTANTS_HOME", "/home/agent"),
		Config:  env("ASSISTANTS_CONFIG", "/config"),
		Scratch: env("ASSISTANTS_SCRATCH", scratch),
		// The memory-only volume of the temporary chats. Without it (an
		// older pod definition) the directory does not exist and the
		// runner offers none.
		Temp:     env("ASSISTANTS_TEMP", "/run/assistants-temp"),
		PiBin:    env("ASSISTANTS_PI", "pi"),
		Proxy:    env("ASSISTANTS_PROXY", "http://127.0.0.1:8081"),
		BotUsers: users,
	}
	if users {
		// With bot users the socket is a door worth closing: see
		// Server.allowed.
		s.PeerUID = runner.ServerUID
	}
	socket := env("ASSISTANTS_RUNNER_SOCKET", "/run/assistants/runner.sock")
	l, err := s.Listen(socket)
	if err != nil {
		log.Fatalf("runner: %v", err)
	}
	log.Printf("runner: listening on %s, home %s", socket, s.Home)
	log.Fatal(s.Serve(l))
}
