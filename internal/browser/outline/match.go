package outline

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseNum reads what a model sends for "element 7": 7, "7", "[7]",
// "7." or " [7] ". It reports false for anything that is not a number,
// which is then taken as a label.
func ParseNum(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) && x > 0 {
			return int(x), true
		}
	case int:
		return x, x > 0
	case string:
		s := strings.TrimSpace(x)
		s = strings.TrimSuffix(strings.Trim(s, "[]()"), ".")
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}

// normLabel is the forgiving form of a label: case, surrounding space
// and quotes, runs of space, and the colon or asterisk forms end with
// ("Email:", "Name *") do not matter.
func normLabel(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	s = strings.Trim(s, "\"'`“”")
	s = strings.TrimRight(s, " :*")
	return strings.TrimSpace(s)
}

func kindOK(kinds []string, k string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, x := range kinds {
		if x == k {
			return true
		}
	}
	return false
}

// MatchLabel finds the one listed element a label means. It tries, in
// this order and stopping at the first that matches anything: the same
// label, a label starting with it, a label containing it, a label
// contained in it ("the Name field"). One match is the answer; several
// are returned as candidates, so that the caller can ask for the
// number instead of guessing.
func MatchLabel(items []Item, want string, kinds ...string) (Item, []Item) {
	w := normLabel(want)
	if w == "" {
		return Item{}, nil
	}
	tests := []func(l string) bool{
		func(l string) bool { return l == w },
		func(l string) bool { return strings.HasPrefix(l, w) },
		func(l string) bool { return strings.Contains(l, w) },
		// as whole words: "Postcode" does not mean the field "Code"
		func(l string) bool { return len(l) >= 3 && strings.Contains(" "+w+" ", " "+l+" ") },
	}
	for _, test := range tests {
		var m []Item
		for _, it := range items {
			if l := normLabel(it.Name); l != "" && kindOK(kinds, it.Kind) && test(l) {
				m = append(m, it)
			}
		}
		if len(m) == 1 {
			return m[0], nil
		}
		if len(m) > 1 {
			return Item{}, m
		}
	}
	return Item{}, nil
}

// Candidates renders ambiguous matches for an error text.
func Candidates(items []Item) string {
	var c []string
	for _, it := range items {
		c = append(c, fmt.Sprintf("[%d] %s %q", it.Num, it.Kind, it.Name))
	}
	return strings.Join(c, ", ")
}
