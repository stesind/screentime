package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stesind/screentime/internal/protocol"
)

func (s *Server) authenticateClientRequest(r *http.Request) (*Client, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(auth, "Bearer ") {
		return nil, false
	}
	rawToken := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if rawToken == "" {
		return nil, false
	}
	c, err := s.store.AuthenticateClient(rawToken)
	if err != nil {
		return nil, false
	}
	return c, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleClientPolicy(w http.ResponseWriter, r *http.Request) {
	client, ok := s.authenticateClientRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	now := s.now()
	s.store.TouchClientLastSeen(client.ID, now)

	pol, err := s.store.BuildClientPolicy(client.ID, s.loc, now)
	if err != nil {
		s.logger.Printf("build client policy error (client=%s): %v", client.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, pol)
}

func (s *Server) handleClientHeartbeat(w http.ResponseWriter, r *http.Request) {
	client, ok := s.authenticateClientRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	body := io.LimitReader(r.Body, 64*1024)
	var req protocol.HeartbeatRequest
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	resp, err := s.store.RecordHeartbeat(client.ID, req, s.loc, s.now())
	if err != nil {
		s.logger.Printf("record heartbeat error (client=%s): %v", client.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleClientEvents(w http.ResponseWriter, r *http.Request) {
	client, ok := s.authenticateClientRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	s.store.TouchClientLastSeen(client.ID, s.now())

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Send initial comment so proxies/clients confirm stream establishment immediately.
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch := s.broker.Subscribe()
	defer s.broker.Unsubscribe(ch)

	keepalive := time.NewTicker(s.sseKeepalive)
	defer keepalive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ver, open := <-ch:
			if !open {
				return
			}
			payload, _ := json.Marshal(protocol.PolicyChangedEvent{Version: ver})
			if _, err := fmt.Fprintf(w, "event: policy_changed\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
