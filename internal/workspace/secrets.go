package workspace

import (
	"fmt"
	"path"
	"regexp"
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
	// goesOn is a line that cannot end there, and wrapped a next line in
	// source code that is a value: a literal, perhaps within a call.
	goesOn  = regexp.MustCompile(`(?:[(=\[+\\]|\|\||\?\?|\?:|\bor)$`)
	wrapped = regexp.MustCompile("^[^\\s\"'`]*[\"'`(]")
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
		if literal(assigned(s, m[2], maxFile, source), source) {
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

// assigned is the value that begins at start. When its line ends after the
// sign, a bracket or an operator, the next line belongs to it: formatters
// break long literals there. A next line with a key of its own is a nested
// mapping and not the value, and in source code neither is a statement.
func assigned(s string, start, limit int, source bool) string {
	value := ""
	for i := range 3 {
		line, _, more := strings.Cut(s[start:min(len(s), start+limit)], "\n")
		start += len(line) + 1
		line = strings.TrimSpace(line)
		if i > 0 && value == "" && line != "" && (nested.MatchString(line) || source && !wrapped.MatchString(line)) {
			return ""
		}
		value += line
		if !more || value != "" && !goesOn.MatchString(value) {
			break
		}
	}
	return value
}
