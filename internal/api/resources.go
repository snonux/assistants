package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"git.buetow.org/assistants/internal/safefile"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/uploads"
)

func (s *Server) resourceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/uploads", s.upload)
	mux.HandleFunc("GET /api/uploads/{id}", s.getUpload)
	mux.HandleFunc("GET /api/models", s.models)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.putSettings)
	mux.HandleFunc("GET /api/files", s.files)
	for _, kind := range []string{"skills", "prompts"} {
		mux.HandleFunc("GET /api/"+kind, func(w http.ResponseWriter, _ *http.Request) { s.listResources(w, kind) })
		mux.HandleFunc("PUT /api/"+kind+"/{name}", func(w http.ResponseWriter, r *http.Request) { s.putResource(w, r, kind) })
		mux.HandleFunc("DELETE /api/"+kind+"/{name}", func(w http.ResponseWriter, r *http.Request) { s.deleteResource(w, r, kind) })
	}
}

// upload takes one file as multipart field "file".
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, uploads.MaxBytes+1<<20)
	file, header, err := r.FormFile("file")
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		fail(w, http.StatusRequestEntityTooLarge, errors.New("This file is larger than 25 MB."))
		return
	}
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("Send the file as multipart field \"file\", at most 25 MB."))
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	up, err := s.saveUpload(r.URL.Query().Get("chat"), header.Filename, data)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	created201(w, up)
}

// getUpload returns an attachment: an image to show in the chat, any
// other file as a download. Uploads never change, so clients may keep
// them.
func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) {
	up, data, temporary, err := s.openUpload(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if temporary {
		// A file of a temporary chat must not outlive it in a cache.
		h.Set("Cache-Control", "no-store")
	}
	h.Set("Content-Type", "application/octet-stream")
	if up.Kind == "image" {
		h.Set("Content-Type", up.Mime) // one of four image types, by content
	} else {
		h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", up.Name))
	}
	_, _ = w.Write(data)
}

// Model is one entry of the model picker.
type Model struct {
	ID        string `json:"id"` // "provider/id", as a bot's profile stores it
	Name      string `json:"name"`
	Vision    bool   `json:"vision"`    // takes images; clients warn before sending one otherwise
	Reasoning bool   `json:"reasoning"` // has thinking levels
	Simulated bool   `json:"simulated"` // paced like a Mac Studio by the mac-studio-sim extension
	Provider  string `json:"provider"`  // who serves it: "ollama" or "openrouter"
	// Host is where the model runs, with the words for it; Hosted and
	// HostedShort are the line a picker shows beside the model's name
	// ("OpenRouter API, paced like a Mac Studio M5 Max 64GB";
	// "OpenRouter · simulated Mac"). Made here and nowhere else (see
	// hostOf), so that a new host needs no change in any client.
	Host        Host   `json:"host"`
	Hosted      string `json:"hosted"`
	HostedShort string `json:"hosted_short"`
	// Available is false when the server has no key for the provider;
	// Reason then says so in words.
	Available     bool   `json:"available"`
	Reason        string `json:"reason,omitempty"`
	ContextWindow int64  `json:"context_window,omitempty"`
	// WebBuiltin marks OpenRouter's ":online" models, which search the
	// web on the provider's side.
	WebBuiltin bool `json:"web_builtin,omitempty"`
}

// providerOf maps pi's provider names to the proxy's upstreams.
var providerOf = map[string]string{"ollama-cloud": "ollama", "openrouter": "openrouter"}

// Host is where a model is hosted: an id for programs, a label and a
// short label for people, and the kind: "cloud" (somebody else's
// computers, over their API) or "local" (a machine of the owner's).
type Host struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Short string `json:"short"`
	Kind  string `json:"kind"`
}

// hosts are the hosts this server knows, by the proxy's upstream. THE
// one place they are named: a further one (a real Mac in the room,
// kind "local") is a line here, and every client shows it.
var hosts = map[string]Host{
	"ollama":     {ID: "ollama", Label: "Ollama API", Short: "Ollama", Kind: "cloud"},
	"openrouter": {ID: "openrouter", Label: "OpenRouter API", Short: "OpenRouter", Kind: "cloud"},
}

// hostOf is the host of a provider. One that is not in the table is
// shown by its own name rather than not at all.
func hostOf(provider, piProvider string) Host {
	if h, ok := hosts[provider]; ok {
		return h
	}
	name := provider
	if name == "" {
		name = piProvider
	}
	return Host{ID: name, Label: name, Short: name, Kind: "cloud"}
}

// setHost fills in where the model runs. A simulated model runs at its
// upstream's host and is only slowed down to the speed of the machine
// pace names ("M5 Max 64GB"): both facts are in the line, since "is it
// on my Mac?" is what the line is read for.
func (m *Model) setHost(piProvider, pace string) {
	m.Host = hostOf(m.Provider, piProvider)
	m.Hosted, m.HostedShort = m.Host.Label, m.Host.Short
	if m.Simulated {
		m.Hosted += ", paced like a Mac Studio " + pace
		m.Hosted = strings.TrimSpace(m.Hosted)
		m.HostedShort += " · simulated Mac"
	}
}

// HasVision reports whether a model takes images. A model that is not
// in the list is taken to: the provider then decides.
func (s *Server) HasVision(model string) bool {
	list, err := s.configuredModels()
	if err != nil {
		return true
	}
	for _, m := range list {
		if m.ID == model {
			return m.Vision
		}
	}
	return true
}

// models lists what pi is configured with. It reads the same
// models.json pi does, so no pi has to run to fill the picker.
func (s *Server) models(w http.ResponseWriter, _ *http.Request) {
	list, err := s.configuredModels()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"models": list})
}

type piModel struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Input         []string `json:"input"`
	Reasoning     bool     `json:"reasoning"`
	ContextWindow int64    `json:"contextWindow"`
}

func (s *Server) configuredModels() ([]Model, error) {
	var cfg struct {
		Providers map[string]struct {
			Models []piModel `json:"models"`
		} `json:"providers"`
	}
	if err := readJSONFile(filepath.Join(s.Config, "pi", "models.json"), &cfg); err != nil {
		return nil, err
	}
	list := []Model{}
	byID := map[string]piModel{}
	for provider, p := range cfg.Providers {
		for _, m := range p.Models {
			byID[provider+"/"+m.ID] = m
			list = append(list, s.toModel(provider+"/"+m.ID, provider, m, false, ""))
		}
	}
	list = append(list, s.simulatedModels(byID)...)
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

// toModel describes one model; piProvider is the provider that really
// serves it (for a simulated model, its upstream's, and pace the
// machine it is slowed down to).
func (s *Server) toModel(id, piProvider string, m piModel, sim bool, pace string) Model {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	model := Model{ID: id, Name: name, Vision: slices.Contains(m.Input, "image"), Reasoning: m.Reasoning, Simulated: sim,
		Provider: providerOf[piProvider], ContextWindow: m.ContextWindow, WebBuiltin: strings.HasSuffix(m.ID, ":online")}
	model.setHost(piProvider, pace)
	model.Available = s.Providers == nil || s.Providers[model.Provider]
	if !model.Available {
		model.Reason = "The server has no API key for " + model.Provider + "."
	}
	return model
}

// simulatedModels are the mac-studio-sim provider's: cloud models whose
// answers are paced to the speed of a Mac Studio M5 Max. The extension
// registers them in pi at run time; here they are derived from its
// config so the picker shows them too.
func (s *Server) simulatedModels(upstreams map[string]piModel) []Model {
	var cfg struct {
		Label  string `json:"label"`
		Models map[string]struct {
			Upstream struct{ Provider, Model string } `json:"upstream"`
			// ContextWindow is what fits in the simulated Mac's memory,
			// when that is less than the cloud model's window.
			ContextWindow int64 `json:"contextWindow"`
		} `json:"models"`
	}
	if readJSONFile(filepath.Join(s.Config, "pi", "extensions", "mac-studio-sim", "config.json"), &cfg) != nil {
		return nil
	}
	var list []Model
	for id, m := range cfg.Models {
		up, ok := upstreams[m.Upstream.Provider+"/"+m.Upstream.Model]
		if !ok {
			continue
		}
		// The label is "sim M5 Max 64GB": without its first word it
		// is the machine.
		model := s.toModel("mac-studio-sim/"+id, m.Upstream.Provider, up, true, strings.TrimPrefix(cfg.Label, "sim "))
		model.Name = up.Name + " (" + cfg.Label + ")"
		if m.ContextWindow > 0 && m.ContextWindow < model.ContextWindow {
			model.ContextWindow = m.ContextWindow
		}
		list = append(list, model)
	}
	return list
}

func readJSONFile(file string, v any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// resource is a skill or a prompt template: one Markdown file a user
// edits through the clients. Bots cannot: the config volume is
// read-only in their container.
type resource struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

var resourceNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// resourceFile maps a name to its file: skills/<name>/SKILL.md or
// prompts/<name>.md.
func (s *Server) resourceFile(kind, name string) string {
	if kind == "skills" {
		return filepath.Join(s.Config, "skills", name, "SKILL.md")
	}
	return filepath.Join(s.Config, "prompts", name+".md")
}

func (s *Server) listResources(w http.ResponseWriter, kind string) {
	entries, _ := os.ReadDir(filepath.Join(s.Config, kind))
	list := []resource{}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".md")
		if !resourceNameRE.MatchString(name) {
			continue
		}
		if data, err := os.ReadFile(s.resourceFile(kind, name)); err == nil {
			list = append(list, resource{Name: name, Content: string(data)})
		}
	}
	writeJSON(w, map[string]any{kind: list})
}

func (s *Server) putResource(w http.ResponseWriter, r *http.Request, kind string) {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	var body resource
	name := r.PathValue("name")
	if !readJSON(w, r, &body) {
		return
	}
	if !resourceNameRE.MatchString(name) || strings.TrimSpace(body.Content) == "" {
		fail(w, http.StatusBadRequest, fmt.Errorf("Bad name or empty content (names: a-z, 0-9, -)."))
		return
	}
	file := s.resourceFile(kind, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(file, []byte(body.Content), 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.reloadAll()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) deleteResource(w http.ResponseWriter, r *http.Request, kind string) {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	name := r.PathValue("name")
	if !resourceNameRE.MatchString(name) {
		fail(w, http.StatusBadRequest, errors.New("Bad name."))
		return
	}
	target := s.resourceFile(kind, name)
	if kind == "skills" {
		target = filepath.Dir(target)
	}
	if err := os.RemoveAll(target); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.reloadAll()
	writeJSON(w, map[string]bool{"ok": true})
}

// reloadAll restarts the pi processes: skills and prompts are read when
// pi starts.
func (s *Server) reloadAll() {
	list, _ := s.Bots.List()
	for _, b := range list {
		s.Chats.Invalidate(b.ID)
	}
}

// fileEntry is one row of the file browser.
type fileEntry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// files browses the agent's home: a directory comes back as a listing,
// a file as a download.
//
// Everything in the home was written by a bot or fetched from the web,
// so a file is never shown in the page's own origin: it is sent as an
// attachment, with a policy that forbids it everything in case a
// browser opens it anyway.
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	rel := strings.Trim(r.URL.Query().Get("path"), "/")
	if rel == "" {
		rel = "."
	}
	if !fs.ValidPath(rel) {
		fail(w, http.StatusBadRequest, errors.New("Bad path."))
		return
	}
	if strings.HasPrefix(rel, "temporary/") {
		s.temporaryFile(w, r, strings.TrimPrefix(rel, "temporary/"))
		return
	}
	// (Not a plain open: a FIFO a bot left there would block it.)
	f, st, err := safefile.OpenOrDir(s.HomeRoot, rel)
	if err != nil {
		fail(w, http.StatusNotFound, fs.ErrNotExist)
		return
	}
	defer f.Close()
	if st.IsDir() {
		if r.URL.Query().Has("inline") {
			failNotImage(w)
			return
		}
		s.listDir(w, rel)
		return
	}
	serveFile(w, r, f, st, rel)
}

func (s *Server) temporaryFile(w http.ResponseWriter, r *http.Request, rel string) {
	chatID, name, ok := strings.Cut(rel, "/")
	if !ok || s.TempUploads == nil || s.Chats.TemporaryByID(chatID) == nil {
		fail(w, http.StatusNotFound, fs.ErrNotExist)
		return
	}
	f, st, err := s.TempUploads.OpenWorkspace(chatID, name)
	if err != nil {
		fail(w, http.StatusNotFound, fs.ErrNotExist)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-store")
	serveFile(w, r, f, st, name)
}

func serveFile(w http.ResponseWriter, r *http.Request, f *os.File, st fs.FileInfo, rel string) {
	if r.URL.Query().Has("inline") {
		serveInlineImage(w, r, f, st)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(rel)))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// maxInlineImage is the largest picture served for display.
const maxInlineImage = 20 << 20

// inlineTypes are the picture formats served with their own type: the
// ones a browser draws and never runs. An SVG is not among them, it can
// carry script; clients fetch its text and draw it under their own
// rules.
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func failNotImage(w http.ResponseWriter) {
	fail(w, http.StatusUnsupportedMediaType, errors.New("This file is not a picture that can be shown (PNG, JPEG, GIF or WebP up to 20 MB)."))
}

// serveInlineImage is files?inline=image: a picture a bot made, for a
// client to show in the conversation. The type is taken from the file's
// first bytes, never from its name: a bot names its files, and an HTML
// page called chart.png must not be served as anything a browser would
// open. nosniff keeps the browser to the type that is sent, and the
// sandbox policy stays as for a download.
func serveInlineImage(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, st fs.FileInfo) {
	if r.URL.Query().Get("inline") != "image" || st.Size() > maxInlineImage {
		failNotImage(w)
		return
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	kind := http.DetectContentType(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil || !inlineTypes[kind] {
		failNotImage(w)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	// The person's own data: their browser may keep it, a proxy on the
	// way may not. ServeContent answers a revalidation by the file's
	// time with 304.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, max-age=300")
	}
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func (s *Server) listDir(w http.ResponseWriter, rel string) {
	entries, err := fs.ReadDir(s.HomeRoot.FS(), rel)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	list := []fileEntry{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		list = append(list, fileEntry{Name: e.Name(), Dir: e.IsDir(), Size: info.Size(), Modified: info.ModTime()})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Dir != list[j].Dir {
			return list[i].Dir
		}
		return list[i].Name < list[j].Name
	})
	if rel == "." {
		rel = ""
	}
	writeJSON(w, map[string]any{"path": rel, "entries": list})
}
