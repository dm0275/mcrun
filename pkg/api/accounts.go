package api

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

type accountSummary struct {
	Username    string `json:"username"`
	Issuer      string `json:"issuer"`
	Role        string `json:"role"`
	Pending     bool   `json:"pending,omitempty"`
	Suspended   bool   `json:"suspended,omitempty"`
	LinkExpires int64  `json:"linkExpires,omitempty"`
}

func summary(id auth.LocalAccount) accountSummary {
	return accountSummary{Username: id.Username, Issuer: id.Issuer, Role: id.Role, Pending: id.Pending, Suspended: id.Suspended, LinkExpires: id.LinkExpires}
}

func (a *accessControl) listAccounts(w http.ResponseWriter, r *http.Request) {
	if identity(r).Role != auth.Admin {
		deny(w)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	users, err := a.local.List()
	if err != nil {
		writeError(w, 500, "could not list accounts")
		return
	}
	accounts := make([]accountSummary, 0, len(users))
	for _, user := range users {
		accounts = append(accounts, summary(user))
	}
	writeJSON(w, 200, accounts)
}

type accountDetails struct {
	accountSummary
	auth.Role
	MinimumPasswordLength int           `json:"minimumPasswordLength,omitempty"`
	Owned                 []string      `json:"owned"`
	Assigned              []string      `json:"assigned"`
	Usage                 *accountUsage `json:"usage"`
}

type accountUsage struct {
	Owned        int    `json:"owned"`
	Running      *int   `json:"running"`
	MemoryMiB    *int64 `json:"memoryMiB"`
	StorageBytes *int64 `json:"storageBytes"`
}

// An unknown measurement must not appear as zero. Use the same inventory,
// status rules and regular-file accounting as quota enforcement.
func usageFor(owner auth.Principal) *accountUsage {
	worlds, err := minecraft.OwnedServers(owner)
	if err != nil {
		return nil
	}
	usage := &accountUsage{len(worlds), new(int), new(int64), new(int64)}
	for _, world := range worlds {
		if usage.Running != nil {
			switch minecraft.GetServerStatus(world.WorldName) {
			case "stopped", "exited", "dead":
			case "unknown":
				usage.Running = nil
			default:
				*usage.Running++
			}
		}
		if usage.MemoryMiB != nil {
			mem, err := memoryMiB(world.Metadata.MaxMemory)
			if err != nil {
				usage.MemoryMiB = nil
			} else {
				*usage.MemoryMiB += mem
			}
		}
		if usage.StorageBytes != nil {
			remaining, err := minecraft.RemainingStorage(world.Path, math.MaxInt64)
			if err != nil {
				usage.StorageBytes = nil
			} else {
				*usage.StorageBytes += math.MaxInt64 - remaining
			}
		}
	}
	return usage
}

func (s *Server) accountDetails(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete && r.PathValue("username") != "" {
		s.manageAccess(w, r, true)
		return
	}
	if r.Method == http.MethodPatch && r.PathValue("username") != "" {
		s.access.manageAccount(w, r)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	viewer := identity(r)
	profile := auth.LocalAccount{Identity: viewer}
	if username := r.PathValue("username"); username != "" {
		if viewer.Role != auth.Admin {
			deny(w)
			return
		}
		var ok bool
		profile, ok = s.access.local.Account(username)
		if !ok {
			writeError(w, 404, "account unavailable")
			return
		}
	}
	// Bound concurrent filesystem scans and Docker inspections.
	select {
	case s.access.profiles <- struct{}{}:
		defer func() { <-s.access.profiles }()
	default:
		writeError(w, 429, "account details busy, try again shortly")
		return
	}
	id := profile.Identity
	detail := accountDetails{accountSummary: summary(profile), Role: s.access.policy.For(id.Role), Owned: []string{}, Assigned: []string{}}
	if id.Issuer == auth.LocalIssuer {
		minimum, err := s.access.local.MinimumPasswordLength(id.Role)
		if err != nil {
			writeError(w, 500, "password policy unavailable")
			return
		}
		detail.MinimumPasswordLength = minimum
	}
	worlds, err := minecraft.AccountInventory()
	if err != nil {
		writeError(w, 500, "could not read world assignments")
		return
	}
	for _, world := range worlds {
		meta := world.Metadata
		if viewer.Role != auth.Admin && len(s.actions(viewer, meta)) == 0 {
			continue
		}
		if meta.Owner != nil && meta.Owner.Matches(id.Principal) {
			detail.Owned = append(detail.Owned, world.WorldName)
		} else if slices.ContainsFunc(meta.Assigned, id.Matches) {
			detail.Assigned = append(detail.Assigned, world.WorldName)
		}
	}
	detail.Usage = usageFor(id.Principal)
	if current, ok := s.access.identity(r); !ok || current != viewer {
		writeError(w, 401, "sign in to continue")
		return
	}
	if profile.EditTag != "" && id.Role != auth.Admin {
		w.Header().Set("ETag", profile.EditTag)
	}
	writeJSON(w, 200, detail)
}

func (a *accessControl) changePassword(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	if id.Issuer != auth.LocalIssuer {
		deny(w)
		return
	}
	audit(r).Target = id.Username
	var input struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !decodeAccountRequest(w, r, http.MethodPost, &input) {
		return
	}
	if input.Current == "" || input.New == "" {
		writeError(w, 400, "invalid password change request")
		return
	}
	if !a.beginPasswordCheck(w, id.Username) {
		return
	}
	defer func() { <-a.logins }()
	verified, revision, ok := a.local.Authenticate(id.Username, input.Current)
	a.recordLogin(id.Username, ok, time.Now())
	if !ok {
		writeError(w, 403, "incorrect current password")
		return
	}
	if verified != id || revision != a.sessions.GetString(r.Context(), "revision") {
		writeError(w, 401, "sign in again")
		return
	}
	err := a.local.ChangePassword(id, revision, input.New)
	switch {
	case errors.Is(err, auth.ErrPasswordPolicy):
		writeError(w, 422, err.Error())
	case errors.Is(err, auth.ErrAccountChanged):
		writeError(w, 401, "sign in again")
	case err != nil:
		writeError(w, 500, "could not change password")
	default:
		// The changed revision revokes every session, including this one.
		a.logout(w, r)
	}
}

func decodeAccountRequest(w http.ResponseWriter, r *http.Request, method string, input any) bool {
	if r.Method != method {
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
		writeError(w, 400, "invalid account request")
		return false
	}
	return true
}

func (a *accessControl) confirmAdmin(w http.ResponseWriter, r *http.Request, password string) (string, bool) {
	actor := identity(r)
	if actor.Role != auth.Admin || actor.Issuer != auth.LocalIssuer {
		deny(w)
		return "", false
	}
	if !a.beginPasswordCheck(w, actor.Username) {
		return "", false
	}
	verified, revision, ok := a.local.Authenticate(actor.Username, password)
	<-a.logins
	a.recordLogin(actor.Username, ok, time.Now())
	if !ok {
		writeError(w, 403, "incorrect current password")
		return "", false
	}
	if verified != actor || revision != a.sessions.GetString(r.Context(), "revision") {
		writeError(w, 401, "sign in again")
		return "", false
	}

	return revision, true
}

func (a *accessControl) manageAccount(w http.ResponseWriter, r *http.Request) {
	actor := identity(r)
	if actor.Role != auth.Admin || actor.Issuer != auth.LocalIssuer {
		deny(w)
		return
	}
	username := r.PathValue("username")
	var input struct {
		Action   string `json:"action"`
		Role     string `json:"role"`
		Password string `json:"currentPassword"`
	}
	if !decodeAccountRequest(w, r, http.MethodPatch, &input) {
		return
	}
	if !auth.ValidUsername(username) || input.Password == "" {
		writeError(w, 400, "username and current password required")
		return
	}
	switch input.Action {
	case "role":
		if !auth.ValidRole(input.Role) || input.Role == auth.Admin {
			writeError(w, 400, "choose creator, operator or player")
			return
		}
	case "suspend", "reactivate":
		if input.Role != "" {
			writeError(w, 400, "change the role separately")
			return
		}
	default:
		writeError(w, 400, "unknown account action")
		return
	}
	event := audit(r)
	event.Action, event.Target, event.Role = "account/"+input.Action, username, input.Role
	tag := r.Header.Get("If-Match")
	if tag == "" {
		writeError(w, 428, "reopen the account before editing")
		return
	}
	revision, ok := a.confirmAdmin(w, r, input.Password)
	if !ok {
		return
	}
	err := a.local.ManageAccount(actor, revision, username, tag, input.Action, input.Role)
	switch {
	case errors.Is(err, auth.ErrAccountChanged):
		writeError(w, 401, "sign in again")
	case errors.Is(err, auth.ErrStaleEdit):
		writeError(w, 412, err.Error())
	case errors.Is(err, auth.ErrPromotionPassword):
		writeError(w, 422, err.Error())
	case errors.Is(err, auth.ErrAccountUnavailable):
		writeError(w, 409, "choose an activated non-admin account eligible for this action")
	case err != nil:
		writeError(w, 500, "could not update account")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
