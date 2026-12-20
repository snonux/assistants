package browser

import (
	"net/url"
	"testing"
)

func TestMalformedQueryRequiresExplicitConfirmation(t *testing.T) {
	tab := &tab{
		policy:    Policy{Mode: "ask"},
		filled:    []filledValue{{label: "Search for", value: "paper"}},
		confirmed: map[string]map[string]bool{"https://example.org": {"paper": true}},
	}
	for _, resource := range []string{"Document", "Fetch"} {
		t.Run(resource, func(t *testing.T) {
			u := &url.URL{Scheme: "https", Host: "example.org", Path: "/search", RawQuery: "q=paper&page=2"}
			r := &heldReq{u: u, method: "GET", resType: resource}
			if tab.wantsHold(r, false) {
				t.Fatal("a well-formed query with confirmed data should proceed")
			}
			u.RawQuery = "q=paper&page=%"
			r = &heldReq{u: u, method: "GET", resType: resource}
			if !tab.wantsHold(r, false) || !r.forceAsk {
				t.Fatal("an invalid query escape must require explicit confirmation")
			}
		})
	}
}
