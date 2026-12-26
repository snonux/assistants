package api

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"git.buetow.org/assistants/internal/safefile"
	"io"
	"io/fs"
	"log"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

func (s *Server) botRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bots", s.listBots)
	mux.HandleFunc("POST /api/bots", s.createBot)
	mux.HandleFunc("GET /api/bots/{bot}", s.getBot)
	mux.HandleFunc("PATCH /api/bots/{bot}", s.patchBot)
	mux.HandleFunc("DELETE /api/bots/{bot}", s.deleteBot)
	mux.HandleFunc("POST /api/bots/{bot}/duplicate", s.duplicateBot)
	mux.HandleFunc("GET /api/bots/{bot}/avatar", s.getAvatar)
	mux.HandleFunc("PUT /api/bots/{bot}/avatar", s.putAvatar)
	mux.HandleFunc("GET /api/bots/{bot}/memory", s.getMemory)
	mux.HandleFunc("PUT /api/bots/{bot}/memory", s.putMemory)
	mux.HandleFunc("GET /api/bots/{bot}/search", s.searchBot)
}

func (s *Server) listBots(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Bots.List()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]botInfo, 0, len(list))
	for _, b := range list {
		out = append(out, s.botInfo(b))
	}
	writeJSON(w, map[string]any{"bots": out})
}

// botInfo is a bot as the home screen shows it: the profile, plus where
// its conversations stand. Bots are people you talk to; the list says
// who spoke last and who is answering.
type botInfo struct {
	bots.Bot
	Chats       int        `json:"chats"`
	Running     int        `json:"running"` // chats with a run in flight
	LastActive  *time.Time `json:"last_active,omitempty"`
	LastPreview string     `json:"last_preview,omitempty"`
	LastRole    string     `json:"last_role,omitempty"`
	LastChat    string     `json:"last_chat,omitempty"` // the chat to continue
	Unread      int        `json:"unread"`              // chats with an answer nobody has read
	// UnreadChat is the most recently active of the unread chats. It is
	// often not LastChat (a scheduled run answered, then the person went
	// on elsewhere), so a client that shows the count needs the id to
	// open what it counts.
	UnreadChat string `json:"unread_chat,omitempty"`
}

func (s *Server) botInfo(b bots.Bot) botInfo {
	info := botInfo{Bot: b}
	onDisk, _ := s.Sessions.List(b.ID) // cached per file; cheap after the first call
	chats := s.chatList(b.ID, onDisk)
	info.Chats = len(chats)
	for _, c := range chats {
		if c.Running {
			info.Running++
		}
		if c.Unread {
			info.Unread++
			if info.UnreadChat == "" {
				info.UnreadChat = c.ID // the list is newest first
			}
		}
	}
	if len(chats) > 0 {
		last := chats[0] // newest first
		info.LastActive, info.LastChat = &last.Modified, last.ID
		info.LastPreview, info.LastRole = last.LastPreview, last.LastRole
	}
	return info
}

func (s *Server) createBot(w http.ResponseWriter, r *http.Request) {
	// Only creation gets this default. Existing profiles keep their permission.
	var b bots.Bot
	b.Browser = true
	if !readJSON(w, r, &b) {
		return
	}
	created, err := s.Bots.Create(b)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	created201(w, created)
}

func (s *Server) getBot(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, b)
}

// botPatch has a pointer per field: only what the client sent changes.
type botPatch struct {
	Name          *string   `json:"name"`
	Role          *string   `json:"role"`
	Persona       *string   `json:"persona"`
	Model         *string   `json:"model"`
	Thinking      *string   `json:"thinking"`
	Web           *bool     `json:"web"`
	Images        *bool     `json:"images"`
	Skills        *[]string `json:"skills"`
	DisabledTools *[]string `json:"disabled_tools"`
	Accent        *string   `json:"accent"`
	browsingPatch
}

// browsingPatch is the patch of bots.Browsing: the browser switch, the
// submit policy and the vault entries a bot may use.
type browsingPatch struct {
	Browser        *bool     `json:"browser"`
	BrowserSubmit  *string   `json:"browser_submit"`
	BrowserDomains *[]string `json:"browser_domains"`
	Vault          *[]string `json:"vault"`
}

func (p *browsingPatch) apply(b *bots.Browsing) {
	if p.Browser != nil {
		b.Browser = *p.Browser
	}
	if p.BrowserSubmit != nil {
		b.BrowserSubmit = *p.BrowserSubmit
	}
	if p.BrowserDomains != nil {
		b.BrowserDomains = *p.BrowserDomains
	}
	if p.Vault != nil {
		b.Vault = *p.Vault
	}
}

func (p *botPatch) apply(b *bots.Bot) {
	set := func(dst, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&b.Name, p.Name)
	set(&b.Role, p.Role)
	set(&b.Persona, p.Persona)
	set(&b.Model, p.Model)
	set(&b.Thinking, p.Thinking)
	set(&b.Accent, p.Accent)
	if p.Web != nil {
		b.Web = *p.Web
	}
	if p.Images != nil {
		b.Images = *p.Images
	}
	if p.Skills != nil {
		b.Skills = *p.Skills
	}
	if p.DisabledTools != nil {
		b.DisabledTools = *p.DisabledTools
	}
	p.browsingPatch.apply(&b.Browsing)
}

func (s *Server) patchBot(w http.ResponseWriter, r *http.Request) {
	var patch botPatch
	if !readJSON(w, r, &patch) {
		return
	}
	b, err := s.Bots.Update(r.PathValue("bot"), patch.apply)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	// pi reads the profile when it starts: idle chats restart now, a
	// running one when its run has settled.
	s.Chats.Invalidate(b.ID)
	writeJSON(w, b)
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request) {
	importLock.Lock()
	defer importLock.Unlock()
	id := r.PathValue("bot")
	s.Chats.CloseBot(id)
	// Listed before the delete: afterwards nothing says which chats the
	// bot had, and their read marks would stay for good.
	chats, _ := s.Sessions.List(id)
	if err := s.Bots.Delete(id); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	// Once more, now that no chat of the bot can be made: a temporary
	// chat created between the first close and the delete would live on
	// in memory, held by nobody and counted against the limit.
	s.Chats.CloseBot(id)
	if s.Browser != nil {
		// Also the browser contexts of chats that are not live any more.
		s.Browser.CloseBot(id)
	}
	ids := make([]string, 0, len(chats))
	for _, c := range chats {
		ids = append(ids, c.ID)
	}
	s.dropMarks(ids...)
	s.dropOrigins(ids...)
	if s.Schedules != nil {
		// Its tasks go with it: there is nobody left to ask.
		if err := s.Schedules.DeleteBot(id); err != nil {
			log.Printf("api: deleting the schedules of bot %s: %v", id, err)
		}
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) duplicateBot(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Duplicate(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	created201(w, b)
}

// defaultAvatar is the logo; a bot without a picture wears it.
//
//go:embed logo.svg
var defaultAvatar []byte

func (s *Server) getAvatar(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	etag := `"` + strconv.FormatInt(b.AvatarVersion, 10) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if png := s.Bots.Avatar(b.ID); png != nil {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write(defaultAvatar)
}

func (s *Server) putAvatar(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bots.AvatarMaxBytes+1))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, errors.New("The avatar is larger than 8 MB."))
		return
	}
	b, err := s.Bots.SetAvatar(r.PathValue("bot"), data)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, b)
}

// memoryFile is one Markdown file of a bot's memory.
type memoryFile struct {
	Name    string `json:"name"` // "MEMORY.md" or "memory/<file>.md"
	Content string `json:"content"`
	// Version names the content (a hash of it). A client sends back
	// the one it loaded as "if" when it saves, see putMemory.
	Version string `json:"version,omitempty"`
	If      string `json:"if,omitempty"`
}

// contentVersion is a short name for a file's content; "" stands for no file.
func contentVersion(content string) string {
	if content == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

// memoryNameRE is what a memory file may be called: the index, or a
// Markdown file directly in memory/.
var memoryNameRE = regexp.MustCompile(`^(MEMORY\.md|memory/[A-Za-z0-9][A-Za-z0-9._-]{0,80}\.md)$`)

const memoryFileCap = 256 << 10

func (s *Server) getMemory(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	base := path.Join("bots", b.ID)
	index := s.readHome(path.Join(base, "MEMORY.md"))
	files := []memoryFile{{Name: "MEMORY.md", Content: index, Version: contentVersion(index)}}
	entries, _ := fs.ReadDir(s.HomeRoot.FS(), path.Join(base, "memory"))
	for _, e := range entries {
		name := "memory/" + e.Name()
		if e.IsDir() || !memoryNameRE.MatchString(name) {
			continue
		}
		content := s.readHome(path.Join(base, name))
		files = append(files, memoryFile{Name: name, Content: content, Version: contentVersion(content)})
	}
	writeJSON(w, map[string]any{"files": files})
}

// readHome reads a small text file from the agent's home, through the
// root, so a symlink the agent planted leads nowhere.
func (s *Server) readHome(rel string) string {
	f, _, err := safefile.Open(s.HomeRoot, rel)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, memoryFileCap))
	return string(data)
}

func (s *Server) putMemory(w http.ResponseWriter, r *http.Request) {
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	b, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	var f memoryFile
	if !readJSON(w, r, &f) {
		return
	}
	if !memoryNameRE.MatchString(f.Name) || len(f.Content) > memoryFileCap {
		fail(w, http.StatusBadRequest, fmt.Errorf("Bad memory file %q.", f.Name))
		return
	}
	file := path.Join("bots", b.ID, f.Name)
	// The bot writes these files too, in any chat, at any time. An
	// editor that saves what it loaded a while ago would silently undo
	// what the bot has remembered since, so a save that says what it is
	// based on ("if") is refused when the file has moved on. (The check
	// and the write are not one step; the window is the few
	// milliseconds between them, against the minutes an editor is open.)
	if r.URL.Query().Has("force") {
		f.If = ""
	} else if current := contentVersion(s.readHome(file)); f.If != "" && f.If != current && !(f.If == "new" && current == "") {
		fail(w, http.StatusConflict, errors.New("This file was changed in the meantime, probably by the bot: reload it before saving."))
		return
	}
	if strings.TrimSpace(f.Content) == "" && f.Name != "MEMORY.md" {
		err = s.Home.Remove(file) // an emptied topic file is deleted
	} else {
		err = s.Home.Write(file, []byte(f.Content))
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "version": contentVersion(f.Content)})
}

func (s *Server) searchBot(w http.ResponseWriter, r *http.Request) {
	hits, err := s.Sessions.Search(r.PathValue("bot"), r.URL.Query().Get("q"), 50)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"hits": hits})
}
