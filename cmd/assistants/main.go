// assistants is the terminal client: a chat TUI, a one-shot `ask`, and
// `bots` to look into the bots' memory and chats. See package cli.
package main

import (
	"os"

	"github.com/snonux/assistants/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
