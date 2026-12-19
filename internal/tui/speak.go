package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/speech"
)

// /speak reads an answer aloud through an external command
// (internal/speech); /speak on reads every answer when it is complete.
// Esc stops the reading.

// answerText is what item i says: a user's message itself, else the
// whole answer it is part of (an answer around tool calls is several
// assistant items).
func answerText(items []Item, i int) string {
	if i < 0 || i >= len(items) {
		return ""
	}
	if items[i].Kind == KindUser {
		return items[i].Text
	}
	var parts []string
	for j := questionIndex(items, i) + 1; j < len(items) && !delivered(items[j]); j++ {
		if items[j].Kind == KindAssistant && strings.TrimSpace(items[j].Text) != "" {
			parts = append(parts, items[j].Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// lastAnswerIndex is the newest assistant item with text, -1: none.
func lastAnswerIndex(items []Item) int {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == KindAssistant && strings.TrimSpace(items[i].Text) != "" {
			return i
		}
	}
	return -1
}

// speakCommand is /speak [on|off].
func (m *Model) speakCommand(arg string) tea.Cmd {
	switch arg {
	case "on":
		m.autoSpeak = true
		return m.setNotify("Reading every new answer aloud. /speak off ends that; Esc stops a reading.", noticeTime)
	case "off":
		m.autoSpeak = false
		m.speaker.Stop()
		return m.setNotify("Answers are no longer read aloud.", noticeTime/2)
	case "":
		i := lastAnswerIndex(m.tr.Items)
		if i < 0 {
			return m.setNotify("There is no answer to read yet.", noticeTime/2)
		}
		return m.speak(answerText(m.tr.Items, i))
	}
	return m.setNotify("usage: /speak  (the last answer) · /speak on|off  (every new answer)", noticeTime)
}

// speak starts reading a Markdown text. Starting the command is quick
// but not free, so it happens off the UI goroutine.
func (m *Model) speak(markdown string) tea.Cmd {
	sentences := speech.Text(markdown)
	if len(sentences) == 0 {
		return m.setNotify("There is nothing to read in it.", noticeTime/2)
	}
	sp := m.speaker
	return m.do("read aloud", func() (func() tea.Cmd, error) {
		err := sp.Say(sentences)
		return func() tea.Cmd {
			if err != nil {
				// Into the transcript, whole: the error names what to
				// install or set, and the status line would cut that off.
				m.autoSpeak = false
				m.tr.Notice("speak", capital(err.Error()))
				m.refreshView(true)
				return nil
			}
			m.tr.RemoveNotice("speak")
			return m.setNotify("Reading aloud · Esc stops", noticeTime/2)
		}, nil
	})
}

// speakNewAnswer reads the answer that just ended, when /speak on.
func (m *Model) speakNewAnswer(aborted bool) tea.Cmd {
	if !m.autoSpeak || aborted {
		return nil
	}
	if text := answerText(m.tr.Items, lastAnswerIndex(m.tr.Items)); strings.TrimSpace(text) != "" {
		return m.speak(text)
	}
	return nil
}

// stopSpeech is Esc while something is read: the key stops the
// reading and nothing else (not the run, which Esc stops otherwise).
func (m *Model) stopSpeech() (tea.Cmd, bool) {
	if !m.speaker.Speaking() {
		return nil, false
	}
	m.speaker.Stop()
	return m.setNotify("Stopped reading.", noticeTime/2), true
}
