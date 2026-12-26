package client

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type SyncStatus struct {
	ConflictCount            int `json:"conflict_count"`
	Role, Origin, Peer       string
	LastContact              time.Time `json:"last_contact"`
	LastSync                 time.Time `json:"last_sync"`
	Received, Sent, Deferred int
	Running, Offline         bool
	Conflicts                []struct{ ID, Key string }
}

func (c *Client) SyncStatus() (SyncStatus, error) {
	var s SyncStatus
	err := c.json("GET", "/api/sync", nil, &s)
	return s, err
}

func (c *Client) SyncNow() error { return c.json("POST", "/api/sync", nil, nil) }

type Activity struct {
	ID              string    `json:"event_id"`
	At              time.Time `json:"recorded_at"`
	Kind, Bot, Chat string
	Duration        int64 `json:"duration_us"`
	Seq             int64 `json:"origin_sequence"`
}

type Timeline struct {
	Events  []Activity
	Dropped uint64
	Origin  string
}

func (c *Client) Timeline(chat string) (Timeline, error) {
	var t Timeline
	err := c.json("GET", "/api/timeline?chat="+url.QueryEscape(chat), nil, &t)
	return t, err
}

var conflictID = regexp.MustCompile("^[0-9a-f]{64}$")

type Versions struct {
	Key, Proposal string
	Local         string                `json:"local_text"`
	Remote        string                `json:"remote_text"`
	LocalHead     struct{ Hash string } `json:"local"`
	RemoteHead    struct{ Hash string } `json:"remote"`
	Choices       []string              `json:"choices"`
}

func (v Versions) String() string {
	var b strings.Builder
	fmt.Fprintln(&b, Printable(v.Key))
	if len(v.Choices) == 0 {
		return b.String() + "This object requires manual reconciliation\n"
	}
	if v.Local != "" || v.Remote != "" {
		fmt.Fprintf(&b, "\nLocal\n%s\n\nPeer\n%s\n", Printable(v.Local), Printable(v.Remote))
	} else {
		b.WriteString("Check this record on both servers before choosing which copy to keep.\n")
	}
	if slices.Contains(v.Choices, "edit") {
		fmt.Fprintf(&b, "\nDraft for review\n%s\n", Printable(v.Proposal))
	}
	fmt.Fprintf(&b, "\nChoices: %s\n", Printable(strings.Join(v.Choices, ", ")))
	return b.String()
}

func (v Versions) legacyChoices() []string {
	choices := []string{}
	if strings.HasPrefix(v.Key, "upload/") {
		return choices
	}
	if v.LocalHead.Hash != "" {
		choices = append(choices, "local")
	}
	if v.RemoteHead.Hash != "" {
		choices = append(choices, "remote")
	}
	if len(choices) == 2 && (strings.HasPrefix(v.Key, "chat/") ||
		strings.HasPrefix(v.Key, "memory/") || strings.HasPrefix(v.Key, "profile/")) {
		choices = append(choices, "edit")
	}
	return choices
}

func (c *Client) Review(id string) (Versions, error) {
	var v Versions
	if !conflictID.MatchString(id) {
		return v, fmt.Errorf("invalid conflict ID")
	}
	err := c.json("GET", "/api/sync/"+id, nil, &v)
	if err == nil && v.Choices == nil {
		v.Choices = v.legacyChoices()
	}
	return v, err
}

func (c *Client) Resolve(id, choose, text string) error {
	if !conflictID.MatchString(id) {
		return fmt.Errorf("invalid conflict ID")
	}
	return c.json("POST", "/api/sync/"+id, map[string]string{"choose": choose, "text": text}, nil)
}

func (s SyncStatus) String() string {
	var b strings.Builder
	if n := max(s.ConflictCount, len(s.Conflicts)); n > 0 {
		fmt.Fprintf(&b, "SYNC PAUSED for conflicting items (%d). Resolve on the coordinator.\n", n)
	}
	fmt.Fprintf(&b, "Sync role  %s\n", Printable(s.Role))
	if s.Origin != "" {
		fmt.Fprintf(&b, "Server     %s\n", Printable(s.Origin))
	}
	if s.Role == "peer" {
		b.WriteString("Scheduled execution disabled. Review changes on the coordinator.\n")
	}
	if s.Role != "coordinator" {
		return b.String()
	}
	if s.Running {
		b.WriteString("Sync in progress\n")
	}
	if s.Offline {
		b.WriteString("Last attempt failed\n")
	}
	if !s.LastContact.IsZero() {
		fmt.Fprintf(&b, "Contact    %s\n", s.LastContact.Local().Format(time.RFC3339))
	}
	if !s.LastSync.IsZero() {
		fmt.Fprintf(&b, "Last pass  %s\n", s.LastSync.Local().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "Sent %d · Received %d · Deferred %d\n", s.Sent, s.Received, s.Deferred)
	for _, c := range s.Conflicts {
		fmt.Fprintf(&b, "Review %s  %s\n", Printable(c.ID), Printable(c.Key))
	}
	return b.String()
}

func (t Timeline) String() string {
	var b strings.Builder
	if t.Dropped != 0 {
		fmt.Fprintf(&b, "Missing observations: %d\n", t.Dropped)
	}
	for _, e := range t.Events {
		fmt.Fprintf(&b, "%s  %s", e.At.Local().Format("2006-01-02 15:04:05.000000 -0700"), Printable(e.Kind))
		if e.Duration > 0 {
			fmt.Fprintf(&b, "  %s", time.Duration(e.Duration)*time.Microsecond)
		}
		if e.Chat != "" {
			fmt.Fprintf(&b, "  %s", Printable(e.Chat))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
