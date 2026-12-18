package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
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

// runMemory implements `assistants memory <bot> [file] [--edit]`.
func runMemory(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	edit := fs.Bool("edit", false, "open the file in $EDITOR and save the result")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(words) < 1 || len(words) > 2 {
		return usagef("usage: assistants memory <bot> [file] [--edit]")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	bot, err := c.Bot(words[0])
	if err != nil {
		return err
	}
	files, err := c.Memory(bot.ID)
	if err != nil {
		return err
	}
	if *edit {
		return editMemory(c, bot.ID, memoryName(strings.Join(words[1:], "")), files, stdout)
	}
	return printMemoryFiles(files, words[1:], bot.Name, stdout)
}

// printMemoryFiles prints one file as it is, or all of them with
// headers.
func printMemoryFiles(files []client.MemoryFile, which []string, bot string, out io.Writer) error {
	if len(which) == 1 {
		name := memoryName(which[0])
		for _, f := range files {
			if f.Name == name {
				_, err := io.WriteString(out, f.Content)
				return err
			}
		}
		return fmt.Errorf("%s has no memory file %s", bot, name)
	}
	for _, f := range files {
		fmt.Fprintf(out, "=== %s ===\n%s\n\n", f.Name, strings.TrimSpace(f.Content))
	}
	return nil
}

// editMemory runs $EDITOR on a copy of the file and uploads the result
// when it changed. A new topic file starts empty.
func editMemory(c *client.Client, botID, name string, files []client.MemoryFile, out io.Writer) error {
	old := ""
	for _, f := range files {
		if f.Name == name {
			old = f.Content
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
	if err := c.PutMemory(botID, name, string(data)); err != nil {
		return err
	}
	fmt.Fprintln(out, "saved", name)
	return nil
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
