package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/llmproxy"
)

// A profile picture from a prompt. The owner asks, so the bot's own
// "images" switch does not matter here; the picture is made on the
// same path as the bots' (one model, one daily cap) and shown as a
// preview first. Nothing is stored until the owner takes one.
//
// The same is offered for a bot that does not exist yet (API level 5),
// so that the form for a new bot has what the editor has: the routes
// under /api/avatar take the name and persona as they stand in the
// form and keep the preview under no bot. The client keeps the PNG and
// sends it to PUT …/avatar once the bot is created.

// Pictures makes pictures from prompts; the model proxy in production.
type Pictures interface {
	GenerateImage(ctx context.Context, prompt, aspect string) (data []byte, mime string, err error)
	Images() llmproxy.ImageInfo
}

const (
	// previewTTL is how long a generated avatar waits to be taken.
	previewTTL = 15 * time.Minute
	// maxPreviews bounds them, over all bots: "try again" a few times.
	maxPreviews = 8
)

// preview is one generated avatar, already in the form it would be
// stored in.
type preview struct {
	id, bot string
	png     []byte
	made    time.Time
}

// previews are kept in memory: they are worth nothing after a restart.
type previews struct {
	mu   sync.Mutex
	list []preview // oldest first
}

// add keeps a preview and returns its id. Old ones, and the oldest over
// the bound, go.
func (p *previews) add(bot string, png []byte) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked()
	p.list = append(p.list, preview{id: id, bot: bot, png: png, made: time.Now()})
	if len(p.list) > maxPreviews {
		p.list = append([]preview(nil), p.list[len(p.list)-maxPreviews:]...)
	}
	return id
}

func (p *previews) pruneLocked() {
	kept := p.list[:0]
	for _, v := range p.list {
		if time.Since(v.made) < previewTTL {
			kept = append(kept, v)
		}
	}
	p.list = kept
}

// get returns a preview of the bot, or nil.
func (p *previews) get(bot, id string) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked()
	for _, v := range p.list {
		if v.id == id && v.bot == bot {
			return v.png
		}
	}
	return nil
}

func (s *Server) avatarGenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bots/{bot}/avatar/prompt", s.avatarPrompt)
	mux.HandleFunc("POST /api/bots/{bot}/avatar/generate", s.generateAvatar)
	mux.HandleFunc("GET /api/bots/{bot}/avatar/preview/{id}", s.avatarPreview)
	mux.HandleFunc("POST /api/bots/{bot}/avatar/use", s.useAvatar)
	mux.HandleFunc("POST /api/avatar/prompt", s.draftAvatarPrompt)
	mux.HandleFunc("POST /api/avatar/generate", s.generateDraftAvatar)
	mux.HandleFunc("GET /api/avatar/preview/{id}", s.avatarPreview)
}

// suggestedAvatarPrompt words a prompt for a bot's picture from its
// name and the start of its persona. A fixed sentence, no model call:
// the owner reads and changes it before anything is generated.
func suggestedAvatarPrompt(b *bots.Bot) string {
	prompt := `A profile picture for a personal assistant called "` + b.Name + `".`
	if b.Role != "" {
		prompt = `A profile picture for a personal assistant called "` + b.Name + `", the user's ` + b.Role + `.`
	}
	if persona := clean(b.Persona, 400); persona != "" {
		prompt += " Its character: " + strings.TrimRight(persona, ".") + "."
	}
	return prompt + " A friendly portrait or emblem, one subject in the centre, simple background, soft colours, no text or letters."
}

func (s *Server) avatarPrompt(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, map[string]string{"prompt": suggestedAvatarPrompt(b)})
}

// failImage answers an error of picture generation with its own code
// and status, so a client can tell a spent cap from a refused prompt.
func failImage(w http.ResponseWriter, err error) {
	var ie *llmproxy.ImageError
	if errors.As(err, &ie) {
		failCode(w, ie.Status, ie.Code, ie.Message)
		return
	}
	fail(w, http.StatusBadGateway, err)
}

// draftAvatarPrompt is the suggestion for a bot that is still a form:
// the name, role and persona come in the body instead of from the store.
func (s *Server) draftAvatarPrompt(w http.ResponseWriter, r *http.Request) {
	var draft struct {
		Name    string `json:"name"`
		Role    string `json:"role"`
		Persona string `json:"persona"`
	}
	if !readJSON(w, r, &draft) {
		return
	}
	name := clean(draft.Name, 60)
	if name == "" {
		name = "Assistant" // the form's name is still empty
	}
	writeJSON(w, map[string]string{"prompt": suggestedAvatarPrompt(&bots.Bot{Name: name, Role: clean(draft.Role, bots.MaxRole), Persona: draft.Persona})})
}

func (s *Server) generateAvatar(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	s.makePreview(w, r, b.ID)
}

// generateDraftAvatar makes a preview that belongs to no bot (the bot
// is being created). It is one picture of the day's cap like any other.
func (s *Server) generateDraftAvatar(w http.ResponseWriter, r *http.Request) {
	s.makePreview(w, r, "")
}

// makePreview generates one picture from the prompt in the body and
// keeps it as a preview of the bot ("": of a bot to be).
func (s *Server) makePreview(w http.ResponseWriter, r *http.Request, bot string) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.Pictures == nil || !s.Pictures.Images().Enabled {
		failCode(w, http.StatusForbidden, "images_off", "Picture generation is switched off on this server.")
		return
	}
	picture, _, err := s.Pictures.GenerateImage(r.Context(), body.Prompt, "square")
	if err != nil {
		failImage(w, err)
		return
	}
	avatar, err := bots.AvatarPNG(picture)
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]string{"preview": s.previews.add(bot, avatar), "mime": "image/png"})
}

// avatarPreview serves a preview of the bot in the path; without one
// in the path (/api/avatar/preview/{id}) a preview of a bot to be.
func (s *Server) avatarPreview(w http.ResponseWriter, r *http.Request) {
	png := s.previews.get(r.PathValue("bot"), r.PathValue("id"))
	if png == nil {
		fail(w, http.StatusNotFound, bots.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=900")
	_, _ = w.Write(png)
}

// useAvatar stores a preview as the bot's avatar, through the path an
// uploaded picture takes. Only a preview made for this bot: one made
// before the bot existed is sent by the client with PUT …/avatar.
func (s *Server) useAvatar(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preview string `json:"preview"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	png := s.previews.get(r.PathValue("bot"), body.Preview)
	if png == nil {
		failCode(w, http.StatusNotFound, "not_found", "This preview is gone (they are kept for 15 minutes). Generate the picture again.")
		return
	}
	b, err := s.Bots.SetAvatar(r.PathValue("bot"), png)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, b)
}
