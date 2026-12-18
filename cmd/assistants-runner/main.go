// assistants-runner runs in the agent container. It starts pi processes
// and changes files in the agent's home when assistantsd asks over the
// shared unix socket. See package runner.
package main

import (
	"log"
	"net"
	"os"

	"github.com/snonux/assistants/internal/runner"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(0)
	s := &runner.Server{
		Home:    env("ASSISTANTS_HOME", "/home/agent"),
		Config:  env("ASSISTANTS_CONFIG", "/config"),
		Scratch: env("ASSISTANTS_SCRATCH", "/tmp/assistants"),
		PiBin:   env("ASSISTANTS_PI", "pi"),
		Proxy:   env("ASSISTANTS_PROXY", "http://127.0.0.1:8081"),
	}
	socket := env("ASSISTANTS_RUNNER_SOCKET", "/run/assistants/runner.sock")
	// Scratch directories of processes that died with the last runner.
	_ = os.RemoveAll(s.Scratch)
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatalf("runner: %v", err)
	}
	// The server connects as another uid. The socket's directory is a
	// volume only this pod's two containers mount, and what the socket
	// offers (running pi as the agent) is nothing a process in the
	// agent container could not do already.
	if err := os.Chmod(socket, 0o666); err != nil {
		log.Fatalf("runner: %v", err)
	}
	log.Printf("runner: listening on %s, home %s", socket, s.Home)
	log.Fatal(s.Serve(l))
}
