package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"git.buetow.org/assistants/internal/oura"
)

func (t *tools) oura(w http.ResponseWriter, r *http.Request, ticket string) {
	chat := t.manager.ByTicket(ticket)
	if chat == nil {
		toolError(w, 401, "unknown ticket")
		return
	}
	// The owner can revoke access while pi is running.
	bot, err := t.srv.Bots.Get(chat.BotID)
	if err != nil || !slices.Contains(bot.Skills, "oura") {
		toolError(w, 403, "Oura skill required")
		return
	}
	today := time.Now().UTC()
	if t.srv.Schedules != nil {
		today = today.In(t.srv.Schedules.Location())
	}
	serveOura(w, r, t.srv.Oura, today)
}

func serveOura(w http.ResponseWriter, r *http.Request, c *oura.Client, today time.Time) {
	req := struct {
		Days   int
		Health bool
	}{Days: 1}
	if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.Days < 1 || req.Days > oura.MaxDays {
		toolError(w, 400, "invalid Oura request")
		return
	}
	if c == nil || !c.Authorized() {
		toolError(w, 503, "Oura authorization required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	summary, err := c.Summary(ctx, req.Days, today, req.Health)
	if err != nil {
		toolError(w, 502, "Oura unavailable")
		return
	}
	data, err := json.Marshal(summary)
	if err != nil {
		toolError(w, 502, "invalid Oura data")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": string(data)})
}
