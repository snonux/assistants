package api

import (
	"errors"
	"net/http"
	"net/netip"
	"time"

	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/devices"
)

// Only the configured ingress may attest to TLS. The API also listens
// on the pod network, where a caller can supply its own forwarded headers.
func (s *Server) deviceTLS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" && s.fromIngress(r)
}

// fromIngress reports whether the request's peer is the configured ingress.
func (s *Server) fromIngress(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	addr := peer.Addr().Unmap()
	if prefix, err := netip.ParsePrefix(s.DeviceProxyCIDR); err == nil && prefix.Contains(addr) {
		return true
	}
	return s.DeviceProxyHost != "" && s.proxy.has(r.Context(), s.DeviceProxyHost, addr, time.Now())
}

func (s *Server) device(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// A TLS terminator must overwrite the forwarded protocol. Never accept
	// a browser cookie as proof that the caller knows the server password.
	if !s.deviceTLS(r) || r.Header.Get("Origin") != "" || !s.Auth.TokenOK(r.Header.Get(auth.TokenHeader)) || s.Config == "" {
		fail(w, 403, errors.New("Device access denied"))
		return
	}
	store := devices.Open(s.Config)
	if r.Method == "POST" {
		var req struct{ Code string }
		if !readJSON(w, r, &req) {
			return
		}
		token, err := store.Pair(req.Code)
		if err != nil {
			fail(w, 403, errors.New("Pairing code invalid or expired"))
			return
		}
		writeJSON(w, map[string]string{"credential": token, "id": devices.Digest(token)})
		return
	}
	token := r.Header.Get("X-Assistants-Device")
	if !store.Valid(token) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		writeJSONBody(w, fields{"code": "device_revoked", "error": "Device revoked"})
		return
	}
	if r.Method == "DELETE" {
		if store.Revoke(devices.Digest(token)) != nil {
			fail(w, 500, errors.New("Unpair failed"))
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, map[string]string{"key": s.DirectKey, "revision": devices.Digest(s.DirectKey)})
}
