package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/schedules"
)

// Include the last result so a second click before replication cannot
// repeat a job that already finished. Summary depends on the local zone.
func scheduleRevision(s schedules.Schedule) string {
	s.Summary, s.Running, s.RunningChat = "", false, ""
	data, _ := json.Marshal(s)
	return replica.Hash(data)
}

// CoordinateSchedule accepts only the coordinator's own saved task.
// A newly edited peer task may still be waiting for its first sync.
func (s *Server) CoordinateSchedule(ctx context.Context, bot, id string, body json.RawMessage) (string, error) {
	var revision string
	if s.Passive || !s.FullSync || !s.Ready() || bot == "" || id == "" || json.Unmarshal(body, &revision) != nil {
		return "", replica.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	matches := func(sch schedules.Schedule) bool { return scheduleRevision(sch) == revision }
	if err := s.Schedules.RunNowIf(bot, id, matches); err != nil {
		if errors.Is(err, schedules.ErrBusy) {
			return "busy", nil
		}
		return "stale", nil
	}
	return "accepted", nil
}

// In-flight schedules are deliberately excluded from replication. Keep
// clients polling until the result arrives, without changing the store.
type pendingRun struct{ previous time.Time }

func lastRunTime(s schedules.Schedule) time.Time {
	if s.LastRun != nil {
		return s.LastRun.At
	}
	return time.Time{}
}

func (s *Server) awaitingResult(sch schedules.Schedule) bool {
	value, ok := s.forwarded.Load(sch.ID)
	if !ok {
		return false
	}
	if value.(*pendingRun).previous.Equal(lastRunTime(sch)) {
		return true
	}
	s.forwarded.CompareAndDelete(sch.ID, value)
	return false
}

func (s *Server) forwardRun(w http.ResponseWriter, ctx context.Context, sch schedules.Schedule) bool {
	if s.ScheduleRelay == nil {
		fail(w, 503, errors.New("Run this task on the coordinator. Forwarding requires full sync."))
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	body, _ := json.Marshal(scheduleRevision(sch))
	reply, err := s.ScheduleRelay(ctx, sch.Bot, sch.ID, body)
	if err != nil {
		fail(w, 503, errors.New("No confirmation from the coordinator. Check past runs there before retrying."))
		return false
	}
	switch reply {
	case "accepted", "busy":
		pending := &pendingRun{previous: lastRunTime(sch)}
		s.forwarded.Store(sch.ID, pending)
		// Bound the wait if sync stops or the task is deleted.
		time.AfterFunc(s.Schedules.RunTimeout()+2*time.Minute, func() { s.forwarded.CompareAndDelete(sch.ID, pending) })
		if reply == "busy" {
			failSchedule(w, schedules.ErrBusy)
			return false
		}
		return true
	case "stale":
		failCode(w, http.StatusPreconditionFailed, "conflict", "This task differs on the coordinator. Wait for sync and try again.")
	default:
		fail(w, 503, errors.New("The coordinator could not confirm the run."))
	}
	return false
}
