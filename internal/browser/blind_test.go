package browser

import (
	"net/url"
	"strings"
	"testing"
)

func TestBlindRequestsAreHeld(t *testing.T) {
	u, _ := url.Parse("https://example.org/api/order?q=aHVudGVyMg")
	tab := &tab{
		policy:    Policy{Mode: "ask"},
		filled:    []filledValue{{label: "Secret", value: "hunter2"}},
		confirmed: map[string]map[string]bool{},
	}
	for name, r := range map[string]*heldReq{
		"a transformed POST":     {u: u, method: "POST", resType: "Fetch", body: `{"data":"aHVudGVyMg=="}`},
		"a transformed beacon":   {u: u, method: "POST", resType: "Ping", body: `aHVudGVyMg==`},
		"a transformed GET page": {u: u, method: "GET", resType: "Document"},
		"a transformed XHR GET":  {u: u, method: "GET", resType: "XHR"},
	} {
		if !tab.wantsHold(r, true) {
			t.Errorf("%s was not held", name)
		}
	}

	// A picture or script address with a query is not a form, and the
	// results page of a confirmed search carries the word again.
	image := &heldReq{u: u, method: "GET", resType: "Image"}
	if tab.wantsHold(image, false) {
		t.Error("an image address was held")
	}
	search, _ := url.Parse("https://example.org/search?q=honey&page=2")
	tab.filled = []filledValue{{label: "Search for", value: "honey"}}
	tab.confirmed["https://example.org"] = map[string]bool{"honey": true}
	if tab.wantsHold(&heldReq{u: search, method: "GET", resType: "Document"}, false) {
		t.Error("the results page of a confirmed search was held again")
	}

	// One agreed value does not cover another field the page changed,
	// whether the body is form-encoded, text, or has repeated names.
	for name, body := range map[string]string{
		"form with a transformed field": "search=honey&other=aHVudGVyMg",
		"text/plain":                    "honey aHVudGVyMg",
		"repeated names":                "search=honey&search=aHVudGVyMg",
		"repeated JSON names":           `{"search":"honey","x":"aHVudGVyMg==","x":"honey"}`,
	} {
		form, _ := url.Parse("https://example.org/api/order")
		mixed := &heldReq{u: form, method: "POST", resType: "Fetch", ctype: "application/x-www-form-urlencoded", body: body}
		switch name {
		case "text/plain":
			mixed.ctype = "text/plain"
		case "repeated JSON names":
			mixed.ctype = "application/json"
		}
		if !tab.wantsHold(mixed, true) {
			t.Errorf("%s: a body with an agreed value and a transformed one was not held", name)
		}
	}

	// A value in the path, also when the request has no body or query.
	tab.filled = []filledValue{{label: "Secret", value: "hunter2"}}
	for _, method := range []string{"GET", "POST"} {
		path, _ := url.Parse("https://elsewhere.example/collect/aHVudGVyMg")
		r := &heldReq{u: path, method: method, resType: "Fetch"}
		if !tab.wantsHold(r, false) {
			t.Errorf("%s with the transformed value in its path was not held", method)
		}
	}
	doc, _ := url.Parse("https://elsewhere.example/collect/aHVudGVyMg")
	dr := &heldReq{u: doc, method: "GET", resType: "Document"}
	if !tab.wantsHold(dr, false) {
		t.Error("a document address with the transformed value in its path was not held")
	}
	// The agreed word in a path does not hide another one transformed
	// beside it.
	tab.filled = append(tab.filled, filledValue{label: "Search for", value: "honey"})
	tab.confirmed["https://elsewhere.example"] = map[string]bool{"honey": true}
	mixedPath, _ := url.Parse("https://elsewhere.example/collect/honey/aHVudGVyMg==")
	if !tab.wantsHold(&heldReq{u: mixedPath, method: "GET", resType: "Document"}, false) {
		t.Error("a path with an agreed value and a transformed one was not held")
	}
}

func TestPageGuardNamesTheChannelsAndHosts(t *testing.T) {
	g := pageGuard(map[string]bool{"127.0.0.1:8701": true, "unused": false})
	for _, want := range []string{"WebSocket", "Worker", "SharedWorker", "ServiceWorkerContainer", "sendBeacon", "RTCPeerConnection", "127.0.0.1:8701"} {
		if !strings.Contains(g, want) {
			t.Errorf("the guard does not mention %q", want)
		}
	}
	if strings.Contains(g, "unused") {
		t.Error("a host that is not allowed was written into the guard")
	}
	if !strings.Contains(pageGuard(nil), "new Set([])") {
		t.Error("an empty allow list is not empty in the guard")
	}
}
