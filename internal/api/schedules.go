package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
)

// Scheduled tasks: prompts a bot is sent at set times, each in a new
// chat. Only these routes make or change one, and they are behind the
// password like everything else: a bot has no tool for it and cannot
// write the file they are kept in.

func (s *Server) scheduleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/schedules", s.listSchedules)
	mux.HandleFunc("GET /api/bots/{bot}/schedules", s.listSchedules)
	mux.HandleFunc("POST /api/bots/{bot}/schedules", s.createSchedule)
	mux.HandleFunc("PUT /api/bots/{bot}/schedules/{id}", s.putSchedule)
	mux.HandleFunc("DELETE /api/bots/{bot}/schedules/{id}", s.deleteSchedule)
	mux.HandleFunc("POST /api/bots/{bot}/schedules/{id}/run", s.runSchedule)
	mux.HandleFunc("GET /api/bots/{bot}/schedules/{id}/runs", s.scheduleRuns)
}

// ScheduleDeps is what the scheduler has this server do for a run.
// budget says why a bot's run must not start now (a daily cap), or "".
func (s *Server) ScheduleDeps(budget func(botID string) string) schedules.Deps {
	return schedules.Deps{
		Run: func(ctx context.Context, bot, name, prompt, model, thinking string, made func(string)) (string, error) {
			start := time.Now()
			s.Journal.Record(journal.Event{Kind: "schedule.start", Bot: bot})
			chat, err := s.Chats.RunOnce(ctx, bot, name, prompt, model, thinking, made)
			kind := "schedule.finish"
			if err != nil {
				kind = "schedule.failed"
			}
			s.Journal.Record(journal.Event{Kind: kind, Bot: bot, Chat: chat, Duration: time.Since(start).Microseconds()})
			return chat, err
		},
		Model: s.modelProblem,
		BotModel: func(bot string) string {
			b, err := s.Bots.Get(bot)
			if err != nil {
				return ""
			}
			return b.Model
		},
		Budget:        budget,
		Trash:         s.trashChat,
		Continued:     s.continued,
		AskMissed:     s.askMissedRun,
		MissedStarted: s.missedRunStarted,
	}
}

// modelProblem says why a model ("provider/id") cannot be chosen for a
// schedule, or used by its run, in a sentence for the person; "" when
// it can. The list is the one the model picker shows (GET /api/models),
// read anew each time: a model can leave the configuration, and a key
// can leave the server, between the day a task was made and its run.
func (s *Server) modelProblem(model string) string {
	list, err := s.configuredModels()
	if err != nil {
		return "The server's list of models cannot be read."
	}
	for _, m := range list {
		if m.ID != model {
			continue
		}
		if !m.Available {
			return m.Reason
		}
		return ""
	}
	return "The server has no model " + model + "."
}

// checkScheduleModel refuses a change that sets a model the server
// cannot use. was is the model the schedule has now: sending it back
// is no choice and is let through, so a task whose model has gone can
// still be renamed or switched off by a client that sends the whole
// form.
func (s *Server) checkScheduleModel(w http.ResponseWriter, change schedules.Change, was string) bool {
	if change.Model == nil {
		return true
	}
	model := strings.TrimSpace(*change.Model)
	if model == "" || model == was {
		return true
	}
	if why := s.modelProblem(model); why != "" {
		fail(w, http.StatusBadRequest, errors.New(why+" Choose a model from the list, or none for the bot's default."))
		return false
	}
	return true
}

// continued reports whether a chat holds more than one message of the
// person's: they answered a scheduled result, and it is a conversation
// of theirs now.
func (s *Server) continued(botID, chatID string) bool {
	sess, err := s.Sessions.Read(botID, chatID)
	if err != nil {
		return false
	}
	mine := 0
	for _, e := range sess.Entries {
		if e.Type == "message" && sessions.Role(e.Message) == "user" {
			mine++
		}
	}
	return mine > 1
}

// scheduleInfo is a schedule with its bot's name and role, for a list
// over all bots.
type scheduleInfo struct {
	schedules.Schedule
	BotName string `json:"bot_name"`
	BotRole string `json:"bot_role"`
}

func (s *Server) scheduleInfos(list []schedules.Schedule) []scheduleInfo {
	names, roles := map[string]string{}, map[string]string{}
	out := make([]scheduleInfo, 0, len(list))
	for _, sch := range s.Schedules.Shown(list...) {
		if s.Passive {
			sch.Running = s.awaitingResult(sch)
		}
		if _, ok := names[sch.Bot]; !ok {
			if b, err := s.Bots.Get(sch.Bot); err == nil {
				names[sch.Bot], roles[sch.Bot] = b.Name, b.Role
			}
		}
		out = append(out, scheduleInfo{Schedule: sch, BotName: names[sch.Bot], BotRole: roles[sch.Bot]})
	}
	return out
}

// listSchedules answers one bot's schedules, or everybody's. With them
// comes what an editor needs to word the times: the zone the clock
// times are in, the server's time, and the cap.
func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("bot")
	if botID != "" {
		if _, err := s.Bots.Get(botID); err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
	}
	loc := s.Schedules.Location()
	writeJSON(w, map[string]any{
		"schedules":   s.scheduleInfos(s.Schedules.List(botID)),
		"timezone":    loc.String(),
		"now":         time.Now().In(loc).Format(time.RFC3339),
		"max_per_bot": schedules.MaxPerBot,
	})
}

// failSchedule answers a store error: 404 for an unknown schedule, 409
// busy for one that runs, 400 for one that cannot be stored as sent.
func failSchedule(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, schedules.ErrNotFound):
		fail(w, http.StatusNotFound, sessions.ErrNotFound)
	case errors.Is(err, schedules.ErrBusy):
		failCode(w, http.StatusConflict, "busy", "This schedule is already running.")
	case errors.Is(err, schedules.ErrInvalid):
		fail(w, http.StatusBadRequest, errors.New(strings.TrimPrefix(err.Error(), schedules.ErrInvalid.Error()+": ")))
	default:
		fail(w, http.StatusInternalServerError, err)
	}
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	bot, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	var change schedules.Change
	if !readJSON(w, r, &change) {
		return
	}
	if !s.checkScheduleModel(w, change, "") {
		return
	}
	sch, err := s.Schedules.Create(bot.ID, change)
	if err != nil {
		failSchedule(w, err)
		return
	}
	created201(w, s.scheduleInfos([]schedules.Schedule{sch})[0])
}

func (s *Server) putSchedule(w http.ResponseWriter, r *http.Request) {
	var change schedules.Change
	if !readJSON(w, r, &change) {
		return
	}
	if change.Model != nil {
		// Only a change of the model needs the stored one looked up; an
		// unknown schedule is answered by Update below.
		old, _ := s.Schedules.Get(r.PathValue("bot"), r.PathValue("id"))
		if !s.checkScheduleModel(w, change, old.Model) {
			return
		}
	}
	sch, err := s.Schedules.Update(r.PathValue("bot"), r.PathValue("id"), change)
	if err != nil {
		failSchedule(w, err)
		return
	}
	writeJSON(w, s.scheduleInfos([]schedules.Schedule{sch})[0])
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	if err := s.Schedules.Delete(r.PathValue("bot"), r.PathValue("id")); err != nil {
		failSchedule(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// runSchedule is "run now": the run is queued behind whatever the
// scheduler is doing, and the answer does not wait for it.
func (s *Server) runSchedule(w http.ResponseWriter, r *http.Request) {
	botID, id := r.PathValue("bot"), r.PathValue("id")
	sch, err := s.Schedules.Get(botID, id)
	if err != nil {
		failSchedule(w, err)
		return
	}
	if s.Passive {
		if !s.forwardRun(w, r.Context(), sch) {
			return
		}
	} else if err := s.Schedules.RunNow(botID, id); err != nil {
		failSchedule(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	writeJSONBody(w, s.scheduleInfos([]schedules.Schedule{sch})[0])
}

// runInfo is a past run as the history shows it.
type runInfo struct {
	schedules.Run
	// ChatDeleted: the run made a chat that is not there any more
	// (deleted, or removed by the schedule's keep). Chat is then left
	// out, so that no client links to a 404.
	ChatDeleted bool `json:"chat_deleted,omitempty"`
}

// scheduleRuns answers the remembered runs of a schedule, newest first.
func (s *Server) scheduleRuns(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("bot")
	runs, err := s.Schedules.Runs(botID, r.PathValue("id"))
	if err != nil {
		failSchedule(w, err)
		return
	}
	out := make([]runInfo, 0, len(runs))
	for _, run := range runs {
		info := runInfo{Run: run}
		if run.Chat != "" && !s.chatExists(botID, run.Chat) {
			info.Chat, info.ChatDeleted = "", true
		}
		out = append(out, info)
	}
	writeJSON(w, map[string]any{"runs": out, "max": schedules.MaxRuns})
}

// chatExists reports whether a chat of the bot has a session file. A
// run is in the history only once it is over, so a chat without a file
// is one that never got an answer or was deleted. A home that cannot be
// read says neither, so the chat is not called deleted for it.
func (s *Server) chatExists(botID, chatID string) bool {
	_, err := s.Sessions.Find(botID, chatID)
	return !errors.Is(err, sessions.ErrNotFound)
}

// trashChat moves a chat's session file to the home's trash, where it
// keeps its file name: that is what restoreChat needs to put it back.
// Its read mark and its place in a schedule's results go with it.
func (s *Server) trashChat(botID, chatID string) error {
	importLock.Lock()
	defer importLock.Unlock()
	s.Chats.Close(chatID)
	file, err := s.Sessions.Find(botID, chatID)
	if err == nil {
		err = s.Home.Rename(file, trashDir(botID)+"/"+path.Base(file))
	} else if errors.Is(err, sessions.ErrNotFound) {
		err = nil // it never got a file
	}
	if err != nil {
		return err
	}
	s.dropMarks(chatID)
	if s.Schedules != nil {
		s.Schedules.ForgetChats(chatID)
	}
	return nil
}
