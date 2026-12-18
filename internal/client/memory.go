package client

import (
	"fmt"
	"regexp"
	"strings"
)

// The index of a bot's memory, changed the way the web UI changes it
// (web/src/memory.ts and pages.ts).

// MemoryIndex is the file the bot reads before every answer.
const MemoryIndex = "MEMORY.md"

// IndexCap is how much of the index the bot sees: the end of a longer
// one is cut off.
const IndexCap = 16 * 1024

var topicRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidTopic reports whether name (without ".md") can be a topic file.
func ValidTopic(name string) bool { return topicRE.MatchString(name) }

// IndexLine is the index entry of a topic file; short may end in ".md".
func IndexLine(short, about string) string {
	name := strings.TrimSuffix(short, ".md")
	if about == "" {
		about = name
	}
	return "- [" + name + "](memory/" + name + ".md): " + about
}

// WithIndexLine appends a line to the index.
func WithIndexLine(index, line string) string {
	return strings.TrimLeft(strings.TrimRight(index, " \t\r\n")+"\n"+line+"\n", " \t\r\n")
}

// WithoutIndexLine drops the lines that link to one topic file
// ("family.md"). The link target is matched whole: deleting family.md
// must leave the line of extended-family.md alone.
func WithoutIndexLine(index, short string) string {
	target := "(memory/" + short + ")"
	var keep []string
	for _, l := range strings.Split(index, "\n") {
		if !strings.Contains(l, target) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

var indexSplit = regexp.MustCompile(`[\s()\[\]/]+`)

// Listed reports whether the index names a topic file ("family.md") as
// a whole word: extended-family.md in the index does not make family.md
// listed. A file that is not listed is one the bot will not find.
func Listed(index, short string) bool {
	for _, w := range indexSplit.Split(index, -1) {
		if w == short {
			return true
		}
	}
	return false
}

// UpdateIndex applies a change to the index as it is on the server now.
// If the bot writes between the read and the write, the server says so
// (409) and the change is applied to the newer text: a change of one
// line merges by itself. Three more tries, then the conflict is the
// caller's.
func (c *Client) UpdateIndex(botID string, change func(string) string) error {
	for attempt := 0; ; attempt++ {
		files, err := c.Memory(botID)
		if err != nil {
			return err
		}
		before, version := "", NewMemoryFile
		for _, f := range files {
			if f.Name == MemoryIndex {
				before = f.Content
				if f.Version != "" {
					version = f.Version
				}
			}
		}
		after := change(before)
		if after == before {
			return nil
		}
		if _, err = c.PutMemoryIf(botID, MemoryIndex, after, version); err == nil || !IsConflict(err) || attempt >= 3 {
			return err
		}
	}
}

// MemoryWarnings says what is wrong with a bot's memory the way the
// web UI's memory page does: an index over its cap (the end is cut off
// before the bot sees it) and topic files the index does not name (the
// bot will not find them). The first line is always the index's size.
func MemoryWarnings(files []MemoryFile, bot string) []string {
	index := ""
	for _, f := range files {
		if f.Name == MemoryIndex {
			index = f.Content
		}
	}
	size := fmt.Sprintf("The index: %.1f of 16 KB.", float64(len(index))/1024)
	if len(index) > IndexCap {
		size += " Too long: the end is cut off before the bot sees it."
	}
	out := []string{size}
	for _, f := range files {
		short := strings.TrimPrefix(f.Name, "memory/")
		if f.Name != MemoryIndex && !Listed(index, short) {
			out = append(out, fmt.Sprintf("%s is not in the index: %s will not find this file. Add a line for it to the index.", short, bot))
		}
	}
	return out
}
