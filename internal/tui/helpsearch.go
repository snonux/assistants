package tui

import (
	"slices"
	"sort"
	"strings"
	"unicode"
)

// The search of the help. The web UI and the Android app have the same
// rules, and testdata/help_search.json holds the three to one result.
//
// It is not the plain "these letters in this order" of the switcher
// (fuzzyScore): the help is made of sentences, and in a sentence almost
// any few letters occur in some order. Here a typed word is held
// against one word of the text at a time.

// What a typed word is worth by how it fits a word of the text.
const (
	fitWhole    = 100
	fitStart    = 80
	fitInside   = 60
	fitJoined   = 50 // "newchat" for "new chat"
	fitTypo     = 40
	fitLetters  = 20 // "kbd" for "keyboard"
	strongTimes = 3  // in the command or key itself, not in what is said about it
	// Beside a good match one that is this many times worse is noise.
	noiseTimes = 5
)

// helpScore says how well a topic fits what was typed; 0: not at all.
// Every typed word must be found somewhere.
func helpScore(query, strong, weak string) int {
	words := searchWords(query)
	if len(words) == 0 {
		return signScore(strings.TrimSpace(query), strong, weak)
	}
	sum := 0
	for _, q := range words {
		best := max(strongTimes*fieldFit(q, strong), fieldFit(q, weak))
		if best == 0 {
			return 0
		}
		sum += best
	}
	return sum
}

// signScore is for what has no letter or digit in it: a key such as ↑.
func signScore(sign, strong, weak string) int {
	switch {
	case strings.Contains(strong, sign): // also when nothing was typed
		return strongTimes * fitWhole
	case strings.Contains(weak, sign):
		return fitWhole
	}
	return 0
}

// searchWords are the words of a text in lower case; what is neither a
// letter nor a digit only separates them ("Ctrl-K", "ctrl+k").
func searchWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// fieldFit is the best fit of a typed word in a text.
func fieldFit(q, text string) int {
	words, best := searchWords(text), 0
	for _, w := range words {
		best = max(best, wordFit([]rune(q), []rune(w)))
	}
	if len([]rune(q)) >= 5 && strings.Contains(strings.Join(words, ""), q) {
		best = max(best, fitJoined)
	}
	return best
}

// wordFit compares a typed word with one word of the text. The looser
// ways need a few letters and the same first one: of short words nearly
// all are alike.
func wordFit(q, w []rune) int {
	switch {
	case slices.Equal(q, w):
		return fitWhole
	case strings.HasPrefix(string(w), string(q)):
		return fitStart
	case len(q) < 3:
		return 0
	case strings.Contains(string(w), string(q)):
		return fitInside
	case q[0] != w[0]:
		return 0
	case len(q) >= 4 && startDistance(q, w) <= 1+len(q)/8:
		return fitTypo
	case len(w) <= 3*len(q) && lettersInOrder(q, w):
		return fitLetters
	}
	return 0
}

// startDistance is how many typing mistakes (a letter wrong, missing,
// too many, or two exchanged) lie between q and the start of w it is
// most like: the word may not be finished yet.
func startDistance(q, w []rune) int {
	var before []int
	row := make([]int, len(w)+1) // the start of w itself: j letters missing
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(q); i++ {
		next := make([]int, len(w)+1)
		next[0] = i
		for j := 1; j <= len(w); j++ {
			wrong := 1
			if q[i-1] == w[j-1] {
				wrong = 0
			}
			next[j] = min(row[j]+1, next[j-1]+1, row[j-1]+wrong)
			if i > 1 && j > 1 && q[i-1] == w[j-2] && q[i-2] == w[j-1] {
				next[j] = min(next[j], before[j-2]+1)
			}
		}
		before, row = row, next
	}
	return slices.Min(row)
}

// lettersInOrder: w has the letters of q, others between them.
func lettersInOrder(q, w []rune) bool {
	at := 0
	for _, r := range w {
		if at < len(q) && r == q[at] {
			at++
		}
	}
	return at == len(q)
}

// searchHelp returns the rows of the help that fit, best first; of
// equally good ones the order of the list decides.
func searchHelp(items []pickItem, query string) []pickItem {
	type scored struct {
		it    pickItem
		score int
	}
	var all []scored
	best := 0
	for _, it := range items {
		if s := helpScore(query, it.label+" "+it.names, it.desc+" "+it.about); s > 0 {
			all, best = append(all, scored{it, s}), max(best, s)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	var out []pickItem
	for _, s := range all {
		if s.score*noiseTimes >= best {
			out = append(out, s.it)
		}
	}
	return out
}
