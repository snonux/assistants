package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/snonux/assistants/internal/client"
)

// runModels is `assistants models`: the models a bot or a task can be
// given, one a line: the id (what --model takes), the name, where the
// model is hosted, and what it can do. A model the server has no key
// for is listed with the reason, as in every other list of them.
func runModels(args []string, stdout io.Writer) error {
	if len(args) > 0 {
		return usagef("usage: assistants models")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	models, err := c.Models()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tHOSTED\tCAN")
	for _, m := range models {
		fmt.Fprintln(w, modelRow(m))
	}
	return w.Flush()
}

// modelRow is one model's line. What the server sent is made
// printable: a model's name is its administrator's text, not ours.
func modelRow(m client.Model) string {
	can := m.Flags()
	if !m.Available {
		can += "; unavailable: " + first(oneLine(client.Printable(m.Reason)), "the server has no key for its provider")
	}
	return oneLine(client.Printable(m.ID)) + "\t" + oneLine(client.Printable(m.Name)) + "\t" + first(oneLine(m.Where()), "-") + "\t" + can
}
