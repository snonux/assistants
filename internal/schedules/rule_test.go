package schedules

import (
	"strings"
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(t *testing.T, loc *time.Location, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNextDaily(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Daily, Time: "07:30"}
	for after, want := range map[string]string{
		"2026-12-19 07:29": "2026-12-19 07:30",
		"2026-12-19 07:30": "2026-12-20 07:30", // strictly after
		"2026-12-31 08:00": "2027-01-01 07:30",
	} {
		if got := r.next(time.Time{}, at(t, loc, after), loc); !got.Equal(at(t, loc, want)) {
			t.Errorf("after %s: %s, want %s", after, got, want)
		}
	}
}

// The clocks change; the clock time of a rule does not.
func TestNextDailyAcrossDST(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Daily, Time: "07:30"}
	// 29 March 2026: 02:00 becomes 03:00. The day before has 23 hours
	// to the next 07:30.
	before := at(t, loc, "2026-03-28 07:30")
	got := r.next(time.Time{}, before, loc)
	if got.Sub(before) != 23*time.Hour || got.In(loc).Format("2006-01-02 15:04 MST") != "2026-03-29 07:30 CEST" {
		t.Errorf("spring: %s (%s later)", got.In(loc), got.Sub(before))
	}
	// 25 October 2026: 03:00 becomes 02:00. 25 hours.
	before = at(t, loc, "2026-10-24 07:30")
	got = r.next(time.Time{}, before, loc)
	if got.Sub(before) != 25*time.Hour || got.In(loc).Format("15:04 MST") != "07:30 CET" {
		t.Errorf("autumn: %s (%s later)", got.In(loc), got.Sub(before))
	}
}

// A time the clocks skip runs once that night, an hour later by the new
// clock; a time that comes twice runs once.
func TestNextInTheGapAndTheOverlap(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Daily, Time: "02:30"}
	var runs []string
	now := at(t, loc, "2026-03-28 12:00")
	for i := 0; i < 3; i++ {
		now = r.next(time.Time{}, now, loc)
		runs = append(runs, now.In(loc).Format("01-02 15:04 MST"))
	}
	if got := strings.Join(runs, ", "); got != "03-29 03:30 CEST, 03-30 02:30 CEST, 03-31 02:30 CEST" {
		t.Errorf("spring: %s", got)
	}
	runs = nil
	now = at(t, loc, "2026-10-24 12:00")
	for i := 0; i < 3; i++ {
		now = r.next(time.Time{}, now, loc)
		runs = append(runs, now.In(loc).Format("01-02 15:04 MST"))
	}
	if got := strings.Join(runs, ", "); got != "10-25 02:30 CET, 10-26 02:30 CET, 10-27 02:30 CET" {
		t.Errorf("autumn: %s", got)
	}

	loc = zone(t, "America/New_York")
	for after, want := range map[string]string{
		"2026-03-08 00:00": "2026-03-08 03:30",
		"2026-03-08 01:45": "2026-03-08 03:30",
		"2026-03-08 03:30": "2026-03-09 02:30",
	} {
		if got := r.next(time.Time{}, at(t, loc, after), loc); !got.Equal(at(t, loc, want)) {
			t.Errorf("after %s: %s, want %s", after, got, want)
		}
	}
}

func TestOnceInTheGap(t *testing.T) {
	loc := zone(t, "America/New_York")
	for input, want := range map[string]string{
		"2026-03-08 02:30:15":       "2026-03-08T03:30:15-04:00",
		"2026-03-08T02:30:15-04:00": "2026-03-08T01:30:15-05:00",
	} {
		r := Rule{Kind: Once, At: input}
		if err := r.normalize(loc); err != nil {
			t.Fatal(err)
		}
		if r.At != want {
			t.Errorf("%s: got %s, want %s", input, r.At, want)
		}
	}
}

func TestNextWeekdays(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Weekdays, Time: "18:00", Days: []string{"mon", "fri"}}
	// 19 December 2026 is a Saturday.
	steps := []string{"2026-12-21 18:00", "2026-12-25 18:00", "2026-12-28 18:00"}
	now := at(t, loc, "2026-12-19 10:00")
	for _, want := range steps {
		now = r.next(time.Time{}, now, loc)
		if !now.Equal(at(t, loc, want)) {
			t.Fatalf("got %s, want %s", now, want)
		}
	}
	one := Rule{Kind: Weekdays, Time: "09:00", Days: []string{"sat"}}
	if got := one.next(time.Time{}, at(t, loc, "2026-12-19 09:00"), loc); !got.Equal(at(t, loc, "2026-12-26 09:00")) {
		t.Errorf("a week later: %s", got)
	}
}

// Every N hours is N hours of time, also over a change of the clocks,
// and keeps its beat when a run is late.
func TestNextHours(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Hours, Hours: 6}
	anchor := at(t, loc, "2026-03-28 22:10")
	first := r.next(anchor, anchor, loc)
	second := r.next(anchor, first, loc)
	if first.Sub(anchor) != 6*time.Hour || second.Sub(first) != 6*time.Hour {
		t.Errorf("steps of %s and %s", first.Sub(anchor), second.Sub(first))
	}
	late := anchor.Add(13*time.Hour + 5*time.Minute)
	if got := r.next(anchor, late, loc); !got.Equal(anchor.Add(18 * time.Hour)) {
		t.Errorf("after a late run: %s, want the beat of the anchor", got.Sub(anchor))
	}
}

func TestNextOnce(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	r := Rule{Kind: Once, At: "2026-12-24T18:00:00+01:00"}
	if got := r.next(time.Time{}, at(t, loc, "2026-12-19 10:00"), loc); !got.Equal(at(t, loc, "2026-12-24 18:00")) {
		t.Errorf("before: %s", got)
	}
	if got := r.next(time.Time{}, at(t, loc, "2026-12-24 18:00"), loc); !got.IsZero() {
		t.Errorf("after: %s, want none", got)
	}
}

func TestNormalize(t *testing.T) {
	loc := zone(t, "Europe/Sofia")
	good := map[string]struct {
		in   Rule
		want string
	}{
		"daily, short time": {Rule{Kind: " Daily ", Time: "7:30", Hours: 3, Days: []string{"mon"}}, "Daily at 07:30"},
		"day names":         {Rule{Kind: "weekdays", Time: "18.05", Days: []string{"Friday", "mon", "MON"}}, "Mon, Fri at 18:05"},
		"working week":      {Rule{Kind: "weekdays", Time: "08:00", Days: []string{"fri", "thu", "wed", "tue", "mon"}}, "Weekdays at 08:00"},
		"hours":             {Rule{Kind: "hours", Hours: 1}, "Every hour"},
		"once, with a zone": {Rule{Kind: "once", At: "2026-12-24T17:00:00Z"}, "Once on 24 Dec 2026 at 19:00"},
		"once, local":       {Rule{Kind: "once", At: "2026-12-24 18:00"}, "Once on 24 Dec 2026 at 18:00"},
	}
	for name, c := range good {
		r := c.in
		if err := r.normalize(loc); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got := r.Summary(loc); got != c.want {
			t.Errorf("%s: %q, want %q (%+v)", name, got, c.want, r)
		}
	}
	bad := []Rule{
		{Kind: "cron", Time: "07:30"}, {Kind: "daily"}, {Kind: "daily", Time: "25:00"}, {Kind: "daily", Time: "7:61"},
		{Kind: "weekdays", Time: "07:30"}, {Kind: "weekdays", Time: "07:30", Days: []string{"someday"}},
		{Kind: "hours"}, {Kind: "hours", Hours: -2}, {Kind: "hours", Hours: MaxHours + 1},
		{Kind: "once"}, {Kind: "once", At: "tomorrow"},
	}
	for _, r := range bad {
		if err := r.normalize(loc); err == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
}
