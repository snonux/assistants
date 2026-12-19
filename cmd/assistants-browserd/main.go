// assistants-browserd is the headless browser of the bots: it runs in
// its own pod, drives one Chromium over a private pipe and offers the
// server a small HTTP API. See package browser and docs/browserd.md.
package main

import (
	"log"

	"github.com/snonux/assistants/internal/browser"
)

func main() {
	log.SetFlags(0)
	if err := browser.Run(); err != nil {
		log.Fatalf("browserd: %v", err)
	}
}
