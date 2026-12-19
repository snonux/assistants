package themes

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strconv"
	"testing"
)

// fixture is testdata/themes.json, the one definition of the themes.
type fixture struct {
	Roles        []string `json:"roles"`
	DefaultLight string   `json:"default_light"`
	DefaultDark  string   `json:"default_dark"`
	Themes       []struct {
		Name, Label, Base string
		Colors            map[string]string
	} `json:"themes"`
}

func load(t *testing.T) fixture {
	t.Helper()
	data, err := os.ReadFile("../../testdata/themes.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// colorsOf turns the struct into the fixture's map: the JSON names of
// the roles are the field names in snake case.
func colorsOf(c Colors) map[string]string {
	return map[string]string{
		"background": c.Background, "surface": c.Surface, "raised": c.Raised, "text": c.Text, "muted": c.Muted,
		"border": c.Border, "accent": c.Accent, "accent_text": c.AccentText, "user_bubble": c.UserBubble,
		"bot_bubble": c.BotBubble, "code": c.Code, "link": c.Link, "success": c.Success, "warning": c.Warning,
		"danger": c.Danger, "selection": c.Selection,
	}
}

func TestTableIsTheFixture(t *testing.T) {
	f := load(t)
	if len(f.Themes) != len(All) {
		t.Fatalf("%d themes in the fixture, %d in the table", len(f.Themes), len(All))
	}
	if f.DefaultLight != DefaultLight || f.DefaultDark != DefaultDark {
		t.Errorf("defaults: %s, %s", f.DefaultLight, f.DefaultDark)
	}
	for i, want := range f.Themes {
		got := All[i]
		if got.Name != want.Name || got.Label != want.Label || got.Base != want.Base {
			t.Errorf("theme %d: %s/%s/%s, the fixture has %s/%s/%s", i, got.Name, got.Label, got.Base, want.Name, want.Label, want.Base)
		}
		if len(want.Colors) != len(f.Roles) {
			t.Errorf("%s: %d colours for %d roles", want.Name, len(want.Colors), len(f.Roles))
		}
		if !reflect.DeepEqual(colorsOf(got.Colors), want.Colors) {
			t.Errorf("%s: the colours differ from the fixture", want.Name)
		}
	}
}

func luminance(hex string) float64 {
	part := func(i int) float64 {
		n, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		c := float64(n) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*part(1) + 0.7152*part(3) + 0.0722*part(5)
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

// TestContrast holds every theme of the fixture to WCAG AA: text on
// every ground it is written on, muted text and the signal colours at
// 3:1, the accent with its text, links as text.
func TestContrast(t *testing.T) {
	for _, th := range load(t).Themes {
		c := th.Colors
		need := func(fg, bg string, least float64) {
			if got := contrast(c[fg], c[bg]); got < least {
				t.Errorf("%s: %s on %s is %.2f, below %.1f", th.Name, fg, bg, got, least)
			}
		}
		for _, bg := range []string{"background", "surface", "raised", "user_bubble", "bot_bubble", "code", "selection"} {
			need("text", bg, 4.5)
		}
		for _, bg := range []string{"background", "surface"} {
			need("muted", bg, 3)
			need("link", bg, 4.5)
			for _, fg := range []string{"accent", "success", "warning", "danger"} {
				need(fg, bg, 3)
			}
		}
		need("accent_text", "accent", 4.5)
	}
}

func TestValid(t *testing.T) {
	if !Valid("system") || !Valid("cyber") || Valid("nope") || Valid("") {
		t.Error("Valid")
	}
	if !ValidFor("paper", "light") || ValidFor("paper", "dark") || ValidFor("system", "light") {
		t.Error("ValidFor")
	}
	if len(Names()) < 12 {
		t.Errorf("only %d themes", len(Names()))
	}
}

func TestChoice(t *testing.T) {
	plain := Choice{}.Normal()
	if !plain.Plain() || plain.Theme != "system" || plain.Label() != "System (Light / Dark)" {
		t.Errorf("the default: %+v %s", plain, plain.Label())
	}
	mine := Choice{Theme: "system", Light: "paper", Dark: "midnight"}
	if mine.Plain() || mine.Resolve(false).Name != "paper" || mine.Resolve(true).Name != "midnight" {
		t.Errorf("system with two themes: %+v", mine)
	}
	if got := (Choice{Theme: "cyber", Light: "midnight"}).Normal(); got.Light != "light" || got.Resolve(false).Name != "cyber" {
		t.Errorf("a dark theme for the light half: %+v", got)
	}
}

func TestParse(t *testing.T) {
	now := Choice{}.Normal()
	for arg, want := range map[string]Choice{
		"cyber":                 {Theme: "cyber", Light: "light", Dark: "dark"},
		"Solarized Dark":        {Theme: "solarized-dark", Light: "light", Dark: "dark"},
		"retro":                 {Theme: "retro-future", Light: "light", Dark: "dark"},
		"system":                {Theme: "system", Light: "light", Dark: "dark"},
		"system paper midnight": {Theme: "system", Light: "paper", Dark: "midnight"},
	} {
		if got, err := Parse(arg, now); err != nil || got != want {
			t.Errorf("%q: %+v %v", arg, got, err)
		}
	}
	for _, bad := range []string{"neon", "system midnight paper", "system paper"} {
		if _, err := Parse(bad, now); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
