package tui

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// What GET /api/info says beyond the version: whether the server can
// work at all (the starter bot exists, a provider has a key) and how
// much of the day's budget is used. The web UI shows the same in its
// side panel and as a notice at start.

func (m *Model) loadInfo() tea.Cmd {
	return func() tea.Msg {
		info, err := m.be.Info()
		if err != nil {
			return infoMsg{} // the lists' own errors say what is wrong
		}
		return infoMsg{info: info}
	}
}

// onInfo stores the answer. A server without any LLM key is said once,
// loudly: every answer would fail with an error that does not name the
// cause. While the server is still setting up its first bot, it is
// asked again every few seconds instead of every 20.
func (m *Model) onInfo(msg infoMsg) tea.Cmd {
	if msg.info == nil {
		return nil
	}
	m.info = msg.info
	if n := m.info.SyncConflicts; n != nil {
		m.conflicts = *n
	}
	var cmds []tea.Cmd
	if m.info.NoProvider() && !m.saidNoKey {
		m.saidNoKey = true
		cmds = append(cmds, m.setNotify(textNoProvider, 15*time.Second))
	}
	if m.noBots {
		cmds = append(cmds, m.loadBots(true)) // the starter bot may be there by now
		if m.info.Starting() {
			cmds = append(cmds, tea.Tick(3*time.Second, func(time.Time) tea.Msg {
				info, _ := m.be.Info()
				return infoMsg{info: info}
			}))
		}
	}
	return tea.Batch(cmds...)
}

// budgetLine is the web side panel's line: "Today: 212 of 3000
// requests", or that the budget is used up and when it resets. "" when
// the server sets no limit (nothing to run out of).
func budgetLine(info *client.Info) string {
	if info == nil {
		return ""
	}
	used, ok := info.Used()
	switch {
	case !ok:
		return ""
	case used >= 1:
		return "Today's budget is used up. It resets at " + info.ResetsAt.Local().Format("15:04") + "."
	}
	return fmt.Sprintf("Today: %d of %d requests", info.Usage.Requests, info.Limits.Requests) + costPart(info)
}

// budgetResetLine is the budget error with the reset time the server
// names, whether or not the usage figures have caught up with the cap.
func budgetResetLine(info *client.Info) string {
	if info == nil || info.ResetsAt.IsZero() {
		return ""
	}
	return "Today's budget is used up. It resets at " + info.ResetsAt.Local().Format("15:04") + "."
}

// costPart adds what the providers charged today to the usage line,
// when they charged anything (a server before level 2 does not say).
func costPart(info *client.Info) string {
	if info.Usage.CostUSD == nil || *info.Usage.CostUSD <= 0 {
		return ""
	}
	return " · " + dollars(*info.Usage.CostUSD)
}

// dollars writes an amount: cents for what is worth cents, more
// digits for the fractions of a cent that single requests cost.
func dollars(v float64) string {
	if v > 0 && v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// costText is the cost for /usage: shown whenever the server reports
// it, against the day's cap when there is one.
func costText(info *client.Info) string {
	if info.Usage.CostUSD == nil {
		return ""
	}
	text := ", " + dollars(*info.Usage.CostUSD)
	if info.Limits.CostUSD > 0 {
		text += " of " + dollars(info.Limits.CostUSD)
	}
	return text
}

// usageText is /usage: requests and tokens against their limits, and
// when the day's count starts again.
func usageText(info *client.Info) string {
	if info == nil {
		return "The server has not said yet."
	}
	of := func(used, limit int64) string {
		if limit <= 0 {
			return shortCount(float64(used))
		}
		return shortCount(float64(used)) + " of " + shortCount(float64(limit))
	}
	text := fmt.Sprintf("Today: %s requests, %s tokens%s%s.", of(info.Usage.Requests, info.Limits.Requests), of(info.Usage.Tokens, info.Limits.Tokens), costText(info), picturesPart(info))
	if info.Limits.Requests <= 0 && info.Limits.Tokens <= 0 && info.Limits.CostUSD <= 0 {
		return text + " No limit is set."
	}
	if !info.ResetsAt.IsZero() {
		text += " Resets at " + info.ResetsAt.Local().Format("15:04") + "."
	}
	return text
}

// picturesPart adds the day's pictures to /usage, on a server that
// makes pictures: ", 3 of 20 pictures".
func picturesPart(info *client.Info) string {
	if pics := info.PicturesText(); pics != "" {
		return ", " + pics
	}
	return ""
}

// serverState is what the status line always shows when the server
// cannot answer or the budget runs out: short, because the line is one
// row. Under 80 % of the budget it says nothing.
func (m *Model) serverState() string {
	switch {
	case m.info == nil:
		return ""
	case m.info.NoProvider():
		return "no LLM key on the server"
	}
	if used, ok := m.info.Used(); ok && used >= 0.8 {
		return budgetLine(m.info)
	}
	return ""
}
