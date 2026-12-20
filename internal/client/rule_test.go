package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseRule(t *testing.T) {
	cases := map[string]Rule{
		"daily 07:30":                {Kind: "daily", Time: "07:30"},
		"Daily at 7.30":              {Kind: "daily", Time: "07:30"},
		"every day at 7:05":          {Kind: "daily", Time: "07:05"},
		"18:00":                      {Kind: "daily", Time: "18:00"},
		"weekdays 08:00":             {Kind: "weekdays", Time: "08:00", Days: []string{"mon", "tue", "wed", "thu", "fri"}},
		"weekdays mon,wed 07:30":     {Kind: "weekdays", Time: "07:30", Days: []string{"mon", "wed"}},
		"Friday, Monday at 18:05":    {Kind: "weekdays", Time: "18:05", Days: []string{"mon", "fri"}},
		"weekends 9:00":              {Kind: "weekdays", Time: "09:00", Days: []string{"sat", "sun"}},
		"every 6 hours":              {Kind: "hours", Hours: 6},
		"every 744 hours":            {Kind: "hours", Hours: 744},
		"every hour":                 {Kind: "hours", Hours: 1},
		"hourly":                     {Kind: "hours", Hours: 1},
		"12h":                        {Kind: "hours", Hours: 12},
		"every 2 days":               {Kind: "hours", Hours: 48},
		"once 2026-12-24 18:00":      {Kind: "once", At: "2026-12-24 18:00"},
		"once 2026-12-24T18:00":      {Kind: "once", At: "2026-12-24 18:00"},
		"on 2026-12-24 at 6:15":      {Kind: "once", At: "2026-12-24 06:15"},
		"once 2026-12-24T18:00:00":   {Kind: "once", At: "2026-12-24 18:00"},
		"once 2028-01-01T10:30:45":   {Kind: "once", At: "2028-01-01 10:30:45"},
		"once 2028-01-01 9:30:59":    {Kind: "once", At: "2028-01-01 09:30:59"},
		"weekdays sat sun mon 10:00": {Kind: "weekdays", Time: "10:00", Days: []string{"mon", "sat", "sun"}},
	}
	for text, want := range cases {
		got, err := ParseRule(text)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseRule(%q) = %+v, %v; want %+v", text, got, err, want)
		}
	}
}

func TestParseRuleErrorsNameTheFix(t *testing.T) {
	cases := map[string]string{
		"":                 "write the rule like",
		"daily":            `"daily 07:30"`,
		"daily 25:00":      "not a clock time",
		"once tomorrow":    `"tomorrow" is not understood`,
		"once 2026-12-24":  "needs a date and a time",
		"once 18:00":       "needs a date and a time",
		"mon,wed":          "which time",
		"every 0 hours":    "from 1 to 744",
		"every -1 hour":    `"-1" is not understood`,
		"every -6 hours":   `"-6" is not understood`,
		"every -2 days":    `"-2" is not understood`,
		"every 745 hours":  "from 1 to 744",
		"every 1000 hours": "from 1 to 744",
		"sometimes":        `"sometimes" is not understood`,
		"every 6":          "write the rule like",
	}
	for text, want := range cases {
		if _, err := ParseRule(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseRule(%q): %v, want an error with %q", text, err, want)
		}
	}
}

// Words is what the editor shows for a rule the server answered: it
// must read back as the same rule.
func TestRuleWordsRoundTrip(t *testing.T) {
	for _, r := range []Rule{
		{Kind: "once", At: "2028-01-01 10:30:45"},
		{Kind: "daily", Time: "07:30"},
		{Kind: "weekdays", Time: "18:05", Days: []string{"mon", "fri"}},
		{Kind: "weekdays", Time: "08:00", Days: []string{"mon", "tue", "wed", "thu", "fri"}},
		{Kind: "hours", Hours: 6},
		{Kind: "hours", Hours: 1},
	} {
		got, err := ParseRule(r.Words())
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Errorf("%+v → %q → %+v, %v", r, r.Words(), got, err)
		}
	}
	once := Rule{Kind: "once", At: "2026-12-24T18:00:00+02:00"}
	if got := once.Words(); got != "once 2026-12-24 18:00" {
		t.Errorf("once words: %q", got)
	}
	once.At = "2028-01-01T10:30:45+02:00"
	if got := once.Words(); got != "once 2028-01-01 10:30:45" {
		t.Errorf("lost seconds in %q", got)
	}
}

func TestRuleRejectsInvalidSeconds(t *testing.T) {
	for _, text := range []string{"once 2028-01-01T10:30:99", "once 2028-01-01 10:30:60", "daily 10:30:45", "mon 10:30:45"} {
		if got, err := ParseRule(text); err == nil {
			t.Errorf("accepted %q as %+v", text, got)
		}
	}
}
