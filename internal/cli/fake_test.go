package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// fakeServer is an assistants server reduced to what `ask` calls. The
// stream follows docs/API.md: an opening record, then whatever the
// scenario sends in answer to each prompt.
type fakeServer struct {
	t   *testing.T
	srv *httptest.Server
	// onPrompt plays the server's side after a prompt arrives.
	onPrompt func(c *fakeConn, prompt map[string]any)
	// opening is sent first; default: an idle history.
	opening map[string]any
	// reopening is sent instead of opening on every connection after the
	// first, to play a reconnect.
	reopening map[string]any
	conns     int
	memory    []map[string]string // GET /memory
	puts      []map[string]string // PUT /memory bodies
	conflict  bool                // answer PUT /memory with 409

	mu         sync.Mutex
	uploads    []string // file names
	models     []string
	names      []string
	prompts    []map[string]any
	aborts     chan struct{}
	dialogs    chan map[string]any
	lastDialog map[string]any
	creates    int
	authFail   int // answer this status on /api/bots when non-zero
	// temporary chats (level 4)
	api         int      // what /api/info says; 0: level 4
	temps       int      // temporary chats made
	tempRefuse  int      // answer a temporary create with this status …
	tempError   string   // … and this JSON body
	tempOff     string   // /api/info: temporary false, with this reason
	deleted     []string // chats deleted
	deleteFail  int      // answer DELETE with this status when non-zero
	uploadChats []string // the ?chat= of each upload
	// what the browser asks (level 6): the answers that were posted,
	// as "id=yes", and whether the route says the question is gone
	confirmAnswers chan string
	confirmGone    bool
}

// fakeConn writes records of one websocket.
type fakeConn struct {
	ws  *websocket.Conn
	seq int64
	mu  sync.Mutex
}

func (c *fakeConn) send(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.ws.WriteJSON(v)
}

// event sends {"seq":N,"event":{…}}.
func (c *fakeConn) event(ev map[string]any) {
	c.mu.Lock()
	c.seq++
	rec := map[string]any{"seq": c.seq, "event": ev}
	c.mu.Unlock()
	c.send(rec)
}

func (c *fakeConn) ack(prompt map[string]any, disposition string) {
	c.send(map[string]any{"type": "ack", "client_id": prompt["client_id"], "disposition": disposition})
}

func (c *fakeConn) delta(text string) {
	c.event(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": text}})
}

func (c *fakeConn) assistantStart() {
	c.event(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, aborts: make(chan struct{}, 4), dialogs: make(chan map[string]any, 4), confirmAnswers: make(chan string, 4)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/bots", func(w http.ResponseWriter, r *http.Request) {
		if f.authFail != 0 {
			w.WriteHeader(f.authFail)
			io.WriteString(w, `{"error":"authentication required","code":"auth"}`)
			return
		}
		io.WriteString(w, `{"bots":[{"id":"bot-1","name":"Ada","model":"p/m"}]}`)
	})
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		api := f.api
		if api == 0 {
			api = 4
		}
		info := map[string]any{"name": "assistants", "api": api, "temporary": f.tempOff == ""}
		if f.tempOff != "" {
			info["temporary_reason"] = f.tempOff
		}
		json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("POST /api/bots/{bot}/chats", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Temporary bool `json:"temporary"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body) // the body is optional
		f.mu.Lock()
		defer f.mu.Unlock()
		if !body.Temporary {
			f.creates++
			io.WriteString(w, `{"id":"chat-1","name":"","messages":0}`)
			return
		}
		if f.tempRefuse != 0 {
			w.WriteHeader(f.tempRefuse)
			io.WriteString(w, f.tempError)
			return
		}
		f.temps++
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"temp-1","name":"","messages":0,"temporary":true,"expires":"2026-12-19T11:42:07Z"}`)
	})
	mux.HandleFunc("DELETE /api/bots/{bot}/chats/{chat}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.deleteFail != 0 {
			w.WriteHeader(f.deleteFail)
			io.WriteString(w, `{"error":"the server is on fire","code":"internal"}`)
			return
		}
		f.deleted = append(f.deleted, r.PathValue("chat"))
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("PUT /api/bots/{bot}/chats/{chat}/model", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.models = append(f.models, body["model"])
		f.mu.Unlock()
		io.WriteString(w, `{}`)
	})
	mux.HandleFunc("PATCH /api/bots/{bot}/chats/{chat}", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.names = append(f.names, body["name"])
		f.mu.Unlock()
		io.WriteString(w, `{}`)
	})
	mux.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
		file, hdr, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		data, _ := io.ReadAll(file)
		f.mu.Lock()
		f.uploads = append(f.uploads, hdr.Filename+"="+string(data))
		f.uploadChats = append(f.uploadChats, r.URL.Query().Get("chat"))
		n := len(f.uploads)
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"id": "up-" + string(rune('0'+n)), "name": hdr.Filename, "kind": "text"})
	})
	mux.HandleFunc("GET /api/bots/{bot}/memory", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"files": f.memory})
	})
	mux.HandleFunc("PUT /api/bots/{bot}/memory", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.conflict {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"the file changed","code":"conflict"}`)
			return
		}
		f.puts = append(f.puts, body)
		io.WriteString(w, `{"ok":true,"version":"v9"}`)
	})
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/confirmations/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if f.confirmGone {
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"This question is not waiting any more.","code":"confirmation_gone"}`)
			return
		}
		f.confirmAnswers <- r.PathValue("id") + "=" + body["answer"]
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/stream", f.stream)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	t.Setenv("ASSISTANTS_URL", f.srv.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "")
	t.Setenv("ASSISTANTS_TOKEN", "tok")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return f
}

func (f *fakeServer) stream(w http.ResponseWriter, r *http.Request) {
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	c := &fakeConn{ws: ws}
	opening := f.opening
	if opening == nil {
		opening = map[string]any{"type": "history", "entries": []any{}, "running": false, "seq": 0, "epoch": "e1", "model": "p/m"}
	}
	f.mu.Lock()
	f.conns++
	if f.conns > 1 && f.reopening != nil {
		opening = f.reopening
	}
	f.mu.Unlock()
	c.send(opening)
	for {
		var msg map[string]any
		if err := ws.ReadJSON(&msg); err != nil {
			return
		}
		switch msg["type"] {
		case "prompt":
			f.mu.Lock()
			f.prompts = append(f.prompts, msg)
			f.mu.Unlock()
			if f.onPrompt != nil {
				go f.onPrompt(c, msg)
			}
		case "abort":
			f.aborts <- struct{}{}
		case "dialog":
			f.mu.Lock()
			f.lastDialog = msg
			f.mu.Unlock()
			f.dialogs <- msg
		}
	}
}

// answer is the usual happy scenario: ack, a message in deltas, settle.
func answer(parts ...string) func(*fakeConn, map[string]any) {
	return func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "agent_start"})
		c.assistantStart()
		for _, d := range parts {
			c.delta(d)
		}
		c.event(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}})
		c.event(map[string]any{"type": "agent_settled", "aborted": false})
	}
}

func lines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }

func stringsReader(s string) *strings.Reader { return strings.NewReader(s) }

// promptCount is the number of prompts received so far (race-free, for polling).
func (f *fakeServer) promptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prompts)
}
