package api

import (
	"net/http"
	"testing"

	"git.buetow.org/assistants/internal/confirmpush"
)

func TestApprovalPushRequiresOwner(t *testing.T) {
	e := newEnv(t)
	var info struct {
		Enabled bool
		VAPID   string
	}
	if code := e.do("GET", "/api/confirmation-push", nil, &info); code != 200 || info.Enabled {
		t.Fatalf("unconfigured status: %d %+v", code, info)
	}
	relay, err := confirmpush.Open("https://relay.example.test", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.server.ConfirmPush = relay
	if code := e.do("GET", "/api/confirmation-push", nil, &info); code != 200 || !info.Enabled || info.VAPID != relay.PublicKey() {
		t.Fatalf("enabled status: %d %+v", code, info)
	}
	const route = "/api/confirmation-push/de305d54-75b4-431b-adb2-eb6b9e546014"
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		path := route
		if method == "GET" {
			path = "/api/confirmation-push"
		}
		req, err := http.NewRequest(method, e.srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("anonymous %s: %d", method, res.StatusCode)
		}
	}
	if code := e.do("PUT", route, map[string]string{"endpoint": "https://other.example.test/upABCDEFGHIJKL"}, nil); code != 400 {
		t.Fatalf("bad device: %d", code)
	}
	if code := e.do("DELETE", route, nil, nil); code != 204 {
		t.Fatalf("idempotent delete: %d", code)
	}
}
