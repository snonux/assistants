package browser

import (
	"net/url"
	"testing"
)

func TestForcedConfirmationOmitsUnfamiliarFieldNames(t *testing.T) {
	u, err := url.Parse("https://example.org/settings?mode=basic")
	if err != nil {
		t.Fatal(err)
	}
	r := &heldReq{u: u, method: "POST", forceAsk: true}
	if names := summarize(r).OtherFields; len(names) != 0 {
		t.Fatal("a forced confirmation must omit unfamiliar field names")
	}
}

func TestSensitiveFieldNamesChecksDecodedNames(t *testing.T) {
	filled := []filledValue{{value: "private label", masked: true}}
	dummyForm := url.Values{"private label": {"enabled"}}.Encode()
	for _, tt := range []struct {
		name        string
		query       string
		contentType string
		body        string
		hold        bool
	}{
		{name: "query keys", query: dummyForm, hold: true},
		{name: "form keys", contentType: "application/x-www-form-urlencoded", body: dummyForm, hold: true},
		{name: "nested JSON keys", contentType: "application/json", body: `{"settings":{"private label":"enabled"}}`, hold: true},
		{name: "ordinary JSON keys", contentType: "application/json", body: `{"settings":{"theme":"private label"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			query, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			r := &heldReq{body: tt.body, ctype: tt.contentType}
			if got := r.sensitiveFieldNames(query, filled); got != tt.hold {
				t.Errorf("sensitive name = %t, want %t", got, tt.hold)
			}
		})
	}
}

func TestSensitiveFieldNameRequiresExplicitConfirmation(t *testing.T) {
	tab := &tab{
		policy: Policy{Mode: "ask"},
		filled: []filledValue{{value: "private label", masked: true}},
	}
	r := &heldReq{
		u:      &url.URL{Scheme: "https", Host: "example.org", Path: "/settings"},
		method: "POST",
		ctype:  "application/json",
		body:   `{"private label":"default"}`,
	}
	if !tab.wantsHold(r, true) || !r.forceAsk {
		t.Fatal("a sensitive field name must require explicit confirmation")
	}
	if names := summarize(r).OtherFields; len(names) != 0 {
		t.Fatal("the confirmation must omit unfamiliar field names")
	}
}
