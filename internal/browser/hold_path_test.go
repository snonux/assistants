package browser

import (
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"testing"
)

func TestDocumentRecognizesShortEncodedPathComponents(t *testing.T) {
	const label = "pen"
	filled := []filledValue{{value: label}}
	for _, encoded := range []string{
		base64.StdEncoding.EncodeToString([]byte(label)),
		hex.EncodeToString([]byte(label)),
	} {
		r := &heldReq{u: &url.URL{Path: "/settings/" + encoded}, resType: "Document"}
		if !blindRequest(r, filled) {
			t.Error("a short encoded label should be recognized as a complete path component")
		}
		r.u.Path = "/settings/ref-" + encoded + "-old"
		if blindRequest(r, filled) {
			t.Error("an incidental substring of a component should not count as a short label")
		}
	}
}

func TestShortEncodedQueryComponentRequiresExplicitConfirmation(t *testing.T) {
	const label = "pen"
	encoded := base64.StdEncoding.EncodeToString([]byte(label))
	tab := &tab{
		policy:    Policy{Mode: "ask"},
		filled:    []filledValue{{value: label}},
		confirmed: map[string]map[string]bool{"https://example.org": {label: true}},
	}
	u, err := url.Parse("https://example.org/settings?mode=" + url.QueryEscape(encoded))
	if err != nil {
		t.Fatal(err)
	}
	r := &heldReq{u: u, method: "POST", body: label, resType: "Fetch"}
	if !tab.wantsHold(r, true) || !r.forceAsk {
		t.Fatal("an encoded query label must require explicit confirmation")
	}
	u.RawQuery = "mode=std"
	r = &heldReq{u: u, method: "POST", body: label, resType: "Fetch"}
	if tab.wantsHold(r, true) {
		t.Fatal("a normal query label should not require confirmation")
	}
}
