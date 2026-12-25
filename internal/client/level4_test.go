package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/websocket"
)

// level4Server is a server reduced to what temporary chats use.
func level4Server(t *testing.T, closed string) (*Client, *[]string) {
	t.Helper()
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/bots/{bot}/chats", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, "create "+string(body))
		if r.PathValue("bot") == "full" {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":"There are already 5 temporary chats. Close one of them first.","code":"temporary_limit"}`)
			return
		}
		if r.PathValue("bot") == "off" {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":"Temporary chats are off.","code":"temporary_off"}`)
			return
		}
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"t1","temporary":true,"expires":"2026-12-19T11:42:07Z"}`)
	})
	mux.HandleFunc("GET /api/temporary", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"chats":[{"bot":"b1","bot_name":"Ada","id":"t1","name":"Temporary chat","created":"2026-12-19T10:42:07Z","expires":"2026-12-19T11:42:07Z","running":true}],"limit":5}`)
	})
	mux.HandleFunc("DELETE /api/temporary", func(w http.ResponseWriter, _ *http.Request) {
		seen = append(seen, "end all")
		io.WriteString(w, `{"ok":true,"ended":3}`)
	})
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"api":4,"temporary":false,"temporary_reason":"Temporary chats are off."}`)
	})
	mux.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, "upload chat="+r.URL.Query().Get("chat"))
		io.WriteString(w, `{"id":"u1","name":"a.txt","kind":"text"}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("chat") == "gone" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"This temporary chat has ended.","code":"temporary_ended"}`)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"history","seq":0,"epoch":"e","chat":{"id":"t1","temporary":true,"expires":"2026-12-19T11:42:07Z"},"entries":[]}`))
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"seq":1,"event":{"type":"expires","expires":"2026-12-19T12:00:00Z"}}`))
		_ = ws.WriteMessage(websocket.TextMessage, []byte(closed))
		_, _, _ = ws.ReadMessage()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(srv.URL, "tok"), &seen
}

func TestCreateTemporaryChatAndItsRefusals(t *testing.T) {
	c, seen := level4Server(t, "")
	info, err := c.CreateTemporaryChat("b1")
	if err != nil || !info.Temporary || info.Expires == nil || info.ID != "t1" {
		t.Fatalf("info %+v, %v", info, err)
	}
	var body map[string]any
	if json.Unmarshal([]byte((*seen)[0][len("create "):]), &body) != nil || body["temporary"] != true {
		t.Errorf("the body was %q", (*seen)[0])
	}
	var apiErr *Error
	if _, err := c.CreateTemporaryChat("full"); !errors.As(err, &apiErr) || apiErr.Code != "temporary_limit" ||
		apiErr.Message != "There are already 5 temporary chats. Close one of them first." {
		t.Errorf("limit: %v", err)
	}
	// 403 temporary_off is no matter of the password.
	if _, err := c.CreateTemporaryChat("off"); IsAuth(err) || !errors.As(err, &apiErr) || apiErr.Message != "Temporary chats are off." {
		t.Errorf("off: %v (auth %v)", err, IsAuth(err))
	}
	if !IsAuth(&Error{Status: 403, Code: "forbidden"}) {
		t.Error("another 403 is still one of the password")
	}
}

func TestUploadForATemporaryChat(t *testing.T) {
	c, seen := level4Server(t, "")
	if _, err := c.UploadBytesFor("t 1", "a.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UploadBytes("a.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if (*seen)[0] != "upload chat=t 1" || (*seen)[1] != "upload chat=" {
		t.Errorf("seen %v", *seen)
	}
}

func TestStreamExpiresAndTypedClosed(t *testing.T) {
	c, _ := level4Server(t, `{"type":"closed","reason":"expired","message":"This temporary chat has ended: nothing was said in it for 60 minutes."}`)
	s, err := c.Stream(context.Background(), "b1", "t1", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rec, err := s.Next()
	if err != nil || !rec.Chat.Temporary || rec.Chat.Expires == nil {
		t.Fatalf("opening %+v, %v", rec, err)
	}
	rec, err = s.Next()
	if ev := rec.PiEvent(); err != nil || ev.Type != "expires" || ev.Expires == nil || ev.Expires.Hour() != 12 {
		t.Fatalf("expires event %+v, %v", ev, err)
	}
	rec, err = s.Next()
	var closed *ClosedError
	if !errors.As(err, &closed) || closed.Reason != "expired" || !closed.Ended() || rec == nil || rec.Type != "closed" ||
		err.Error() != "This temporary chat has ended: nothing was said in it for 60 minutes." {
		t.Errorf("closed: %v (%+v)", err, rec)
	}
}

// An ordinary chat's closed notice reads as it always did.
func TestClosedWithoutMessageKeepsTheOldWords(t *testing.T) {
	for reason, ended := range map[string]bool{"deleted": true, "lagging": false} {
		c, _ := level4Server(t, `{"type":"closed","reason":"`+reason+`"}`)
		s, err := c.Stream(context.Background(), "b1", "c1", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.Next()
		_, _ = s.Next()
		_, err = s.Next()
		var closed *ClosedError
		if !errors.As(err, &closed) || closed.Ended() != ended || err.Error() != "the server closed the stream: "+reason {
			t.Errorf("%s: %v", reason, err)
		}
		s.Close()
	}
}

func TestRefusedStreamKeepsTheServersSentence(t *testing.T) {
	c, _ := level4Server(t, "")
	_, err := c.Stream(context.Background(), "b1", "gone", 0, "")
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != 404 || apiErr.Message != "This temporary chat has ended." || !IsNotFound(err) || !IsTemporaryEnded(err) {
		t.Errorf("refused: %v", err)
	}
}

func TestTemporaryListEndAllAndReason(t *testing.T) {
	c, seen := level4Server(t, "")
	list, err := c.TemporaryChats()
	if err != nil || list.Limit != 5 || len(list.Chats) != 1 {
		t.Fatalf("list: %v %+v", err, list)
	}
	if got := list.Chats[0]; got.Bot != "b1" || got.BotName != "Ada" || got.ID != "t1" || got.Name != "Temporary chat" || !got.Running || got.Expires.IsZero() {
		t.Errorf("chat: %+v", got)
	}
	if n, err := c.EndTemporaryChats(); err != nil || n != 3 || (*seen)[len(*seen)-1] != "end all" {
		t.Errorf("end all: %d %v %v", n, err, *seen)
	}
	info, err := c.Info()
	if err != nil || info.TemporaryOff() != "Temporary chats are off." {
		t.Errorf("info: %v %+v", err, info)
	}
	if (&Info{Temporary: true}).TemporaryOff() != "" || (&Info{}).TemporaryOff() == "" || (*Info)(nil).TemporaryOff() != "" {
		t.Error("TemporaryOff without a reason from the server")
	}
	// The limit and the end are told by their codes; 403 with a code
	// of its own is not the password's.
	_, err = c.CreateTemporaryChat("full")
	if !IsTemporaryLimit(err) || IsTemporaryEnded(err) || IsAuth(err) {
		t.Errorf("limit: %v", err)
	}
	for _, code := range []string{"temporary_off", "shares_off", "images_off"} {
		if IsAuth(&Error{Status: 403, Code: code}) {
			t.Errorf("403 %s reads as a refused password", code)
		}
	}
	if !IsAuth(&Error{Status: 403, Code: "auth"}) || !IsAuth(&Error{Status: 401}) {
		t.Error("a refused password is not one")
	}
}

// Only the server's own 404 says that a thing is gone.
func TestProxys404IsNotTheServers(t *testing.T) {
	proxy := errorFrom(404, []byte("404 page not found\n"))
	server := errorFrom(404, []byte(`{"error":"Not found.","code":"not_found"}`))
	if IsGone(proxy) || !ProxyDown(proxy) || !IsGone(server) || ProxyDown(server) {
		t.Errorf("proxy: gone %v down %v; server: gone %v down %v", IsGone(proxy), ProxyDown(proxy), IsGone(server), ProxyDown(server))
	}
}
