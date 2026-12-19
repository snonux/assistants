package themes

import (
	"errors"
	"fmt"
	"strings"
)

// System is the choice that follows the device: no theme of its own,
// but the person's light theme by day and their dark one by night.
const System = "system"

// The themes "system" uses unless the person chose others: the look
// from before there were themes.
const (
	DefaultLight = "light"
	DefaultDark  = "dark"
)

// Find is the theme of a name; false when there is none.
func Find(name string) (Theme, bool) {
	for _, t := range All {
		if t.Name == name {
			return t, true
		}
	}
	return Theme{}, false
}

// Valid reports whether name can be a stored choice: "system" or a theme.
func Valid(name string) bool {
	_, ok := Find(name)
	return ok || name == System
}

// ValidFor reports whether name is a theme of the base ("light" or
// "dark"): what "system" may use for it.
func ValidFor(name, base string) bool {
	t, ok := Find(name)
	return ok && t.Base == base
}

// Names lists the names of the themes, in the pickers' order.
func Names() []string {
	names := make([]string, len(All))
	for i, t := range All {
		names[i] = t.Name
	}
	return names
}

// Choice is what a person chose: "system" or a theme, and the two
// themes "system" uses for a light and for a dark device.
type Choice struct {
	Theme, Light, Dark string
}

// Normal fills what is empty or unknown with the defaults: "system",
// and the look from before there were themes for each half.
func (c Choice) Normal() Choice {
	if !Valid(c.Theme) {
		c.Theme = System
	}
	if !ValidFor(c.Light, "light") {
		c.Light = DefaultLight
	}
	if !ValidFor(c.Dark, "dark") {
		c.Dark = DefaultDark
	}
	return c
}

// Plain reports whether the choice is "system" with the two default
// themes: the look a client had before there were themes.
func (c Choice) Plain() bool {
	c = c.Normal()
	return c.Theme == System && c.Light == DefaultLight && c.Dark == DefaultDark
}

// Resolve is the theme the choice means on a device that is dark or
// light right now.
func (c Choice) Resolve(deviceDark bool) Theme {
	c = c.Normal()
	name := c.Theme
	if name == System {
		name = c.Light
		if deviceDark {
			name = c.Dark
		}
	}
	t, _ := Find(name)
	return t
}

// Label names the choice: "Cyber", "System (Paper / Midnight)".
func (c Choice) Label() string {
	c = c.Normal()
	if c.Theme != System {
		t, _ := Find(c.Theme)
		return t.Label
	}
	l, _ := Find(c.Light)
	d, _ := Find(c.Dark)
	return "System (" + l.Label + " / " + d.Label + ")"
}

// key is a name or a label as it is typed: lower case, dashes for spaces.
func key(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), "-")
}

// Named finds a theme by what was typed: its name, its label, or the
// start of either ("solarized d").
func Named(word string) (Theme, bool) {
	w := key(word)
	if w == "" {
		return Theme{}, false
	}
	for _, t := range All {
		if t.Name == w || key(t.Label) == w {
			return t, true
		}
	}
	for _, t := range All {
		if strings.HasPrefix(t.Name, w) || strings.HasPrefix(key(t.Label), w) {
			return t, true
		}
	}
	return Theme{}, false
}

// Parse reads the words after /theme: a theme, "system", or "system
// <light theme> <dark theme>". The error is the sentence to show.
func Parse(arg string, now Choice) (Choice, error) {
	now = now.Normal()
	words := strings.Fields(arg)
	if len(words) == 0 || strings.ToLower(words[0]) != System {
		t, ok := Named(arg)
		if !ok {
			return now, fmt.Errorf("there is no theme %q; the themes: %s", arg, strings.Join(Names(), ", "))
		}
		now.Theme = t.Name
		return now, nil
	}
	if len(words) == 1 {
		now.Theme = System
		return now, nil
	}
	light, _ := Named(words[1])
	var dark Theme
	if len(words) > 2 {
		dark, _ = Named(words[2])
	}
	if light.Base != "light" || dark.Base != "dark" {
		return now, errors.New(`after "system" come a light theme and a dark theme, for example: /theme system paper midnight`)
	}
	return Choice{Theme: System, Light: light.Name, Dark: dark.Name}, nil
}
