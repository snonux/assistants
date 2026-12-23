package client

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/changes"
)

// Events is the stream of what to load again: the lists, the group room.
type Events struct{ conn *websocket.Conn }

// Events connects to it. Info.Events says whether the server has it.
func (c *Client) Events(ctx context.Context) (*Events, error) {
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(c.URL, "http")+"/api/events", c.header())
	if err != nil {
		if resp != nil {
			return nil, refusedUpgrade(resp)
		}
		return nil, err
	}
	conn.SetReadLimit(1 << 20)
	return &Events{conn}, nil
}

// Next waits for changes. The first answer is empty: from then on nothing
// is missed, so it is the moment to load everything once. It fails when
// not even the heartbeat (every 25 s) arrives for idle.
func (e *Events) Next(idle time.Duration) ([]changes.Change, error) {
	for {
		_ = e.conn.SetReadDeadline(time.Now().Add(idle))
		_, data, err := e.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		var rec struct {
			Type    string           `json:"type"`
			Changes []changes.Change `json:"changes"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return nil, err
		}
		if rec.Type == "listening" || rec.Type == "changed" {
			return rec.Changes, nil
		}
	}
}

func (e *Events) Close() error { return e.conn.Close() }
