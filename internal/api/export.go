package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// exportChat sends a chat as an HTML or Markdown file to keep, print
// or paste elsewhere. What the tools did is left out unless asked for
// (tools=1); thinking is never in it.
func (s *Server) exportChat(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "md"
	}
	if format != "md" && format != "html" {
		fail(w, http.StatusBadRequest, errors.New("Use md or html as the export format."))
		return
	}
	bot, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	// Also of a temporary chat: the copy goes to the person, who may
	// keep by hand what the server does not.
	sess, err := s.settled(bot.ID, r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	chat := s.exportTranscript(sess, bot, r.URL.Query().Get("tools") == "1")
	contentType := "text/markdown; charset=utf-8"
	var body string
	if format == "html" {
		body, err = chat.html()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		contentType = "text/html; charset=utf-8"
	} else {
		body = chat.markdown()
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", exportName(sess.Name)+"."+format))
	_, _ = w.Write([]byte(body))
}

// exportName makes a file name of a chat's name: letters, digits, dash
// and underscore, so it is safe in a header and on every file system.
func exportName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-') // one dash for whatever else stood there
		}
		if b.Len() >= 60 {
			break
		}
	}
	if out := strings.Trim(b.String(), "-"); out != "" {
		return out
	}
	return "chat"
}

type exportChat struct {
	Title, Date, Bot string
	Sections         []exportSection
}

type exportSection struct {
	Heading, Body string
}

func (s *Server) exportTranscript(sess *sessions.Session, bot *bots.Bot, tools bool) exportChat {
	title := sess.Name
	if title == "" {
		title = "Chat with " + bot.Name
	}
	chat := exportChat{Title: oneLine(title), Date: sess.Created.UTC().Format("2 January 2006"), Bot: oneLine(bots.Label(bot.Name, bot.Role))}
	names := s.modelNames()
	for _, e := range sess.Entries {
		switch {
		case e.Type == "compaction":
			chat.Sections = append(chat.Sections, exportSection{Body: "*Earlier messages were summarised here to free context.*"})
		case e.Type != "message":
		case sessions.Role(e.Message) == "user":
			chat.addMessage("You", e.Timestamp, userText(e.Message))
		case sessions.Role(e.Message) == "assistant":
			chat.addMessage(names.of(e.Message, bot.Name), e.Timestamp, assistantText(e.Message, tools))
		case sessions.Role(e.Message) == "toolResult" && tools:
			chat.Sections = append(chat.Sections, exportSection{Body: toolResultLine(e.Message)})
		}
	}
	return chat
}

// A message with no visible content has no heading in the transcript.
func (chat *exportChat) addMessage(who, timestamp, body string) {
	body = strings.TrimSpace(body)
	if body == "" {
		return
	}
	heading := oneLine(who)
	if t, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
		heading += " · " + t.UTC().Format("2006-01-02 15:04") + " UTC"
	}
	chat.Sections = append(chat.Sections, exportSection{Heading: heading, Body: body})
}

func (chat exportChat) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s · %s\n", chat.Title, chat.Date, chat.Bot)
	for _, section := range chat.Sections {
		if section.Heading != "" {
			fmt.Fprintf(&b, "\n## %s\n", section.Heading)
		}
		fmt.Fprintf(&b, "\n%s\n", section.Body)
	}
	return b.String()
}

// userText is a user message's text, then its files by name. The
// pictures themselves are not in a text file.
func userText(msg json.RawMessage) string {
	parts := []string{sessions.Text(msg)}
	for _, a := range sessions.Attachments(msg) {
		label := "file"
		if a.Kind == "image" {
			label = "photo"
		}
		parts = append(parts, fmt.Sprintf("[%s: %s]", label, oneLine(a.Name)))
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// assistantText is an answer's text; with tools, also one short line
// per tool call, where it stood.
func assistantText(msg json.RawMessage, tools bool) string {
	var m struct {
		Content []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"content"`
	}
	if json.Unmarshal(msg, &m) != nil {
		return sessions.Text(msg) // a plain string content
	}
	var parts []string
	for _, c := range m.Content {
		switch {
		case c.Type == "text" && strings.TrimSpace(c.Text) != "":
			parts = append(parts, c.Text)
		case c.Type == "toolCall" && tools:
			parts = append(parts, fmt.Sprintf("> **%s** `%s`", oneLine(c.Name), short(string(c.Arguments), 200)))
		}
	}
	return strings.Join(parts, "\n\n")
}

// toolResultLine is what a tool answered, cut to a line.
func toolResultLine(msg json.RawMessage) string {
	var m struct {
		ToolName string `json:"toolName"`
		IsError  bool   `json:"isError"`
	}
	_ = json.Unmarshal(msg, &m)
	mark := "→"
	if m.IsError {
		mark = "→ error:"
	}
	return fmt.Sprintf("> %s %s `%s`", oneLine(m.ToolName), mark, short(sessions.Text(msg), 200))
}

// short puts text on one line of at most n runes, without the backtick
// that would end the code span it is shown in.
func short(text string, n int) string {
	text = strings.ReplaceAll(oneLine(text), "`", "'")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// modelNames maps "provider/id" to the name the picker shows.
type modelNames map[string]string

func (s *Server) modelNames() modelNames {
	names := modelNames{}
	list, _ := s.configuredModels()
	for _, m := range list {
		names[m.ID] = m.Name
	}
	return names
}

// of says who wrote an assistant message: its model's name, the bare
// model id for one that is no longer configured, or the fallback when
// the message names none.
func (n modelNames) of(msg json.RawMessage, fallback string) string {
	var m struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	_ = json.Unmarshal(msg, &m)
	if name := n[m.Provider+"/"+m.Model]; name != "" {
		return name
	}
	if m.Model != "" {
		return m.Model
	}
	return fallback
}
