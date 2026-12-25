package client

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

// What level 3 of the API added (docs/API.md): scheduled tasks,
// pictures from a prompt (the bots' tool and the profile picture), and
// the files a bot wrote. A client asks Info().Supports(3) first: an
// older server answers these routes with a 404 that explains nothing.

// ErrTooOld3 is ErrTooOld for what came with level 3.
var ErrTooOld3 = errors.New("the server is too old for this (it needs assistants 0.4.1 or newer)")

// ScheduleRun is how a schedule's last run went.
type ScheduleRun struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`          // ok, failed, timeout, skipped
	Chat   string    `json:"chat,omitempty"`  // the chat it made, if it got that far (may be deleted since)
	Error  string    `json:"error,omitempty"` // why, in words, for every status but ok
	// From level 5 on (see schedmodel.go): when the run ended, the
	// model its chat was started with, and, in the history only, that
	// the chat it made is gone (Chat is then empty).
	Finished    *time.Time `json:"finished,omitempty"`
	Model       string     `json:"model,omitempty"`
	ChatDeleted bool       `json:"chat_deleted,omitempty"`
}

// Schedule sends a bot a prompt at set times; every run is a new chat.
type Schedule struct {
	ID      string `json:"id"`
	Bot     string `json:"bot"`
	BotName string `json:"bot_name"`
	BotRole string `json:"bot_role"` // the bot's role, "" without one (level 5)
	Title   string `json:"title"`
	Prompt  string `json:"prompt"`
	Rule    Rule   `json:"rule"`
	// Summary is the rule in words, made by the server ("Daily at 07:30").
	Summary string `json:"summary"`
	// Model is the model the runs use (level 5); "": the bot's model,
	// as it is when a run starts.
	Model string `json:"model,omitempty"`
	// Thinking is the thinking level the runs use (level 7); "": the
	// bot's level, as it is when a run starts. "off" is a level.
	Thinking string `json:"thinking,omitempty"`
	Enabled  bool   `json:"enabled"`
	// DisabledBy says why the server switched it off itself: "failures"
	// or "done" (a once rule has run, or its time was missed).
	DisabledBy string       `json:"disabled_by,omitempty"`
	Keep       int          `json:"keep"`
	Created    time.Time    `json:"created"`
	NextRun    *time.Time   `json:"next_run,omitempty"` // nil while it is off
	LastRun    *ScheduleRun `json:"last_run,omitempty"` // nil before the first
	Failures   int          `json:"failures"`
	Running    bool         `json:"running"` // a run is in flight or waits for its turn
	// RunningChat is the chat the run in flight works in, where it can
	// be watched; "" while the run waits, and from an older server.
	RunningChat string `json:"running_chat,omitempty"`
}

// ScheduleList is a list answer: the schedules, oldest first, and the
// clock they are meant in.
type ScheduleList struct {
	Schedules []Schedule `json:"schedules"`
	Timezone  string     `json:"timezone"`
	// Now is the server's time in that zone, for a client whose own
	// clock or zone differs.
	Now       time.Time `json:"now"`
	MaxPerBot int       `json:"max_per_bot"`
}

// Zone is the server's time zone, in which the times of a list are
// shown. A machine that does not know the zone's name falls back to
// the offset the server's own "now" carries, which is right for today.
func (l *ScheduleList) Zone() *time.Location {
	if l.Timezone != "" {
		if loc, err := time.LoadLocation(l.Timezone); err == nil {
			return loc
		}
	}
	if !l.Now.IsZero() {
		return l.Now.Location()
	}
	return time.UTC
}

// NewSchedule is the body of a create. Enabled nil: on. Keep 0: the
// server's default.
type NewSchedule struct {
	Title   string `json:"title,omitempty"`
	Prompt  string `json:"prompt"`
	Rule    Rule   `json:"rule"`
	Enabled *bool  `json:"enabled,omitempty"`
	Keep    int    `json:"keep,omitempty"`
	// Model (level 5): "" for the bot's default. A caller checks
	// Info().Supports(5) before it sets one: an older server takes the
	// schedule and drops the model without a word.
	Model string `json:"model,omitempty"`
	// Thinking (level 7): "" for the bot's default. "off" is a level.
	// A caller checks Info().Supports(7) before it sets one.
	Thinking string `json:"thinking,omitempty"`
}

func schedulesPath(botID string) string {
	return "/api/bots/" + url.PathEscape(botID) + "/schedules"
}

// Schedules lists a bot's schedules.
func (c *Client) Schedules(botID string) (*ScheduleList, error) {
	var out ScheduleList
	return &out, c.json("GET", schedulesPath(botID), nil, &out)
}

// AllSchedules lists the schedules of all bots.
func (c *Client) AllSchedules() (*ScheduleList, error) {
	var out ScheduleList
	return &out, c.json("GET", "/api/schedules", nil, &out)
}

// CreateSchedule makes a schedule. A rule the server cannot read is a
// 400 whose text names the fix.
func (c *Client) CreateSchedule(botID string, s NewSchedule) (*Schedule, error) {
	var out Schedule
	return &out, c.json("POST", schedulesPath(botID), s, &out)
}

// UpdateSchedule changes the fields sent (title, prompt, rule,
// enabled, keep, from level 5 model and from level 7 thinking, where
// "" is the bot's default); the others stay.
func (c *Client) UpdateSchedule(botID, id string, fields map[string]any) (*Schedule, error) {
	var out Schedule
	return &out, c.json("PUT", schedulesPath(botID)+"/"+url.PathEscape(id), fields, &out)
}

// DeleteSchedule removes a schedule; the chats its runs made stay.
func (c *Client) DeleteSchedule(botID, id string) error {
	return c.json("DELETE", schedulesPath(botID)+"/"+url.PathEscape(id), nil, nil)
}

// RunSchedule starts a run now, outside the plan. The answer does not
// wait for it: poll the list until Running is false. 409 (IsBusy) when
// it is already running or waiting.
func (c *Client) RunSchedule(botID, id string) (*Schedule, error) {
	var out Schedule
	return &out, c.json("POST", schedulesPath(botID)+"/"+url.PathEscape(id)+"/run", nil, &out)
}

// FindSchedule picks a bot's schedule by its id, or by its title when
// exactly one has it.
func FindSchedule(list []Schedule, idOrTitle string) (*Schedule, error) {
	var byTitle []*Schedule
	for i := range list {
		if list[i].ID == idOrTitle {
			return &list[i], nil
		}
		if idOrTitle != "" && strings.EqualFold(list[i].Title, idOrTitle) {
			byTitle = append(byTitle, &list[i])
		}
	}
	switch len(byTitle) {
	case 1:
		return byTitle[0], nil
	case 0:
		return nil, errors.New("no schedule " + idOrTitle + " (see `assistants schedules`)")
	}
	return nil, errors.New("several schedules are titled " + idOrTitle + ": use the id")
}

// ---- a profile picture from a prompt ----

func avatarPath(botID string) string { return "/api/bots/" + url.PathEscape(botID) + "/avatar" }

// AvatarPrompt is the server's suggestion for the prompt of a bot's
// profile picture, made from its name and persona (no model is asked).
func (c *Client) AvatarPrompt(botID string) (string, error) {
	var out struct {
		Prompt string `json:"prompt"`
	}
	return out.Prompt, c.json("GET", avatarPath(botID)+"/prompt", nil, &out)
}

// GenerateAvatar makes a picture from the prompt and returns the id of
// its preview. Nothing is stored yet; each call is one picture of the
// day's cap. It takes 3 to 20 seconds.
func (c *Client) GenerateAvatar(botID, prompt string) (preview string, err error) {
	var out struct {
		Preview string `json:"preview"`
	}
	return out.Preview, c.json("POST", avatarPath(botID)+"/generate", map[string]string{"prompt": prompt}, &out)
}

// AvatarPreview loads a preview as it would be stored: a 256×256 PNG.
// 404 once the server has let go of it (15 minutes, or a restart).
func (c *Client) AvatarPreview(botID, preview string) ([]byte, error) {
	var data []byte
	return data, c.do("GET", avatarPath(botID)+"/preview/"+url.PathEscape(preview), nil, "", &data)
}

// UseAvatar makes a preview the bot's picture.
func (c *Client) UseAvatar(botID, preview string) (*bots.Bot, error) {
	var out bots.Bot
	return &out, c.json("POST", avatarPath(botID)+"/use", map[string]string{"preview": preview}, &out)
}

// IsNotFound reports the server's 404: a preview or a schedule that is
// gone.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404
}

// IsGone reports that the server itself says a thing is not there: a 404
// with its code. A 404 without one is a reverse proxy's that has no
// server behind it at the moment (one that is restarting), and says
// nothing about the thing.
func IsGone(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404 && e.Code != ""
}

// ProxyDown reports an answer that a proxy gave in the server's place.
func ProxyDown(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status >= 500 || e.Status == 404 && e.Code == "")
}

// PicturesText is the day's pictures for a usage line, "3 of 20
// pictures"; "" on a server that makes none.
func (i *Info) PicturesText() string {
	if i == nil || !i.Images.Enabled {
		return ""
	}
	n := strconv.FormatInt(i.Images.Used, 10)
	if i.Images.Limit > 0 {
		n += " of " + strconv.FormatInt(i.Images.Limit, 10)
	}
	if i.Images.Limit <= 0 && i.Images.Used == 1 {
		return n + " picture"
	}
	return n + " pictures"
}
