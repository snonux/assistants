package workspace

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	// placeholder is a value that comes from elsewhere: ${VAR}, $VAR,
	// $(command), {{ template }}, <your-key>. ${VAR:-default} is not one,
	// since the default may be the secret.
	placeholder = regexp.MustCompile(`\$?\{\{[^{}]*\}\}|\$\{[\w.]+(?::?\?[^{}]*|:?-)?\}|\$\([^()]*\)|\$(?:[A-Z_][A-Z0-9_]*|[a-z_]+)\b|<(?:[a-z _-]+|[A-Z _-]+)>`)
	// fallback is the default within a template, where quotes may stand
	// inside of quotes, and spoken a text that a command only passes on.
	fallback = regexp.MustCompile("(?:\\bdefault\\s*\\(?|\\|\\|)\\s*\\\\?[\"'`][^\\s\"'`]{6,}")
	spoken   = regexp.MustCompile(`\$\([^()$]*(?:\becho\b|\bprintf\b|<<<)[^()$]*\)`)
	// lookupName is a text that says where a secret is: "access_token",
	// "SERVICE_KEY", "secret.txt", "Password:". It is made of plain words:
	// real keys begin with "key-" or "secret_" too. It is excused only as
	// the first argument of a call or as an index.
	lookupName = regexp.MustCompile(`^(?:[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+|(?:[a-z]+[_./:-]+|[./]+)*(?:` + credentialWord + `)s?(?:[_./:-]+[a-z]+)*:?|Password:?|[a-z]+(?:Password|Token|Secret|Key))$`)
	// conversion is a call that takes the secret itself.
	conversion = regexp.MustCompile(`(?:\b(?:byte|rune|string|str|bytes|String|Secret(?:Str|Bytes|String)?)|Buffer\.from|::from)$`)
	// withDefault is a call whose further arguments are defaults, whatever
	// the first one is. Of others that is not known:
	// get(section, "access_token") has the name second.
	withDefault = regexp.MustCompile(`(?i)(?:getenv|lookup_?env|\bor|OrDefault|or_default|OrElse|coalesce|\bnvl|if_?null|fallback)$`)
	typeName    = regexp.MustCompile(`^(?:string|number|integer|boolean|buffer|object)$`)
	number      = regexp.MustCompile(`^(?:0x[0-9a-fA-F]{6,}|\d{6,})\b`)
	unquoted    = regexp.MustCompile(`^[^\s"']\S{5,}`)
	comment     = regexp.MustCompile(`\s(?:#|//).*$`)
	// call is a call in a file that is not source code. Its arguments are
	// quoted or missing: Tr0ub4dor(3) is a password.
	call = regexp.MustCompile("^[\\w.]+\\((?:\\s*[\"'][^\"']*[\"']\\s*,?)*\\)$")
	// symbol is a type or a reference in files that are not source code:
	// a snippet in a document, a schema, Terraform.
	symbol = regexp.MustCompile(`^(?:(?:string|str|number|integer|boolean|bytes|buffer)(?:\[\])?(?:\s*\|.*)?|(?:var|local|data|module|process\.env|os\.environ)[.\[][\w.\[\]"']+)$`)
)

const credentialWord = `password|passwd|passphrase|pwd|api[_-]?key|key|token|secret|credential`

// literal reports whether value holds a secret itself, instead of naming a
// type, a call or a variable that does. In source code only a quoted text
// or a long number is a literal; a configuration file needs no quotes.
//
// In doubt it is a secret. A rule that lists the forms a literal can have
// misses the next one (aws.String("..."), env ?: "..."), so every quoted
// text counts, and the exceptions are few and match the whole text:
// generated passwords contain "(ab)" and "$word" too.
func literal(value string, source bool) bool {
	if source && strings.HasPrefix(value, "=") {
		return false // password == "...", a comparison
	}
	if fallback.MatchString(value) || spoken.MatchString(value) {
		return true
	}
	if reference(strings.Trim(value, "\"'` \t;,")) {
		return false
	}
	for _, q := range quotedTexts(value) {
		if q.secret() {
			return true
		}
	}
	if source {
		return number.MatchString(value)
	}
	value = strings.TrimRight(comment.ReplaceAllString(value, ""), " \t;,")
	return unquoted.MatchString(value) && !symbol.MatchString(value) && !call.MatchString(value) && !reference(value)
}

// reference reports whether text consists of placeholders and the signs
// between them.
func reference(text string) bool {
	rest := placeholder.ReplaceAllString(text, "")
	return rest != text && !strings.ContainsFunc(rest, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// quotedText is one literal of a value. A call or an index may only name
// the secret with it (lookup), but what follows such a name is a default,
// where even a sentence counts.
type quotedText struct {
	text             string
	lookup, fallback bool
}

func (q quotedText) secret() bool {
	if reference(q.text) || typeName.MatchString(q.text) {
		return false
	}
	first, _, sentence := strings.Cut(q.text, " ")
	if q.lookup && (sentence || lookupName.MatchString(q.text)) {
		return false // input("Enter the password"), get("password")
	}
	if q.fallback {
		first = q.text
	}
	return len(strings.TrimSpace(first)) >= 6
}

// quotedTexts finds the literals of a value. The value ends with the comma,
// semicolon, bracket or comment that ends its expression.
func quotedTexts(value string) (found []quotedText) {
	var open []bracket
	for i := 0; i < len(value); i++ {
		switch c := value[i]; c {
		case '"', '\'', '`':
			end := closingQuote(value, i)
			q := quotedText{text: value[i+1 : end]}
			if n := len(open) - 1; n >= 0 {
				if open[n].arguments {
					q.fallback = open[n].afterName(value)
					q.lookup = !q.fallback && !strings.HasSuffix(strings.TrimRight(value[:i], " "), "=")
				}
				open[n].named, open[n].quoted = true, true
			}
			found = append(found, q)
			i = end
		case '(', '[', '{':
			open = append(open, bracket{arguments: takesArguments(value[:i], c), opens: i, comma: i})
		case ')', ']', '}':
			if len(open) == 0 {
				return found
			}
			quoted := open[len(open)-1].quoted
			open = open[:len(open)-1]
			if n := len(open) - 1; n >= 0 && quoted {
				open[n].quoted = true // or(getenv("NAME"), "...")
			}
		case ',', ';':
			if len(open) == 0 {
				return found
			}
			open[len(open)-1].next(value, i)
		case '#', '/':
			if len(open) == 0 && i > 0 && value[i-1] == ' ' && (c == '#' || strings.HasPrefix(value[i:], "//")) {
				return found
			}
		}
	}
	return found
}

// bracket is an open one while the literals of a value are looked for.
type bracket struct {
	arguments bool // of a call, an index or an object
	quoted    bool // a text was seen, maybe in brackets of its own
	named     bool // the secret has its name: a text that follows is a default
	opens     int  // where it is
	comma     int  // where the last comma is, or opens
}

// next is told of the comma that ends an argument.
func (b *bracket) next(value string, comma int) {
	b.named = b.named || b.quoted || constant(strings.TrimSpace(value[b.comma+1:comma]))
	b.comma = comma
}

// afterName reports whether a text at this place is a default. The name of
// the function is only looked at here, since one line can have very many
// commas without a text.
func (b *bracket) afterName(value string) bool {
	return b.named || b.comma > b.opens && value[b.opens] == '(' && withDefault.MatchString(value[max(0, b.opens-32):b.opens])
}

// constant reports an argument that names the secret without being a text:
// get(ENV_NAME, "..."), get(names.DB_PASSWORD, "...").
func constant(argument string) bool {
	name := argument[strings.LastIndexAny(argument, ".:")+1:]
	return len(name) >= 3 && name[0] >= 'A' && name[0] <= 'Z' &&
		strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == ""
}

// closingQuote is the index of the quote that ends the text begun at start,
// or the end of the value. Another kind of quote is part of the text.
func closingQuote(value string, start int) int {
	for i := start + 1; i < len(value); i++ {
		switch value[i] {
		case '\\':
			i++
		case value[start]:
			return i
		}
	}
	return len(value)
}

// takesArguments tells a call, an index and an object from what only wraps
// a literal: brackets around it, a list, a conversion.
func takesArguments(before string, bracket byte) bool {
	if bracket == '{' {
		return !strings.Contains(before, "[]") // []string{"..."} is a list
	}
	if before == "" || !isWord(before[len(before)-1]) && !strings.HasSuffix(before, ")") && !strings.HasSuffix(before, "]") {
		return false
	}
	return bracket == '[' || !conversion.MatchString(before[max(0, len(before)-32):])
}

func isWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
