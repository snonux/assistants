// The fixture site as a program, for tests that drive a running
// daemon: `go run ./internal/browser/fixture/cmd`. It prints the
// addresses and the value for ASSISTANTS_BROWSER_ALLOW_HOSTS.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/snonux/assistants/internal/browser/fixture"
)

func main() {
	a := flag.String("a", "127.0.0.1:8701", "listen address of site A (reached as 127.0.0.1)")
	b := flag.String("b", "127.0.0.1:8702", "listen address of site B (reached as localhost)")
	internal := flag.String("internal", "127.0.0.1:8703", "listen address of the service no page may reach")
	flag.Parse()
	s, err := fixture.StartOn(*a, *b, *internal)
	if err != nil {
		log.Fatalf("fixture: %v", err)
	}
	fmt.Printf("site A: %s\nsite B: %s\ninternal (must stay unreachable): %s\n", s.A, s.B, s.Internal)
	fmt.Printf("ASSISTANTS_BROWSER_ALLOW_HOSTS=%s\n", strings.Join(s.AllowHosts(), ","))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	s.Stop()
}
