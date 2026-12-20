package api

import (
	"errors"
	"net/http"

	"git.buetow.org/assistants/internal/confirmpush"
)

func (s *Server) confirmPushRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/confirmation-push", s.confirmPushInfo)
	mux.HandleFunc("PUT /api/confirmation-push/{device}", s.putConfirmPush)
	mux.HandleFunc("DELETE /api/confirmation-push/{device}", s.deleteConfirmPush)
}

func (s *Server) confirmPushInfo(w http.ResponseWriter, _ *http.Request) {
	if s.ConfirmPush == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "vapid": s.ConfirmPush.PublicKey()})
}

var pushUnavailable = errors.New("Browser approval push is unavailable on this server.")

func (s *Server) putConfirmPush(w http.ResponseWriter, r *http.Request) {
	if s.ConfirmPush == nil {
		fail(w, http.StatusNotFound, pushUnavailable)
		return
	}
	var sub confirmpush.Subscription
	if !readJSON(w, r, &sub) {
		return
	}
	switch err := s.ConfirmPush.Put(r.PathValue("device"), sub); {
	case errors.Is(err, confirmpush.ErrInvalid):
		fail(w, http.StatusBadRequest, err)
	case errors.Is(err, confirmpush.ErrFull):
		fail(w, http.StatusConflict, err)
	case err != nil:
		fail(w, http.StatusInternalServerError, errors.New("Could not save this device's browser approval alerts."))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) deleteConfirmPush(w http.ResponseWriter, r *http.Request) {
	if s.ConfirmPush != nil {
		if err := s.ConfirmPush.Delete(r.PathValue("device")); err != nil {
			fail(w, http.StatusInternalServerError, errors.New("Could not remove this device's browser approval alerts."))
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
