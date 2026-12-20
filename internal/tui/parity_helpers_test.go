package tui

import (
	"sort"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// fakeAdmin is the fake server's side of everything beyond chatting.
// It is embedded in fakeBackend and shares its mutex.
type fakeAdmin struct {
	info      *client.Info
	infoErr   error
	calls     []string // "verb what", in order
	searches  []string // the queries of Search
	patches   []map[string]any
	skills    map[string]string
	prompts   map[string]string
	memory    map[string]string // name → content; the version is "v"+content
	conflict  bool              // PutMemoryIf answers 409
	dirs      map[string][]client.FileEntry
	homeFiles map[string]string
	upload    *client.Upload
	uploadErr error
	botsErr   error
	failWith  error  // the next admin call fails with it
	failOn    string // when set: only a call that starts so fails with failWith
}

func (b *fakeBackend) call(s string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, s)
	if b.failOn != "" && !strings.HasPrefix(s, b.failOn) {
		return nil
	}
	err := b.failWith
	b.failWith = nil
	return err
}

func (b *fakeBackend) called(prefix string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func (b *fakeBackend) Info() (*client.Info, error) {
	if b.info == nil {
		return &client.Info{}, b.infoErr
	}
	return b.info, b.infoErr
}

func (b *fakeBackend) RenameChat(bot, chat, name string) error {
	return b.call("rename " + bot + "/" + chat + "=" + name)
}

func (b *fakeBackend) CreateBot(bot bots.Bot) (*bots.Bot, error) {
	b.mu.Lock()
	b.madeBots = append(b.madeBots, bot)
	b.mu.Unlock()
	return &bots.Bot{ID: "b9", Name: bot.Name}, b.call("create " + bot.Name)
}

func (b *fakeBackend) DraftAvatarPrompt(name, role, persona string) (string, error) {
	return "A profile picture for a personal assistant called \"" + name + "\".", b.call("draft prompt " + name)
}

func (b *fakeBackend) GenerateDraftAvatar(prompt string) (string, error) {
	if err := b.call("draft generate"); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.avatarPrompts = append(b.avatarPrompts, prompt)
	return "dv" + itoa(len(b.avatarPrompts)), nil
}

func (b *fakeBackend) DraftAvatarPreview(preview string) ([]byte, error) {
	return []byte("\x89PNG draft " + preview), b.call("draft preview " + preview)
}

func (b *fakeBackend) PatchBot(id string, fields map[string]any) (*bots.Bot, error) {
	if err := b.call("patch " + id); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.patches = append(b.patches, fields)
	var out bots.Bot
	for i := range b.bots {
		if b.bots[i].ID != id {
			continue
		}
		bot := &b.bots[i].Bot
		for k, v := range fields {
			switch k {
			case "name":
				bot.Name = v.(string)
			case "persona":
				bot.Persona = v.(string)
			case "model":
				bot.Model = v.(string)
			case "thinking":
				bot.Thinking = v.(string)
			case "web":
				bot.Web = v.(bool)
			case "skills":
				bot.Skills = v.([]string)
			case "disabled_tools":
				bot.DisabledTools = v.([]string)
			case "accent":
				bot.Accent = v.(string)
			case "browser":
				bot.Browser = v.(bool)
			case "browser_submit":
				bot.BrowserSubmit = v.(string)
			case "browser_domains":
				bot.BrowserDomains = v.([]string)
			case "vault":
				bot.Vault = v.([]string)
			}
		}
		out = *bot
	}
	return &out, nil
}

func (b *fakeBackend) DeleteBot(id string) error { return b.call("delete-bot " + id) }
func (b *fakeBackend) DuplicateBot(id string) (*bots.Bot, error) {
	return &bots.Bot{ID: "b8", Name: "Ada copy"}, b.call("duplicate " + id)
}
func (b *fakeBackend) PutAvatar(id string, pic []byte) error {
	return b.call("avatar " + id + " " + string(pic))
}

func (b *fakeBackend) store(kind string) map[string]string {
	if kind == "skills" {
		return b.skills
	}
	return b.prompts
}

func (b *fakeBackend) Resources(kind string) ([]client.Resource, error) {
	if err := b.call("list " + kind); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []client.Resource
	for name, content := range b.store(kind) {
		out = append(out, client.Resource{Name: name, Content: content})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (b *fakeBackend) PutResource(kind, name, content string) error {
	if err := b.call("put " + kind + "/" + name); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.store(kind)[name] = content
	return nil
}

func (b *fakeBackend) DeleteResource(kind, name string) error {
	if err := b.call("rm " + kind + "/" + name); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.store(kind), name)
	return nil
}

func (b *fakeBackend) Browse(path string) (*client.Dir, []byte, error) {
	if err := b.call("browse " + path); err != nil {
		return nil, nil, err
	}
	if entries, ok := b.dirs[path]; ok {
		return &client.Dir{Path: path, Entries: entries}, nil, nil
	}
	if content, ok := b.homeFiles[path]; ok {
		return nil, []byte(content), nil
	}
	return nil, nil, &client.Error{Status: 404, Message: "not found"}
}

func (b *fakeBackend) Memory(string) ([]client.MemoryFile, error) {
	if err := b.call("memory"); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var names []string
	for name := range b.memory {
		names = append(names, name)
	}
	sort.Strings(names) // MEMORY.md sorts before memory/…
	var out []client.MemoryFile
	for _, name := range names {
		out = append(out, client.MemoryFile{Name: name, Content: b.memory[name], Version: "v" + b.memory[name]})
	}
	return out, nil
}

func (b *fakeBackend) PutMemoryIf(_, name, content, ifVersion string) (string, error) {
	if err := b.call("put-memory " + name + " if=" + ifVersion); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, exists := b.memory[name]
	// As the server: a save that names a version is refused when the
	// file is no longer that version ("new": when it exists at all).
	stale := ifVersion != "" && ifVersion != client.NewMemoryFile && ifVersion != "v"+b.memory[name]
	if b.conflict || stale || (ifVersion == client.NewMemoryFile && exists) {
		return "", &client.Error{Status: 409, Code: "conflict", Message: "the file changed"}
	}
	if b.memory[name] = content; content == "" {
		delete(b.memory, name)
	}
	return "v" + content, nil
}

func (b *fakeBackend) UpdateIndex(_ string, change func(string) string) error {
	if err := b.call("update-index"); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.memory[client.MemoryIndex] = change(b.memory[client.MemoryIndex])
	return nil
}

var errRefused = &client.Error{Status: 401, Code: "auth", Message: "authentication required"}

// ---- level 3: schedules and the profile picture from a prompt ----

// fakeLevel3 is the fake server's side of them. Embedded in
// fakeBackend; it shares its mutex through call().
type fakeLevel3 struct {
	schedules    []client.Schedule
	timezone     string
	schedUpdates []map[string]any
	schedMade    []client.NewSchedule
	schedRuns    []client.ScheduleRun // what ScheduleRuns answers
	// runsLeft: how many more list answers show a started run as running.
	runsLeft      int
	avatarPrompts []string // what GenerateAvatar was asked for
	previewGone   bool     // UseAvatar and AvatarPreview answer 404
}

func (b *fakeBackend) scheduleList(bot string) *client.ScheduleList {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := &client.ScheduleList{Timezone: first(b.timezone, "Europe/Sofia"), MaxPerBot: 20}
	for i := range b.schedules {
		s := &b.schedules[i]
		if s.Running {
			if b.runsLeft > 0 {
				b.runsLeft--
			} else {
				s.Running = false
				s.LastRun = &client.ScheduleRun{At: time.Unix(990, 0), Status: "ok", Chat: "c2"}
			}
		}
		if bot == "" || s.Bot == bot {
			out.Schedules = append(out.Schedules, *s)
		}
	}
	return out
}

func (b *fakeBackend) Schedules(bot string) (*client.ScheduleList, error) {
	return b.scheduleList(bot), b.call("schedules " + bot)
}

func (b *fakeBackend) AllSchedules() (*client.ScheduleList, error) {
	return b.scheduleList(""), b.call("schedules all")
}

func (b *fakeBackend) CreateSchedule(bot string, s client.NewSchedule) (*client.Schedule, error) {
	if err := b.call("schedule create " + bot); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.schedMade = append(b.schedMade, s)
	made := client.Schedule{ID: "s9", Bot: bot, Title: s.Title, Prompt: s.Prompt, Rule: s.Rule, Summary: "Daily at " + s.Rule.Time, Keep: s.Keep, Enabled: s.Enabled == nil || *s.Enabled, Model: s.Model, Thinking: s.Thinking}
	b.schedules = append(b.schedules, made)
	return &made, nil
}

func (b *fakeBackend) UpdateSchedule(bot, id string, fields map[string]any) (*client.Schedule, error) {
	if err := b.call("schedule update " + id); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.schedUpdates = append(b.schedUpdates, fields)
	for i := range b.schedules {
		s := &b.schedules[i]
		if s.ID != id {
			continue
		}
		if v, ok := fields["enabled"].(bool); ok {
			s.Enabled = v
		}
		if v, ok := fields["title"].(string); ok {
			s.Title = v
		}
		if v, ok := fields["model"].(string); ok {
			s.Model = v
		}
		if v, ok := fields["thinking"].(string); ok {
			s.Thinking = v
		}
		if v, ok := fields["prompt"].(string); ok {
			s.Prompt = v
		}
		if v, ok := fields["keep"].(int); ok {
			s.Keep = v
		}
		if v, ok := fields["rule"].(client.Rule); ok {
			s.Rule, s.Summary = v, "The server's words for "+v.Words()
		}
		return s, nil
	}
	return nil, &client.Error{Status: 404, Message: "no such schedule", Code: "not_found"}
}

func (b *fakeBackend) DeleteSchedule(bot, id string) error {
	if err := b.call("schedule delete " + id); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.schedules {
		if b.schedules[i].ID == id {
			b.schedules = append(b.schedules[:i], b.schedules[i+1:]...)
			break
		}
	}
	return nil
}

func (b *fakeBackend) ScheduleRuns(bot, id string) ([]client.ScheduleRun, error) {
	return b.schedRuns, b.call("schedule runs " + id)
}

func (b *fakeBackend) RunSchedule(bot, id string) (*client.Schedule, error) {
	if err := b.call("schedule run " + id); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.schedules {
		if b.schedules[i].ID == id {
			b.schedules[i].Running = true
			return &b.schedules[i], nil
		}
	}
	return nil, &client.Error{Status: 404, Message: "no such schedule", Code: "not_found"}
}

func (b *fakeBackend) AvatarPrompt(bot string) (string, error) {
	return "A profile picture for a personal assistant called \"Ada\".", b.call("avatar prompt " + bot)
}

func (b *fakeBackend) GenerateAvatar(bot, prompt string) (string, error) {
	if err := b.call("avatar generate " + bot); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.avatarPrompts = append(b.avatarPrompts, prompt)
	return "pv" + itoa(len(b.avatarPrompts)), nil
}

func (b *fakeBackend) gone() error {
	if b.previewGone {
		return &client.Error{Status: 404, Message: "no such preview", Code: "not_found"}
	}
	return nil
}

func (b *fakeBackend) AvatarPreview(bot, preview string) ([]byte, error) {
	if err := b.gone(); err != nil {
		return nil, err
	}
	return []byte("\x89PNG preview " + preview), b.call("avatar preview " + preview)
}

func (b *fakeBackend) UseAvatar(bot, preview string) (*bots.Bot, error) {
	if err := b.gone(); err != nil {
		return nil, err
	}
	if err := b.call("avatar use " + preview); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.bots {
		if b.bots[i].ID == bot {
			b.bots[i].AvatarVersion++
			out := b.bots[i].Bot
			return &out, nil
		}
	}
	return &bots.Bot{ID: bot}, nil
}
