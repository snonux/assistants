package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/snonux/assistants/internal/client"
)

// memoryName turns what the user typed into a memory file name:
// "MEMORY.md" stays, "recipes" becomes "memory/recipes.md".
func memoryName(arg string) string {
	arg = strings.TrimPrefix(strings.TrimSpace(arg), "./")
	if arg == "" || arg == "MEMORY.md" {
		return "MEMORY.md"
	}
	arg = strings.TrimPrefix(arg, "memory/")
	if !strings.HasSuffix(arg, ".md") {
		arg += ".md"
	}
	return "memory/" + arg
}

// runMemory implements `assistants memory <bot> [file] [--edit]`, and
// `--new <topic>` and `--rm <topic>`, which keep the index in step with
// the topic files as the web UI's memory page does.
func runMemory(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	edit := fs.Bool("edit", false, "open the file in $EDITOR and save the result")
	newTopic := fs.String("new", "", "create this topic file and its line in the index")
	about := fs.String("about", "", "with --new: the index line's text (what is in the file)")
	rm := fs.String("rm", "", "delete this topic file and its line in the index")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(words) < 1 || len(words) > 2 || ((*newTopic != "" || *rm != "") && (len(words) != 1 || *edit)) || (*newTopic != "" && *rm != "") {
		return usagef("usage: assistants memory <bot> [file] [--edit] | --new <topic> [--about text] | --rm <topic>")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	bot, err := c.Bot(words[0])
	if err != nil {
		return err
	}
	switch {
	case *newTopic != "":
		return newMemoryTopic(c, bot.ID, *newTopic, *about, stdout)
	case *rm != "":
		return removeMemoryTopic(c, bot.ID, *rm, stdout)
	}
	files, err := c.Memory(bot.ID)
	if err != nil {
		return err
	}
	if *edit {
		return editMemory(c, bot.ID, memoryName(strings.Join(words[1:], "")), files, stdout)
	}
	if len(words) == 1 {
		for _, w := range client.MemoryWarnings(files, bot.Name) {
			fmt.Fprintln(stderr, client.Printable(w))
		}
	}
	return printMemoryFiles(files, words[1:], bot.Name, stdout)
}

// topicOf turns "family", "family.md" or "memory/family.md" into
// "family", and refuses what cannot be a topic file.
func topicOf(arg string) (string, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(arg)), "memory/"), ".md")
	if !client.ValidTopic(name) {
		return "", usagef("Use letters, digits and dashes.")
	}
	return name, nil
}

// newMemoryTopic creates a topic file and its line in the index. Both
// writes carry their precondition: the file must not exist yet, and
// the line is added to the index as it is now, which the bot may have
// written to a moment ago.
func newMemoryTopic(c *client.Client, botID, arg, about string, out io.Writer) error {
	name, err := topicOf(arg)
	if err != nil {
		return err
	}
	if _, err := c.PutMemoryIf(botID, "memory/"+name+".md", "# "+name+"\n\n", client.NewMemoryFile); err != nil {
		if client.IsConflict(err) {
			return fmt.Errorf("there is a file %s.md already", name)
		}
		return err
	}
	line := client.IndexLine(name, strings.TrimSpace(about))
	if err := c.UpdateIndex(botID, func(index string) string { return client.WithIndexLine(index, line) }); err != nil {
		return fmt.Errorf("memory/%s.md was created, but its line is not in the index: %w", name, err)
	}
	fmt.Fprintf(out, "created memory/%s.md and its line in the index\n", name)
	return nil
}

// removeMemoryTopic deletes a topic file (the server deletes a file
// that is written empty) and the index lines that link to it.
func removeMemoryTopic(c *client.Client, botID, arg string, out io.Writer) error {
	name, err := topicOf(arg)
	if err != nil {
		return err
	}
	files, err := c.Memory(botID)
	if err != nil {
		return err
	}
	file := "memory/" + name + ".md"
	if !slices.ContainsFunc(files, func(f client.MemoryFile) bool { return f.Name == file }) {
		return fmt.Errorf("there is no memory file %s", file)
	}
	if err := c.PutMemory(botID, file, ""); err != nil {
		return err
	}
	if err := c.UpdateIndex(botID, func(index string) string { return client.WithoutIndexLine(index, name+".md") }); err != nil {
		return fmt.Errorf("the file is deleted, but its line is still in the index: %w", err)
	}
	fmt.Fprintf(out, "deleted %s and its line in the index\n", file)
	return nil
}

// printMemoryFiles prints one file as it is, or all of them with
// headers.
func printMemoryFiles(files []client.MemoryFile, which []string, bot string, out io.Writer) error {
	if len(which) == 1 {
		name := memoryName(which[0])
		for _, f := range files {
			if f.Name == name {
				_, err := io.WriteString(out, client.Printable(f.Content))
				return err
			}
		}
		return fmt.Errorf("%s has no memory file %s", bot, name)
	}
	for _, f := range files {
		fmt.Fprintf(out, "=== %s ===\n%s\n\n", client.Printable(f.Name), client.Printable(strings.TrimSpace(f.Content)))
	}
	return nil
}

// editMemory runs $EDITOR on a copy of the file and uploads the result
// when it changed. A new topic file starts empty.
func editMemory(c *client.Client, botID, name string, files []client.MemoryFile, out io.Writer) error {
	old, version := "", client.NewMemoryFile // a file not in the list is new
	for _, f := range files {
		if f.Name == name {
			old, version = f.Content, f.Version
		}
	}
	tmp, err := os.CreateTemp("", "assistants-memory-*.md")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, _ = tmp.WriteString(old)
	tmp.Close()
	if err := runEditorOn(tmp.Name()); err != nil {
		return err
	}
	data, err := os.ReadFile(tmp.Name())
	if err != nil {
		return err
	}
	if string(data) == old {
		fmt.Fprintln(out, "no changes")
		return nil
	}
	// The bot writes these files too. The save names the version that
	// was edited, so the server refuses it when the bot changed the file
	// meanwhile; the edit is then kept in a file instead of being lost.
	if _, err := c.PutMemoryIf(botID, name, string(data), version); err != nil {
		if client.IsConflict(err) {
			return keepConflictingEdit(name, data)
		}
		return err
	}
	fmt.Fprintln(out, "saved", name)
	return nil
}

// keepConflictingEdit saves the user's text next to the temp files and
// says so: the bot changed the file while it was open, and overwriting
// would lose the bot's text.
func keepConflictingEdit(name string, data []byte) error {
	f, err := os.CreateTemp("", "assistants-memory-conflict-*.md")
	if err != nil {
		return fmt.Errorf("%s changed while you edited it, and your text could not be saved: %w", name, err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return fmt.Errorf("the bot changed %s while you edited it, so nothing was saved; your text is in %s (run the command again and merge)", name, f.Name())
}

// runEditorOn runs $EDITOR (default vi) on a file with the terminal.
func runEditorOn(file string) error {
	editor := strings.Fields(os.Getenv("EDITOR"))
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	cmd := exec.Command(editor[0], append(editor[1:], file)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor: %w", err)
	}
	return nil
}
