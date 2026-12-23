package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// groupTurn is a little more than the longest turn the server allows:
// 30 seconds for each of at most 8 bots.
const groupTurn = 250 * time.Second

func runGroup(args []string, out, progress io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "usage: assistants group [message…]")
		return nil
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		room, err := c.GroupChat()
		if err != nil {
			return err
		}
		groupHistory(out, room)
		return nil
	}
	id := bots.NewID()
	if err := c.SendGroupChat(id, strings.Join(args, " ")); err != nil {
		return err
	}
	activity := terminalActivity(progress, false)
	if activity == nil {
		fmt.Fprintln(progress, "Waiting for the bots…")
	}
	return groupReplies(c, id, out, activity)
}

func groupHistory(out io.Writer, room *client.GroupChat) {
	var handles []string
	for _, p := range room.Participants {
		handles = append(handles, "@"+client.Printable(p.Handle))
	}
	if len(handles) > 0 {
		fmt.Fprintln(out, "Participants:", strings.Join(handles, ", "))
	}
	for _, m := range room.Messages {
		printGroupMessage(out, m)
	}
	for _, note := range []string{room.Off, room.Error} {
		if note != "" {
			fmt.Fprintln(out, client.Printable(note))
		}
	}
	if room.Running {
		fmt.Fprintln(out, "Waiting for the bots…")
	}
}

func groupReplies(c *client.Client, id string, out io.Writer, activity *activityLine) error {
	const waiting = "Waiting for the bots…"
	activity.show(waiting)
	defer activity.clear()
	deadline := time.Now().Add(groupTurn)
	seen := map[string]bool{}
	for time.Now().Before(deadline) {
		room, err := c.GroupChat()
		if err != nil {
			return err
		}
		mine, later := false, false
		for _, m := range room.Messages {
			if m.BotID == "" {
				if mine {
					later = true
					break
				}
				mine = m.ID == id
			} else if mine && !seen[m.ID] {
				activity.clear()
				printGroupMessage(out, m)
				seen[m.ID] = true
			}
		}
		if later || !room.Running {
			if !later && room.Error != "" {
				return errors.New(client.Printable(room.Error))
			}
			return nil
		}
		activity.show(waiting)
		time.Sleep(time.Second)
	}
	return errors.New("The group is still answering. Run 'assistants group' to see the transcript.")
}

func printGroupMessage(out io.Writer, m client.GroupMessage) {
	fmt.Fprintf(out, "%s: %s\n", oneLine(client.Printable(m.Name)), client.Printable(m.Text))
}
