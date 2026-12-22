package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

func decodeLinkRequest(w http.ResponseWriter, r *http.Request, input any) bool {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return false
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		writeError(w, 415, "expected JSON")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, 400, "invalid link request")
		return false
	}
	return true
}

func (s *Server) manageLink(w http.ResponseWriter, r *http.Request) {
	actor := identity(r)
	if actor.Role != auth.Admin || actor.Issuer != auth.LocalIssuer {
		deny(w)
		return
	}
	var input struct {
		auth.LinkRequest
		Password string   `json:"currentPassword"`
		Worlds   []string `json:"worlds"`
	}
	if !decodeLinkRequest(w, r, &input) {
		return
	}
	if !auth.ValidUsername(input.Username) || input.Password == "" ||
		(input.Action != "invite" && (input.Role != "" || len(input.Worlds) != 0)) {
		writeError(w, 400, "check the username, password and link options")
		return
	}
	switch input.Action {
	case "invite":
		if !auth.ValidRole(input.Role) || input.Role == auth.Admin {
			writeError(w, 400, "choose creator, operator or player")
			return
		}
	case "reissue", "reset", "revoke":
	default:
		writeError(w, 400, "unknown link action")
		return
	}
	audit(r).Action = "account-links/" + input.Action
	audit(r).Target = input.Username

	a := s.access
	if !a.beginPasswordCheck(w, actor.Username) {
		return
	}
	verified, revision, ok := a.local.Authenticate(actor.Username, input.Password)
	<-a.logins
	a.recordLogin(actor.Username, ok, time.Now())
	if !ok {
		writeError(w, 403, "incorrect current password")
		return
	}
	if verified != actor || revision != a.sessions.GetString(r.Context(), "revision") {
		writeError(w, 401, "sign in again")
		return
	}

	var assign func(auth.Principal) error
	var modified []*minecraft.ServerMetadata
	if len(input.Worlds) != 0 {
		unlock := s.lockProvisioning(w, r)
		if unlock == nil {
			return
		}
		defer unlock()
		inventory, err := minecraft.AccountInventory()
		if err != nil {
			writeError(w, 500, "world inventory unavailable")
			return
		}
		worlds := make(map[string]*minecraft.ServerMetadata, len(inventory))
		for _, world := range inventory {
			worlds[world.WorldName] = world.Metadata
		}
		selected := make([]*minecraft.ServerMetadata, 0, len(input.Worlds))
		for _, name := range input.Worlds {
			meta := worlds[name]
			if meta == nil {
				writeError(w, 400, "select distinct available servers")
				return
			}
			selected = append(selected, meta)
			delete(worlds, name)
		}
		assign = func(principal auth.Principal) error {
			for _, meta := range selected {
				members := slices.DeleteFunc(slices.Clone(meta.Assigned), func(p auth.Principal) bool {
					return p.Issuer == principal.Issuer && p.Username == principal.Username
				})
				if err := minecraft.SaveAssignments(meta.WorldName, append(members, principal)); err != nil {
					return err
				}
				modified = append(modified, meta)
			}
			return nil
		}
	}
	link, err := a.local.ManageLink(actor, revision, input.LinkRequest, assign)
	if err != nil {
		// The provisioning lock still protects all modified worlds. Even if
		// rollback fails the unsaved subject can never sign in.
		for _, meta := range modified {
			if e := minecraft.SaveAssignments(meta.WorldName, meta.Assigned); e != nil {
				s.logger.Printf("failed to restore assignments for %s", meta.WorldName)
			}
		}
		switch {
		case errors.Is(err, auth.ErrAccountChanged):
			writeError(w, 401, "sign in again")
		case errors.Is(err, auth.ErrLinkConflict):
			writeError(w, 409, "username unavailable or account no longer eligible")
		default:
			writeError(w, 500, "could not save account link")
		}
		return
	}
	if input.Action == "revoke" {
		w.WriteHeader(204)
		return
	}
	writeJSON(w, 200, link)
}

// A valid link is the only authority for these public endpoints. Neither
// accepts a username, role, redirect URL or session as proof of identity.
func (a *accessControl) publicLink(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeLinkRequest(w, r, &input) {
		return
	}
	if a.policyErr != nil {
		writeError(w, 503, "account policy unavailable")
		return
	}
	account, err := a.local.InspectLink(input.Token)
	if err != nil {
		writeError(w, 400, auth.ErrInvalidLink.Error())
		return
	}
	audit(r).Target = account.Username
	if r.URL.Path == "/auth/link/inspect" {
		minimum, err := a.local.MinimumPasswordLength(account.Role)
		if err != nil {
			writeError(w, 500, "password policy unavailable")
			return
		}
		writeJSON(w, 200, struct {
			accountSummary
			Minimum int `json:"minimumPasswordLength"`
		}{summary(account), minimum})
		return
	}
	// A user who was locked out must still be able to reset a password.
	select {
	case a.logins <- struct{}{}:
		defer func() { <-a.logins }()
	default:
		writeError(w, 429, "server busy, try again shortly")
		return
	}
	err = a.local.RedeemLink(input.Token, input.Password)
	switch {
	case errors.Is(err, auth.ErrInvalidLink):
		writeError(w, 400, auth.ErrInvalidLink.Error())
	case errors.Is(err, auth.ErrPasswordPolicy):
		writeError(w, 422, err.Error())
	case err != nil:
		writeError(w, 500, "could not set password")
	default:
		a.recordLogin(account.Username, true, time.Now())
		w.WriteHeader(204)
	}
}
