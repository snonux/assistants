package cli

import (
	"fmt"
	"io"

	"git.buetow.org/assistants/internal/client"
)

func syncCommand(cmd string, args []string, in io.Reader, out io.Writer) error {
	c, err := connect()
	if err != nil {
		return err
	}
	if cmd == "timeline" {
		if len(args) > 1 {
			return usagef("assistants timeline [chat-id]")
		}
		chat := ""
		if len(args) == 1 {
			chat = args[0]
		}
		t, err := c.Timeline(chat)
		if err == nil {
			fmt.Fprint(out, t.String())
		}
		return err
	}
	switch {
	case len(args) == 2 && args[0] == "review":
		v, err := c.Review(args[1])
		if err == nil {
			fmt.Fprintf(out, "%s\n\nLocal\n%s\n\nPeer\n%s\n\nDraft for review\n%s\n", client.Printable(v.Key), client.Printable(v.Local), client.Printable(v.Remote), client.Printable(v.Proposal))
		}
		return err
	case len(args) == 3 && args[0] == "resolve":
		switch args[2] {
		case "local", "remote":
			return c.Resolve(args[1], args[2], "")
		case "edit":
			data, err := io.ReadAll(io.LimitReader(in, (256<<10)+1))
			if err != nil {
				return err
			}
			if len(data) > 256<<10 {
				return usagef("resolution exceeds 256 KiB")
			}
			return c.Resolve(args[1], "edit", string(data))
		}
		return usagef("choose local, remote or edit")
	case len(args) == 1 && args[0] == "now":
		if err = c.SyncNow(); err != nil {
			return err
		}
	case len(args) == 0 || len(args) == 1 && args[0] == "status":
	default:
		return usagef("assistants sync [status|now|review ID|resolve ID local|remote|edit]")
	}
	st, err := c.SyncStatus()
	if err == nil {
		fmt.Fprint(out, st.String())
	}
	return err
}
