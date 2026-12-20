// Package secrettext masks recognized copies of a saved credential in text.
package secrettext

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const mask = "••••••"

// Redactor recognizes literal, case-folded and common escaped forms of
// passwords. Its patterns are compiled once for each response.
type Redactor struct {
	literals []string
	patterns []*regexp.Regexp
}

func New(secrets []string) Redactor {
	var r Redactor
	for _, secret := range secrets {
		if len(secret) < 4 {
			continue
		}
		r.literals = append(r.literals, secret)
		if p, err := regexp.Compile(pattern(secret)); err == nil {
			r.patterns = append(r.patterns, p)
		}
	}
	return r
}

func pattern(secret string) string {
	quoted, _ := json.Marshal(secret)
	forms := []string{string(quoted[1 : len(quoted)-1]), url.QueryEscape(secret), url.PathEscape(secret), secret}
	for i := range forms {
		forms[i] = regexp.QuoteMeta(forms[i])
	}
	var parts []string
	for _, c := range secret {
		if !unicode.IsSpace(c) {
			parts = append(parts, regexp.QuoteMeta(string(c)))
		}
	}
	if len(parts) >= 4 {
		// Browser results may still mark each line as untrusted here.
		forms = append(forms, strings.Join(parts, "[[:space:]\\p{Z}\\x{E000}]*"))
	}
	return "(?i)" + strings.Join(forms, "|")
}

func (r Redactor) Text(text string) string {
	for _, p := range r.patterns {
		text = p.ReplaceAllString(text, mask)
	}
	// Keep literal coverage if a password is too large to compile.
	for _, secret := range r.literals {
		text = strings.ReplaceAll(text, secret, mask)
	}
	return text
}

var jsonString = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"")

// JSON masks each string separately so punctuation, boolean fields and
// other protocol tokens remain valid.
func (r Redactor) JSON(raw json.RawMessage) json.RawMessage {
	if !json.Valid(raw) {
		return nil
	}
	return jsonString.ReplaceAllFunc(raw, func(token []byte) []byte {
		var before string
		if json.Unmarshal(token, &before) != nil {
			return token
		}
		after := r.Text(before)
		if before == after {
			return token
		}
		encoded, _ := json.Marshal(after)
		return encoded
	})
}
