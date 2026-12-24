package workspace

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// A refusal says which rule kept a file from the model. The rule is short
// enough to count in a listing; the detail is the sentence for one file.
// Neither may quote the file's text.
type refusal struct{ rule, detail string }

const (
	ruleMissing = "missing"
	ruleName    = "protected name"
)

func (r *refusal) String() string { return denied + r.detail }

const denied = "Unavailable: "

func protectedName(part string) *refusal {
	return &refusal{ruleName, fmt.Sprintf("%q is a protected name (credentials and private configuration are never opened)", part)}
}

var private = regexp.MustCompile(`(?i)^(\.git|\.ssh|\.gnupg|\.aws|\.azure|\.kube|\.docker|\.config|\.password-store|\.netrc|\.npmrc|\.pypirc|\.env(rc|\..*)?|\.git-credentials|\.authinfo.*|\.mozilla|\.local|\.kdbx|id_(rsa|dsa|ecdsa|ed25519).*|.*\.(key|pem|p12|pfx|kdbx|jks|gpg|age))$`)

// credentialName is a file or directory called after what it may store.
// Source files are often called so as well (token.go, tokens.css), so for
// those the text decides, see credentialText.
var credentialName = regexp.MustCompile(`(?i)(credentials?|secrets?|passwords?|api[_-]?key|tokens?)(\..*)?$`)

// Shell, SQL, Terraform and Markdown are left out on purpose: a secrets.sh
// or passwords.md is as likely a store of secrets as it is a program.
var sourceFile = regexp.MustCompile(`(?i)\.(go|c|h|cc|cpp|cxx|hh|hpp|cs|java|kt|kts|swift|m|rs|py|pyi|rb|php|pl|pm|lua|js|jsx|mjs|cjs|ts|tsx|mts|cts|vue|svelte|css|scss|sass|less|html?|dart|ex|exs|erl|hs|ml|scala|clj|zig|proto)$`)

func blockedPart(part string) bool {
	return private.MatchString(part) || credentialName.MatchString(part) && !sourceFile.MatchString(part)
}

func blocked(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if blockedPart(part) {
			return true
		}
	}
	return false
}

var (
	keyMaterial = regexp.MustCompile(`(?i)-----BEGIN [^-]*PRIVATE KEY-----|\b(sk-[a-zA-Z0-9_-]{20,}|gh[pousr]_[a-zA-Z0-9]{20,}|AKIA[A-Z0-9]{16})`)
	// assignment captures what a line gives to a credential's name.
	assignment = regexp.MustCompile(`(?im)^\s*(?:export\s+)?[\w.-]*(?:password|api[_-]?key|access[_-]?token|secret)[ \t]*(?::=|[:=])[ \t]*(.*)$`)
	// credentialText is the stricter rule for a source file with a
	// credential name: such a word anywhere in the line, up to the sign.
	// What follows is judged like any other value.
	credentialText = regexp.MustCompile("(?i)(?:pass(?:word|wd|phrase)?|pwd|api[_-]?key|token|secret|credential)s?[\"'`]?(?:\\s+[\\w.\\[\\]*]+)?\\s*(?::=|=>|[:=])")

	// nested is a key with a value of its own. A lone = at the end is the
	// padding of a base64 value instead.
	nested = regexp.MustCompile(`^(?:- )?[\w."'-]+(?:\s*:(?:\s|$)|\s+=(?:\s|$)|=\s+\S)`)
	// valueKey is a key of a nested mapping that holds the value after all.
	valueKey = regexp.MustCompile(`^(?:value|default|plain|text|data)["']?\s*[:=]\s*`)
	// statement is a next line in source code that is not the value: a sign
	// with nothing behind it was a label or the end of a header.
	statement = regexp.MustCompile(`^(?:return|case|default|if|else|elif|for|while|switch|try|raise|throw|break|continue|pass|def|class|func|function|var|let|const)\b|^[})\]]`)
	// goesOn is a line that cannot end there, joins a line that cannot
	// begin there.
	goesOn = regexp.MustCompile(`(?:[=+\\?:]|\|\||\bor|\belse|\bif)$`)
	joins  = regexp.MustCompile(`^(?:[?:+.]|\|\||or\b|if\b|else\b)`)
)

// textRefusal checks a file's whole text, for reading and for writing.
func textRefusal(name, s string) *refusal {
	if len(s) > maxFile {
		return tooLarge
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return &refusal{"binary or not UTF-8", "binary or not UTF-8 text"}
	}
	if at := keyMaterial.FindStringIndex(s); at != nil {
		return secretAt(s, at[0], "holds what looks like a private key or an access key")
	}
	source := sourceFile.MatchString(name)
	inText := embedded(s, source)
	for _, m := range assignment.FindAllStringSubmatchIndex(s, -1) {
		code := source && !inText(m[2])
		if literal(assigned(s, m[2], maxFile, code), code) {
			return secretAt(s, m[2], "gives a literal value to a password, key or secret")
		}
	}
	if !source || !credentialName.MatchString(path.Base(name)) {
		return nil
	}
	for _, m := range credentialText.FindAllStringIndex(s, -1) {
		// Bounded, or one long line with many such words takes minutes.
		if literal(assigned(s, m[1], 128, true), true) {
			return secretAt(s, m[1], "gives a literal value to a password, key or token")
		}
	}
	return nil
}

func secretAt(s string, at int, what string) *refusal {
	return &refusal{"possible secret in the text", fmt.Sprintf("line %d %s", strings.Count(s[:at], "\n")+1, what)}
}

// assigned is the value that begins at start: the rest of the line, and the
// lines that belong to the same expression, since formatters wrap long ones.
// limit is for one line.
func assigned(s string, start, limit int, source bool) string {
	value := ""
	for i := range 8 {
		line, _, more := strings.Cut(s[start:min(len(s), start+limit)], "\n")
		at := start
		start += len(line) + 1
		line = strings.TrimSpace(line)
		if source && value == "" {
			line = withoutComment(line)
		}
		switch {
		case i == 0 || value == "" && line == "":
			value = line
		case value == "" && nested.MatchString(line):
			return nestedValue(s, at, limit)
		case value == "" && source && statement.MatchString(line):
			return ""
		case value == "" || unclosed(value) || goesOn.MatchString(value) || joins.MatchString(line):
			value = strings.TrimSpace(value + " " + line)
			if source {
				value = withoutComment(value)
			}
		default:
			return value
		}
		if !more {
			break
		}
	}
	return value
}

// withoutComment drops the comment that ends a line of source code, or the
// expression would seem to end there too. One within brackets stays: it is
// no end, and a secret that was commented out is still one.
func withoutComment(value string) string {
	depth := 0
	for i := 0; i < len(value); i++ {
		switch c := value[i]; c {
		case '"', '\'', '`':
			i = closingQuote(value, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}', ',', ';':
			if depth == 0 {
				return value // the expression ended before
			}
			if c == ')' || c == ']' || c == '}' {
				depth--
			}
		case '#', '/':
			if depth == 0 && (i == 0 || value[i-1] == ' ') && (c == '#' || strings.HasPrefix(value[i:], "//")) {
				return strings.TrimSpace(value[:i])
			}
		}
	}
	return value
}

// nestedValue looks into a mapping under a credential's name. Most describe
// it (type, description); a key such as "value" holds it. The mapping ends
// with a line that is indented less than its first one.
func nestedValue(s string, start, limit int) string {
	indent := -1
	for range 8 {
		line, _, more := strings.Cut(s[start:min(len(s), start+limit)], "\n")
		text := strings.TrimLeft(line, " \t")
		if text != "" {
			if indent < 0 {
				indent = len(line) - len(text)
			} else if len(line)-len(text) < indent {
				return ""
			}
		}
		if key := valueKey.FindString(text); key != "" {
			return strings.TrimSpace(text[len(key):])
		}
		start += len(line) + 1
		if !more {
			break
		}
	}
	return ""
}

// unclosed reports a call or a list that goes on in the next line. An
// object does not count: its keys have values of their own.
func unclosed(value string) bool {
	depth := 0
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '"', '\'', '`':
			i = closingQuote(value, i)
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		}
	}
	return depth > 0
}

var (
	longText = regexp.MustCompile("(?s)`[^`]*`|\"\"\".*?\"\"\"|'''.*?'''")
	heredoc  = regexp.MustCompile(`<<[<~-]?\s*["']?([A-Za-z_]\w*)["']?[^\n]*\n`)
)

// embedded finds the texts of several lines in source code. A piece of
// configuration in one needs no quotes for its values.
func embedded(s string, source bool) func(at int) bool {
	var long, spans [][]int
	if source {
		long = longText.FindAllStringIndex(s, -1)
		for _, m := range heredoc.FindAllStringSubmatchIndex(s, 64) {
			end := regexp.MustCompile(`(?m)^\s*` + s[m[2]:m[3]] + `\b`).FindStringIndex(s[m[1]:])
			if end != nil {
				spans = append(spans, []int{m[0], m[1] + end[0]})
			}
		}
	}
	inside := func(span []int, at int) bool {
		return span[0] < at && at < span[1] && strings.Contains(s[span[0]:at], "\n")
	}
	return func(at int) bool {
		// The long texts are in order and there can be very many: only the
		// last one that begins before at can hold it.
		n := sort.Search(len(long), func(i int) bool { return long[i][0] >= at })
		return n > 0 && inside(long[n-1], at) || slices.ContainsFunc(spans, func(span []int) bool { return inside(span, at) })
	}
}
