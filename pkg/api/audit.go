package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/dm0275/mcrun/pkg/auth"
)

type auditKey struct{}

// Record only selected fields. Raw URLs can contain upload tokens, and
// request bodies can contain passwords or sensitive console commands.
type auditEvent struct {
	Actor          auth.Principal `json:"actor"`
	Method         string         `json:"method"`
	Action         string         `json:"action"`
	World          string         `json:"world,omitempty"`
	Worlds         []string       `json:"worlds,omitempty"`
	HiddenOwned    int            `json:"hiddenOwned,omitempty"`
	HiddenAssigned int            `json:"hiddenAssigned,omitempty"`
	Disposition    string         `json:"disposition,omitempty"`
	Recipient      string         `json:"recipient,omitempty"`
	Target         string         `json:"target,omitempty"`
	Role           string         `json:"role,omitempty"`
	Status         int            `json:"status"`
}

func audit(r *http.Request) *auditEvent {
	return r.Context().Value(auditKey{}).(*auditEvent)
}

type auditResponse struct {
	http.ResponseWriter
	event *auditEvent
}

func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *auditResponse) WriteHeader(code int) {
	if w.event.Status == 0 && code >= 200 {
		w.event.Status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func auditAction(path string) string {
	switch path {
	case "/account-links", "/auth/link/inspect", "/auth/link/redeem", "/account/password", "/auth/login", "/auth/logout", "/servers":
		return strings.TrimPrefix(path, "/")
	}
	if strings.HasPrefix(path, "/imports/prism") {
		return "prism-import"
	}
	if strings.HasPrefix(path, "/servers/") {
		_, action, _ := strings.Cut(strings.Trim(path[len("/servers/"):], "/"), "/")
		switch action {
		case "access", "logs", "mounts", "rcon", "start", "stop", "prism-pack", "prism-pack/mods", "lan-discovery":
			return action
		}
		return "world"
	}
	return "request"
}

func (s *Server) auditRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		event := &auditEvent{Method: r.Method, Action: auditAction(r.URL.Path)}
		next.ServeHTTP(&auditResponse{w, event}, r.WithContext(context.WithValue(r.Context(), auditKey{}, event)))
		// A body without an explicit final header implies 200. Leave response
		// bodies (including ZIP downloads) entirely to the underlying writer.
		if event.Status == 0 {
			event.Status = http.StatusOK
		}
		if r.Method != http.MethodGet || event.Status >= 400 {
			data, _ := json.Marshal(event)
			s.logger.Printf("audit %s", data)
		}
	})
}
