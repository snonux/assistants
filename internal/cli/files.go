package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/snonux/assistants/internal/client"
)

// runFiles implements `assistants files [path] [-o file]`: a directory
// of the agent's home is listed, a file is written to -o ("-" or no -o
// on a pipe: stdout). The home is everything the bots have written:
// memory, notes, research. Read-only, as in the web UI.
func runFiles(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("files", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "write the file here (- for stdout)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(words) > 1 {
		return usagef("usage: assistants files [path] [-o file]")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	path := strings.Trim(strings.Join(words, ""), "/")
	dir, data, err := c.Browse(path)
	if err != nil {
		return err
	}
	if dir != nil {
		if *out != "" {
			return usagef(path + " is a directory: -o takes a file")
		}
		printDir(dir, stdout)
		return nil
	}
	return writeDownload(data, *out, stdout)
}

// printDir lists directories first, then files by name, as the web UI.
func printDir(dir *client.Dir, stdout io.Writer) {
	entries := dir.Entries
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return entries[i].Name < entries[j].Name
	})
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "Nothing here yet.")
	}
	for _, e := range entries {
		name, size := client.Printable(e.Name), fmt.Sprintf("%d KB", (e.Size+1023)/1024)
		if e.Dir {
			name, size = name+"/", ""
		}
		fmt.Fprintf(stdout, "%8s  %s  %s\n", size, e.Modified.Local().Format("2006-01-02 15:04"), name)
	}
}

// writeDownload saves a file. To a terminal it goes through Printable
// (a bot wrote it; its escape sequences must not drive the terminal);
// into a file or a pipe it goes byte for byte.
func writeDownload(data []byte, out string, stdout io.Writer) error {
	if out != "" && out != "-" {
		if err := os.WriteFile(out, data, 0o600); err != nil {
			return err
		}
		return nil
	}
	if isTTY(stdout) {
		_, err := io.WriteString(stdout, client.Printable(string(data)))
		return err
	}
	_, err := stdout.Write(data)
	return err
}
