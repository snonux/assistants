package schedules

import (
	"log"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

const (
	missedApproved = "approved"
	missedDeclined = "declined"
	missedConsumed = "consumed"
)

type missedRun struct {
	Chat     string    `json:"chat"`
	At       time.Time `json:"at"`
	Asked    time.Time `json:"asked"`
	Posted   bool      `json:"posted,omitempty"`
	Decision string    `json:"decision,omitempty"`
}

// recoverMissed coalesces the slots missed while the daemon was absent
// into one question per schedule. Its regular cadence moves on.
func (s *Scheduler) saveMissedSlots() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.missedBefore.IsZero() {
		return true
	}
	now := s.now()
	for _, e := range s.data.Schedules {
		if !e.Enabled || e.NextRun == nil || !e.NextRun.Before(s.missedBefore) {
			continue
		}
		before := *e
		at := e.NextRun.UTC()
		if old := e.Missed; old == nil || old.Decision == missedDeclined || old.Decision == missedConsumed {
			e.Missed = &missedRun{Chat: bots.NewID(), At: at, Asked: now.UTC()}
		}
		s.advanceLocked(e, now)
		e.recordLocked(Run{At: at, Status: Skipped, Error: "missed while the server was offline"})
		if err := s.saveLocked(); err != nil {
			*e = before
			log.Printf("schedules: recording a missed run: %v", err)
			return false
		}
	}
	s.missedBefore = time.Time{}
	return true
}

func (s *Scheduler) deliverMissed() {
	type delivery struct {
		sch Schedule
		m   missedRun
	}
	s.mu.Lock()
	var deliveries []delivery
	for _, e := range s.data.Schedules {
		if m := e.Missed; m != nil && (m.Decision == missedApproved || (m.Decision == "" && !m.Posted)) {
			deliveries = append(deliveries, delivery{sch: e.Schedule, m: *m})
		}
	}
	s.mu.Unlock()
	for _, d := range deliveries {
		if d.m.Decision == missedApproved {
			_ = s.enqueue(job{id: d.sch.ID, manual: true, missed: d.m.Chat})
		} else if s.deps.AskMissed != nil {
			if err := s.deps.AskMissed(d.sch, d.m.Chat, d.m.At, d.m.Asked); err != nil {
				log.Printf("schedules: publishing a missed-run question: %v", err)
				continue
			}
			s.noteMissedPosted(d.sch.ID, d.m.Chat)
		}
	}
}

func (s *Scheduler) noteMissedPosted(id, chat string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.findLocked("", id); e != nil && e.Missed != nil && e.Missed.Chat == chat && !e.Missed.Posted {
		e.Missed.Posted = true
		if err := s.saveLocked(); err != nil {
			e.Missed.Posted = false
			log.Printf("schedules: recording a missed-run question: %v", err)
		}
	}
}

// AnswerMissed handles only an explicit owner reply in the question's
// own chat. An approval is durable until the worker claims it.
func (s *Scheduler) AnswerMissed(bot, chat, text string) (string, bool, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text != "run missed" && text != "skip missed" {
		return "", false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.data.Schedules {
		m := e.Missed
		if e.Bot != bot || m == nil || m.Chat != chat {
			continue
		}
		if m.Decision != "" {
			return "This missed run has already been answered.", true, nil
		}
		decision, status := missedDeclined, "Skipped the missed run."
		if text == "run missed" {
			decision, status = missedApproved, "Queued the missed run. Its chat opens here when it starts, and is in the chat list."
		}
		m.Decision = decision
		if err := s.saveLocked(); err != nil {
			m.Decision = ""
			return "", true, err
		}
		if decision == missedApproved {
			_ = s.enqueue(job{id: e.ID, manual: true, missed: m.Chat})
		}
		return status, true, nil
	}
	return "", false, nil
}
