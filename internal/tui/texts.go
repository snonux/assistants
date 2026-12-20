package tui

import (
	"fmt"
	"regexp"
	"strings"
)

// The words of a chat. web/src/texts.ts is the reference: the three
// clients say the same thing in the same words. Change a text there
// and change it here (texts_test.go pins them).
const (
	textSending     = "Sending…"
	textQueued      = "Queued: read after the current step"
	textQueuedLater = "Queued: read after this answer" // a follow-up; the web has no words of its own for it
	textNotSent     = "Not sent."
	textCopied      = "Copied"

	textWaking      = "Waking up…"
	textThinking    = "Thinking…"
	textSummarising = "Summarising earlier messages…"
	textStopPending = "Stopping as soon as the connection is back…"
	textSimHint     = "This model is paced like a local Mac. You can leave; the answer will be here."

	textCompacted   = "Earlier messages were summarised to make room."
	textNoAnswer    = "No answer: it was interrupted. "
	textChatDeleted = "This chat was deleted."
	textChatGone    = "This chat no longer exists."
	textSendFailed  = "This message could not be sent."
	textCmdFailed   = "That did not work."
	textProcessDied = "The assistant stopped unexpectedly."
	textCleared     = "Conversation cleared"

	textNoProvider = "The server has no LLM API key (OLLAMA_API_KEY or OPENROUTER_API_KEY): the bots cannot answer."
	textSettingUp  = "Setting up your first assistant…"
	textUndoHint   = " · /undo or Ctrl-Z brings it back" // the web's Undo button, as keys

	// The server's daily caps, when pi reports the proxy's 429 as an
	// assistant error: one sentence, never the raw JSON.
	textBudgetUsed    = "The daily LLM budget of this server is used up."
	textSpendingLimit = "The daily spending limit of this server is reached: models that are billed per request answer again tomorrow."
)

// budgetErrorText turns the proxy's raw 429 text into the one sentence
// the three clients show. "" for every other error.
func budgetErrorText(s string) string {
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "daily llm budget"):
		return textBudgetUsed
	case strings.Contains(low, "daily spending limit"):
		return textSpendingLimit
	}
	return ""
}

func textProviderBusy(attempt, attempts, seconds int) string {
	return fmt.Sprintf("The provider is busy. Retry %d of %d in %d s…", attempt, attempts, seconds)
}

func textReadingConversation(seconds string) string {
	return "Reading the conversation, about " + seconds + " s…"
}

// prefillRE reads the pacing a simulated model reports: "prefill ~24s".
var prefillRE = regexp.MustCompile(`(?i)prefill\s*~?\s*(\d+)\s*s`)

// toolPhase is the status while a tool of that name runs.
func toolPhase(name string) string {
	switch name {
	case "web_search":
		return "Searching the web…"
	case "web_fetch":
		return "Reading a page…"
	case "bash":
		return "Running a command…"
	case "write", "edit":
		return "Writing…"
	case "read":
		return "Reading a file…"
	case "generate_image":
		return "Making a picture…"
	case "research_note":
		return "Taking a note…"
	case "browser":
		// The tool's own status line ("Browser: opening example.org…")
		// takes this place while it is set.
		return "Using the browser…"
	}
	return "Working…"
}

// thinkingLabel names a level as the bot editor's Thinking field does.
func thinkingLabel(level string) string {
	if level == "off" {
		return "Off (fastest)"
	}
	return level
}

// thinkingNote is the quiet line after a chat's level was changed.
func thinkingNote(level string) string { return "Thinking: " + thinkingLabel(level) }

func textSwitchTitle(model string) string { return "Switch to " + model + "?" }

func textEarlierConversation(model string) string {
	return "Earlier conversation with " + model + ", not in the context"
}
