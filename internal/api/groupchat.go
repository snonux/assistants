package api

import (
	"errors"
	"net/http"

	"git.buetow.org/assistants/internal/groupchat"
)

func (s *Server) groupChatRoutes(mux *http.ServeMux) {
	if s.GroupChat != nil {
		mux.HandleFunc("GET /api/group-chat", s.getGroupChat)
		mux.HandleFunc("POST /api/group-chat", s.sendGroupChat)
	}
}

func (s *Server) groupParticipants() ([]groupchat.Participant, error) {
	list, err := s.Bots.List()
	if err != nil {
		return nil, err
	}
	bots := make([]groupchat.Participant, 0, len(list))
	for _, b := range list {
		bots = append(bots, groupchat.Participant{ID: b.ID, Name: b.Name, Role: b.Role, Persona: b.Persona})
	}
	groupchat.Handles(bots)
	return bots, nil
}

func (s *Server) getGroupChat(w http.ResponseWriter, _ *http.Request) {
	state, err := s.GroupChat.State()
	if err != nil {
		fail(w, http.StatusInternalServerError, errors.New("The group transcript could not be read."))
		return
	}
	bots, err := s.groupParticipants()
	if err != nil {
		fail(w, http.StatusInternalServerError, errors.New("The group participants could not be read."))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, struct {
		groupchat.State
		Participants []groupchat.Participant `json:"participants"`
		Off          string                  `json:"off,omitempty"`
	}{state, bots, s.GroupChat.Off()})
}

func (s *Server) sendGroupChat(w http.ResponseWriter, r *http.Request) {
	if off := s.GroupChat.Off(); off != "" {
		fail(w, http.StatusServiceUnavailable, errors.New(off))
		return
	}
	var req struct{ ID, Text string }
	if !readJSON(w, r, &req) {
		return
	}
	bots, err := s.groupParticipants()
	if err != nil {
		fail(w, http.StatusInternalServerError, errors.New("The group participants could not be read."))
		return
	}
	switch err = s.GroupChat.Send(req.ID, req.Text, bots); {
	case err == nil:
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, groupchat.ErrBusy):
		fail(w, http.StatusConflict, err)
	case errors.Is(err, groupchat.ErrInvalid), errors.Is(err, groupchat.ErrNoBots):
		fail(w, http.StatusBadRequest, err)
	default:
		fail(w, http.StatusInternalServerError, errors.New("The group message could not be saved."))
	}
}
