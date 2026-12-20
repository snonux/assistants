// Package schedules runs prompts at set times: "every morning at 7,
// ask the news bot for the headlines". A schedule belongs to a bot;
// each run starts a new chat of that bot, which then shows up as unread
// like any chat with a new answer.
//
// Schedules are made by the owner through the API and stored on the
// config volume, which the bots cannot write: a bot cannot give itself
// a task that runs for ever.
package schedules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The kinds of rule.
const (
	Daily    = "daily"    // every day at Time
	Weekdays = "weekdays" // on Days at Time
	Hours    = "hours"    // every Hours hours
	Once     = "once"     // one time, at At
)

// Rule says when a schedule runs. Clock times are in the server's time
// zone (the API names it with every answer).
type Rule struct {
	Kind string `json:"kind"`
	// Time is "HH:MM", for daily and weekdays.
	Time string `json:"time,omitempty"`
	// Days are the days of a weekdays rule: mon tue wed thu fri sat sun.
	Days []string `json:"days,omitempty"`
	// Hours is the N of "every N hours", counted from when the schedule
	// was made, changed or switched on.
	Hours int `json:"hours,omitempty"`
	// At is the moment of a once rule, RFC 3339.
	At string `json:"at,omitempty"`
}

// MaxHours bounds "every N hours": a month.
const MaxHours = 24 * 31

var (
	clockRE  = regexp.MustCompile(`^(\d{1,2})[:.](\d{2})$`)
	weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	// localTimes are the ways a once rule's time may come without a
	// zone; it is then a clock time of the server's zone.
	localTimes = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}
)

// normalize checks a rule and brings it into the one spelling that is
// stored. It forgives what a person or a client plausibly writes
// ("7:30", "Monday", a local time without a zone) and names the fix
// for the rest.
func (r *Rule) normalize(loc *time.Location) error {
	r.Kind = strings.ToLower(strings.TrimSpace(r.Kind))
	clean := Rule{Kind: r.Kind}
	var err error
	switch r.Kind {
	case Daily:
		clean.Time, err = clock(r.Time)
	case Weekdays:
		if clean.Time, err = clock(r.Time); err == nil {
			clean.Days, err = days(r.Days)
		}
	case Hours:
		if r.Hours < 1 || r.Hours > MaxHours {
			err = fmt.Errorf("Hours is a whole number from 1 to %d.", MaxHours)
		}
		clean.Hours = r.Hours
	case Once:
		var at time.Time
		if at, err = moment(r.At, loc); err == nil {
			clean.At = at.Format(time.RFC3339)
		}
	default:
		err = errors.New("The rule's kind is one of: daily, weekdays, hours, once.")
	}
	if err != nil {
		return err
	}
	*r = clean
	return nil
}

// clock reads "HH:MM" (also "7:30" and "7.30").
func clock(s string) (string, error) {
	m := clockRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", errors.New(`Time is a clock time like "07:30".`)
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	if h > 23 || min > 59 {
		return "", errors.New(`Time is a clock time like "07:30".`)
	}
	return fmt.Sprintf("%02d:%02d", h, min), nil
}

// days reads week days by their first three letters, in week order.
func days(in []string) ([]string, error) {
	var out []string
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if len(d) > 3 {
			d = d[:3]
		}
		if !slices.Contains(weekdays, d) {
			return nil, errors.New("Days are some of: mon, tue, wed, thu, fri, sat, sun.")
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, errors.New("A weekdays rule needs at least one day: mon, tue, wed, thu, fri, sat, sun.")
	}
	slices.SortFunc(out, func(a, b string) int { return slices.Index(weekdays, a) - slices.Index(weekdays, b) })
	return slices.Compact(out), nil
}

// moment reads the time of a once rule.
func moment(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(loc), nil
	}
	for _, layout := range localTimes {
		if wall, err := time.Parse(layout, s); err == nil {
			return localClock(wall, loc), nil
		}
	}
	return time.Time{}, errors.New(`At is a time like "2026-12-24T18:00:00+01:00", or "2026-12-24T18:00" in the server's time zone.`)
}

// localClock interprets wall's UTC fields in loc. In a spring gap
// time.Date can move the clock either way. If it moved back, advance
// by the size of the gap so the run uses the pre-change offset.
func localClock(wall time.Time, loc *time.Location) time.Time {
	y, m, d := wall.Date()
	h, min, sec := wall.Clock()
	at := time.Date(y, m, d, h, min, sec, wall.Nanosecond(), loc)
	_, offset := at.Zone()
	if gap := wall.Sub(at.Add(time.Duration(offset) * time.Second)); gap > 0 {
		return at.Add(gap)
	}
	return at
}

// next returns the rule's first time after `after`, or the zero time
// when there is none (a once rule whose time has passed). anchor is
// where "every N hours" counts from.
//
// Clock rules are computed day by day with time.Date in the zone, not
// by adding 24 hours: "07:30" stays 07:30 across a change of the
// clocks. A time the clocks skip in spring (02:30 on that night) runs
// at the moment the clock would have shown it, an hour later by the
// new clock; one that comes twice in autumn runs once.
func (r Rule) next(anchor, after time.Time, loc *time.Location) time.Time {
	switch r.Kind {
	case Hours:
		step := time.Duration(r.Hours) * time.Hour
		if step <= 0 {
			return time.Time{}
		}
		if after.Before(anchor) {
			return anchor.Add(step)
		}
		return anchor.Add((after.Sub(anchor)/step + 1) * step)
	case Once:
		if at, err := time.Parse(time.RFC3339, r.At); err == nil && at.After(after) {
			return at
		}
		return time.Time{}
	case Daily, Weekdays:
		return r.nextClock(after, loc)
	}
	return time.Time{}
}

// nextClock is next for the rules with a clock time.
func (r Rule) nextClock(after time.Time, loc *time.Location) time.Time {
	m := clockRE.FindStringSubmatch(r.Time)
	if m == nil {
		return time.Time{}
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	local := after.In(loc)
	// Eight days cover a rule with one week day, whatever today is.
	for i := 0; i <= 8; i++ {
		wall := time.Date(local.Year(), local.Month(), local.Day()+i, h, min, 0, 0, time.UTC)
		at := localClock(wall, loc)
		if !at.After(after) {
			continue
		}
		if r.Kind == Weekdays && !slices.Contains(r.Days, weekdays[(int(at.Weekday())+6)%7]) {
			continue
		}
		return at
	}
	return time.Time{}
}

// Summary says the rule in a few words, for a list.
func (r Rule) Summary(loc *time.Location) string {
	switch r.Kind {
	case Daily:
		return "Daily at " + r.Time
	case Weekdays:
		return dayNames(r.Days) + " at " + r.Time
	case Hours:
		if r.Hours == 1 {
			return "Every hour"
		}
		return fmt.Sprintf("Every %d hours", r.Hours)
	case Once:
		if at, err := time.Parse(time.RFC3339, r.At); err == nil {
			return "Once on " + at.In(loc).Format("2 Jan 2006") + " at " + at.In(loc).Format("15:04")
		}
	}
	return ""
}

func dayNames(days []string) string {
	switch strings.Join(days, " ") {
	case "mon tue wed thu fri sat sun":
		return "Daily"
	case "mon tue wed thu fri":
		return "Weekdays"
	case "sat sun":
		return "Weekends"
	}
	names := make([]string, 0, len(days))
	for _, d := range days {
		names = append(names, strings.ToUpper(d[:1])+d[1:])
	}
	return strings.Join(names, ", ")
}
