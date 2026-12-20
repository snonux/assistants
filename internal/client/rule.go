package client

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Rule says when a schedule runs (docs/API.md, "Rules"). Clock times
// are in the server's time zone.
type Rule struct {
	Kind  string   `json:"kind"`            // daily, weekdays, hours, once
	Time  string   `json:"time,omitempty"`  // "HH:MM", for daily and weekdays
	Days  []string `json:"days,omitempty"`  // mon tue wed thu fri sat sun
	Hours int      `json:"hours,omitempty"` // every N hours
	At    string   `json:"at,omitempty"`    // the moment of a once rule
}

// RuleExamples is what a person may type for a rule; the errors of
// ParseRule and the hints of the clients show it.
const RuleExamples = `"daily 07:30", "weekdays mon,wed 07:30", "every 6 hours" or "once 2026-12-24 18:00"`

// maxRuleHours is the server's bound of "every N hours": a month.
const maxRuleHours = 24 * 31

var (
	ruleClock    = regexp.MustCompile(`^(\d{1,2})[:.](\d{2})(?::(\d{2}))?$`)
	ruleDate     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	ruleDateTime = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})t(\d{1,2}[:.]\d{2}(?::\d{2})?)$`)
	ruleHoursRE  = regexp.MustCompile(`^(\d+)(h|hr|hrs|hours?)$`)
	weekDays     = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	longDays     = []string{"mondays", "tuesdays", "wednesdays", "thursdays", "fridays", "saturdays", "sundays"}
	// ruleFiller are the words a sentence has and a rule does not need.
	ruleFiller = []string{"at", "on", "the", "each", "every", "and", "of"}
)

// ruleWords is a typed rule taken apart: what each word turned out to be.
type ruleWords struct {
	daily, once, hourly bool
	clock, date         string
	days                []string
	number              int // the N before "hours" or "days"; -1: none
	unit                string
}

// ParseRule reads a rule typed as plain words: "daily 07:30",
// "weekdays mon,wed 07:30" (without days: Monday to Friday), "every 6
// hours", "once 2026-12-24 18:00". The server takes rules as JSON
// only, so the words are converted here; it still checks the result
// (a once time that is past, say) and its own error names the fix.
func ParseRule(text string) (Rule, error) {
	w, err := readRuleWords(text)
	if err != nil {
		return Rule{}, err
	}
	switch {
	case w.date != "" || w.once:
		if w.date == "" || w.clock == "" {
			return Rule{}, errors.New(`a once rule needs a date and a time: "once 2026-12-24 18:00"`)
		}
		return Rule{Kind: "once", At: w.date + " " + w.clock}, nil
	case len(w.clock) > len("15:04"):
		return Rule{}, errors.New("only a once rule can include seconds")
	case w.unit != "" || w.hourly:
		return hoursRule(w)
	case len(w.days) > 0:
		if w.clock == "" {
			return Rule{}, errors.New(`on which time of those days? For example "weekdays mon,wed 07:30"`)
		}
		return Rule{Kind: "weekdays", Time: w.clock, Days: sortDays(w.days)}, nil
	case w.clock != "" && w.number < 0:
		return Rule{Kind: "daily", Time: w.clock}, nil // "07:30" alone is every day
	case w.daily:
		return Rule{}, errors.New(`at which time of the day? For example "daily 07:30"`)
	}
	return Rule{}, errors.New("write the rule like " + RuleExamples)
}

// hoursRule is "every N hours" (also "hourly", "every 2 days").
func hoursRule(w ruleWords) (Rule, error) {
	n := w.number
	if n < 0 {
		n = 1 // "every hour"
	}
	if w.unit == "days" {
		n *= 24
	}
	if n < 1 || n > maxRuleHours {
		return Rule{}, fmt.Errorf("every N hours takes a whole number from 1 to %d", maxRuleHours)
	}
	return Rule{Kind: "hours", Hours: n}, nil
}

// readRuleWords sorts the words of a typed rule. A word that is
// nothing a rule has is named in the error.
func readRuleWords(text string) (ruleWords, error) {
	w := ruleWords{number: -1}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' }) {
		if slices.Contains(ruleFiller, word) {
			continue
		}
		if ok, err := w.take(word); err != nil {
			return w, err
		} else if !ok {
			return w, fmt.Errorf("%q is not understood: write the rule like %s", word, RuleExamples)
		}
	}
	return w, nil
}

// take files one word; ok is false for a word that fits nowhere.
func (w *ruleWords) take(word string) (ok bool, err error) {
	if m := ruleDateTime.FindStringSubmatch(word); m != nil {
		w.date = m[1]
		w.clock, err = ruleTime(m[2])
		return true, err
	}
	if m := ruleHoursRE.FindStringSubmatch(word); m != nil {
		w.number, _ = strconv.Atoi(m[1])
		w.unit = "hours"
		return true, nil
	}
	switch {
	case ruleClock.MatchString(word):
		w.clock, err = ruleTime(word)
	case ruleDate.MatchString(word):
		w.date = word
	case word == "daily" || word == "day":
		w.daily = true
	case word == "once":
		w.once = true
	case word == "hourly":
		w.hourly = true
	case word == "weekdays" || word == "workdays":
		// Alone it is Monday to Friday; before named days ("weekdays
		// mon,wed") it is only the rule's kind, and those days count.
		w.days = append(w.days, "mon-fri")
	case word == "weekends" || word == "weekend":
		w.days = append(w.days, "sat", "sun")
	case word == "h" || word == "hr" || word == "hrs" || word == "hour" || word == "hours":
		w.unit = "hours"
	case word == "days":
		w.unit = "days"
	default:
		return w.takeOther(word), nil
	}
	return true, err
}

// takeOther is a week day by its name, or the number of "6 hours".
func (w *ruleWords) takeOther(word string) bool {
	// A negative number would be mistaken for the omitted count in "every hour".
	if n, err := strconv.Atoi(word); err == nil && n >= 0 {
		w.number = n
		return true
	}
	for i, long := range longDays {
		if len(word) >= 3 && strings.HasPrefix(long, word) {
			w.days = append(w.days, weekDays[i])
			return true
		}
	}
	return false
}

// sortDays brings days into week order without repeats. "weekdays"
// alone stands for Monday to Friday; next to named days it adds none.
func sortDays(days []string) []string {
	named := slices.DeleteFunc(slices.Clone(days), func(d string) bool { return d == "mon-fri" })
	if len(named) == 0 {
		return slices.Clone(weekDays[:5])
	}
	slices.SortFunc(named, func(a, b string) int { return slices.Index(weekDays, a) - slices.Index(weekDays, b) })
	return slices.Compact(named)
}

// Keep nonzero seconds for one-time jobs. Recurring jobs use minutes.
func ruleTime(s string) (string, error) {
	m := ruleClock.FindStringSubmatch(s)
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	if h > 23 || min > 59 || sec > 59 {
		return "", fmt.Errorf(`%q is not a clock time: write it like "07:30"`, s)
	}
	if sec != 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, min, sec), nil
	}
	return fmt.Sprintf("%02d:%02d", h, min), nil
}

// Words is the rule as a person types it, the reverse of ParseRule: an
// editor shows it for changing. A once rule's time is the clock time
// the server wrote, which is in the server's zone.
func (r Rule) Words() string {
	switch r.Kind {
	case "daily":
		return "daily " + r.Time
	case "weekdays":
		if slices.Equal(r.Days, weekDays[:5]) {
			return "weekdays " + r.Time // Monday to Friday is what the word alone means
		}
		return "weekdays " + strings.Join(r.Days, ",") + " " + r.Time
	case "hours":
		if r.Hours == 1 {
			return "every hour"
		}
		return "every " + strconv.Itoa(r.Hours) + " hours"
	case "once":
		at := r.At
		if len(at) >= 19 && at[16] == ':' && at[17:19] != "00" {
			at = strings.Replace(at[:19], "T", " ", 1)
		} else if len(at) >= 16 {
			at = strings.Replace(at[:16], "T", " ", 1)
		}
		return "once " + at
	}
	return ""
}
