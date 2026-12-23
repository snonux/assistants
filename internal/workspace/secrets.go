package workspace

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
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
	credentialText = regexp.MustCompile("(?i)(?:pass(?:word|wd|phrase)?|pwd|api[_-]?key|token|secret|credential)s?[\"'`]?(?:\\s+[\\w.\\[\\]*]+)?\\s*(?::=|=>|[:=])[ \\t]*")

	// placeholder is a value that comes from elsewhere: ${VAR}, $VAR,
	// $(command), {{ template }}, <your-key>. ${VAR:-default} is not one,
	// since the default may be the secret.
	placeholder = regexp.MustCompile(`\$?\{\{[^{}]*\}\}|\$\{[\w.]+(?::?\?[^{}]*|:?-)?\}|\$\([^()]*\)|\$(?:[A-Z_][A-Z0-9_]*|[a-z_]+)\b|<[\w -]+>`)
	// call is a call in a file that is not source code. Its arguments are
	// quoted or missing: Tr0ub4dor(3) is a password.
	call = regexp.MustCompile("^[\\w.]+\\((?:\\s*[\"'][^\"']*[\"']\\s*,?)*\\)$")
	// conversion wraps a literal without making it anything else.
	conversion = regexp.MustCompile(`(?:\[\](?:byte|rune)|\b(?:string|str|bytes|String|Secret(?:Str|Bytes|String)?|Buffer\.from))\(`)
	// envDefault is the fallback in getenv("NAME", "fallback"). Other calls
	// are not looked into: their arguments are mostly names.
	envDefault = regexp.MustCompile("(?i)env[\\w.]*\\([^()]*,\\s*[\"'`][^\\s\"'`]{6,}[\"'`]")
	// quoted captures a literal at the start of the value, after a type
	// (string = "..."), as a fallback (env || "...") or in a list.
	quoted   = regexp.MustCompile("^(?:[^\"'`,;]*(?:[^=!<>]=|\\|\\||\\?\\?|\\bor)\\s*|=\\s*)?(?:\\[\\][\\w.]*\\{\\s*|\\[\\s*|\\{\\s*)?[\"'`]([^\\s\"'`]{6,})")
	unquoted = regexp.MustCompile("^[^\\s\"'`]{6,}")
	number   = regexp.MustCompile(`^\d{6,}\b`)
	// symbol is a type or a reference in files that are not source code:
	// a snippet in a document, a schema, Terraform.
	symbol = regexp.MustCompile(`^(?:(?:string|str|number|integer|boolean|bytes|buffer)(?:\[\])?(?:\s*(?:\||#|//).*)?|(?:var|local|data|module|process\.env|os\.environ)[.\[][\w.\[\]"']+)$`)
	// nested is a key with a value of its own. A lone = at the end is the
	// padding of a base64 value instead.
	nested = regexp.MustCompile(`^(?:- )?[\w."'-]+(?:\s*:(?:\s|$)|\s+=(?:\s|$)|=\s+\S)`)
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
	for _, m := range assignment.FindAllStringSubmatchIndex(s, -1) {
		if literal(assigned(s, m[2], m[3]), source) {
			return secretAt(s, m[2], "gives a literal value to a password, key or secret")
		}
	}
	if !source || !credentialName.MatchString(path.Base(name)) {
		return nil
	}
	for _, m := range credentialText.FindAllStringIndex(s, -1) {
		// Bounded, or one long line with many such words takes minutes.
		line, _, _ := strings.Cut(s[m[1]:min(len(s), m[1]+128)], "\n")
		if literal(strings.TrimSpace(line), true) {
			return secretAt(s, m[1], "gives a literal value to a password, key or token")
		}
	}
	return nil
}

func secretAt(s string, at int, what string) *refusal {
	return &refusal{"possible secret in the text", fmt.Sprintf("line %d %s", strings.Count(s[:at], "\n")+1, what)}
}

// assigned is the value from start to end, or, when the line ends after the
// sign, the next line: formatters break long literals there. A next line
// with a key of its own is a nested mapping and not the value.
func assigned(s string, start, end int) string {
	value := strings.TrimSpace(s[start:end])
	if value != "" {
		return value
	}
	line, _, _ := strings.Cut(strings.TrimLeft(s[end:], " \t\r\n"), "\n")
	if nested.MatchString(line) {
		return ""
	}
	return strings.TrimSpace(line)
}

// literal reports whether value holds a secret itself, instead of naming a
// type, a call or a variable that does. In source code only a quoted value
// or a long number is a literal; a configuration file needs no quotes.
//
// A value is excused only as a whole. Generated passwords contain "(ab)"
// or "$word", so what looks like a reference inside a literal is part of it.
func literal(value string, source bool) bool {
	if source && strings.HasPrefix(value, "=") {
		return false // password == "...", a comparison
	}
	if reference(strings.Trim(value, "\"'` \t;,")) {
		return false // "${VAR:?with a message}" has spaces, which end a literal
	}
	if envDefault.MatchString(value) {
		return true
	}
	if m := quoted.FindStringSubmatch(withoutArguments(value)); m != nil {
		return !reference(m[1])
	}
	value = strings.TrimRight(value, " \t;,")
	if source {
		return number.MatchString(value)
	}
	return unquoted.MatchString(value) && !symbol.MatchString(value) && !call.MatchString(value) && !reference(value)
}

// reference reports whether text consists of placeholders and the signs
// between them.
func reference(text string) bool {
	rest := placeholder.ReplaceAllString(text, "")
	return rest != text && !strings.ContainsFunc(rest, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// withoutArguments drops what is in the parentheses of calls, where quoted
// texts are mostly names (get("password")). Parentheses inside a quoted
// text stay, and so does what a conversion wraps.
func withoutArguments(value string) string {
	if i := strings.IndexAny(value, "\"'`"); i > 0 {
		value = conversion.ReplaceAllString(value[:i], "") + value[i:]
	}
	var out strings.Builder
	depth, quote := 0, rune(0)
	for _, r := range value {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case strings.ContainsRune("\"'`", r):
			quote = r
		case r == '(':
			depth++
			continue
		case r == ')':
			depth = max(0, depth-1)
			continue
		}
		if depth == 0 {
			out.WriteRune(r)
		}
	}
	return out.String()
}
