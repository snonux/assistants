package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/snonux/assistants/internal/client"
)

// runLibrary implements `assistants skills|prompts list|show|edit|rm`:
// the Markdown files that teach the bots (skills, turned on per bot)
// and the slash commands (prompts). The web UI's "Skills and prompts"
// page does the same.
func runLibrary(kind string, args []string, stdout io.Writer) error {
	usage := usagef(fmt.Sprintf("usage: assistants %s list | show <name> | edit <name> | rm <name>", kind))
	if len(args) == 0 || (args[0] == "list") != (len(args) == 1) || len(args) > 2 {
		return usage
	}
	c, err := connect()
	if err != nil {
		return err
	}
	list, err := c.Resources(kind)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		for _, r := range list {
			fmt.Fprintf(stdout, "%-24s %s\n", client.Printable(r.Name), client.Printable(r.Summary()))
		}
		return nil
	case "show":
		r, ok := findResource(list, args[1])
		if !ok {
			return fmt.Errorf("there is no %s named %s", strings.TrimSuffix(kind, "s"), args[1])
		}
		_, err := io.WriteString(stdout, client.Printable(r.Content))
		return err
	case "edit":
		return editResource(c, kind, args[1], list, stdout)
	case "rm":
		if _, ok := findResource(list, args[1]); !ok {
			return fmt.Errorf("there is no %s named %s", strings.TrimSuffix(kind, "s"), args[1])
		}
		if err := c.DeleteResource(kind, args[1]); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "deleted", args[1])
		return nil
	}
	return usage
}

func findResource(list []client.Resource, name string) (client.Resource, bool) {
	for _, r := range list {
		if r.Name == name {
			return r, true
		}
	}
	return client.Resource{}, false
}

// editResource runs $EDITOR on a skill or prompt and saves a change. A
// name that does not exist yet starts empty and is created.
func editResource(c *client.Client, kind, name string, list []client.Resource, stdout io.Writer) error {
	if !client.ValidTopic(name) {
		return usagef("Use letters, digits and dashes.")
	}
	old, _ := findResource(list, name)
	text, err := editText("assistants-"+kind+"-*.md", old.Content)
	if err != nil {
		return err
	}
	if text == old.Content {
		fmt.Fprintln(stdout, "no changes")
		return nil
	}
	if err := c.PutResource(kind, name, text); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "saved", name, "(idle assistants restart to read it)")
	return nil
}
