package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

type accessPreview struct {
	AccountTag     string   `json:"accountTag"`
	Owned          []string `json:"owned"`
	Assigned       []string `json:"assigned"`
	Available      []string `json:"available"`
	Managed        []string `json:"managed"`
	Recipients     []string `json:"recipients"`
	HiddenOwned    int      `json:"hiddenOwned"`
	HiddenAssigned int      `json:"hiddenAssigned"`
}

type accessRequest struct {
	Action       string `json:"action"`
	World        string `json:"world"`
	Recipient    string `json:"recipient"`
	Disposition  string `json:"disposition"`
	Confirmation string `json:"confirmation"`
	Password     string `json:"currentPassword"`
}

func (in accessRequest) valid(username string, deleting bool) bool {
	if in.Password == "" {
		return false
	}
	destination := in.Disposition == "admin" && in.Recipient == "" ||
		in.Disposition == "transfer" && auth.ValidUsername(in.Recipient) && in.Recipient != username
	if deleting {
		return in.Action == "" && in.World == "" && in.Confirmation == username && destination
	}
	if in.Confirmation != "" || minecraft.ValidateWorldName(in.World) != nil {
		return false
	}
	switch in.Action {
	case "assign", "revoke", "adopt":
		return in.Disposition == "" && in.Recipient == ""
	case "transfer":
		return destination
	}
	return false
}

func (s *Server) accountAccess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPatch {
		writeError(w, 405, "method not allowed")
		return
	}
	s.manageAccess(w, r, false)
}

var (
	errInventory   = errors.New("cannot verify all server access records")
	errDestination = errors.New("the account or server is ineligible for this change")
	errQuota       = errors.New("transfer exceeds recipient quotas or usage could not be verified")
)

func (s *Server) manageAccess(w http.ResponseWriter, r *http.Request, deleting bool) {
	a := s.access
	actor := identity(r)
	if actor.Role != auth.Admin || actor.Issuer != auth.LocalIssuer {
		deny(w)
		return
	}
	username := r.PathValue("username")
	if !auth.ValidUsername(username) {
		writeError(w, 400, "invalid username")
		return
	}
	reading := r.Method == http.MethodGet
	revision := a.sessions.GetString(r.Context(), "revision")
	var in accessRequest
	if !reading {
		method := http.MethodPatch
		if deleting {
			method = http.MethodDelete
		}
		if !decodeAccountRequest(w, r, method, &in) {
			return
		}
		if !in.valid(username, deleting) {
			writeError(w, 400, "invalid access change or missing confirmation")
			return
		}
		if deleting {
			in.Action = "delete"
		}
		event := audit(r)
		event.Disposition = in.Disposition
		event.Action, event.Target, event.Recipient = "account/"+in.Action, username, in.Recipient
		if r.Header.Get("If-Match") == "" {
			writeError(w, 428, "review server access before confirming")
			return
		}
		var ok bool
		revision, ok = a.confirmAdmin(w, r, in.Password)
		if !ok {
			return
		}
	}
	unlock := s.lockProvisioning(w, r)
	if unlock == nil {
		return
	}
	defer unlock()

	var preview accessPreview
	var tag string
	err := a.local.WithManagedAccess(actor, revision, username, func(target auth.LocalAccount, users []auth.LocalAccount, remove func() error) error {
		worlds, hidden, err := minecraft.AccessInventory()
		if err != nil {
			return errInventory
		}
		preview, tag = a.previewAccess(target, users, worlds, hidden)
		if reading {
			return nil
		}
		if tag != r.Header.Get("If-Match") {
			return auth.ErrStaleEdit
		}
		if deleting {
			event := audit(r)
			event.Worlds = slices.Concat(preview.Owned, preview.Assigned)
			event.HiddenOwned, event.HiddenAssigned = preview.HiddenOwned, preview.HiddenAssigned
		} else {
			remove = nil
			if !hidden[in.World] {
				audit(r).World = in.World
			}
		}
		return a.applyAccess(in, preview, target, users, worlds, remove)
	})
	switch {
	case errors.Is(err, minecraft.ErrAccessRollback):
		writeError(w, 500, "could not restore all server access records. Review ownership and assignments on the host")
	case errors.Is(err, auth.ErrAccountChanged):
		writeError(w, 401, "sign in again")
	case errors.Is(err, auth.ErrStaleEdit):
		writeError(w, 412, "account or server access changed. Reopen the account and review it again")
	case errors.Is(err, auth.ErrAccountUnavailable), errors.Is(err, errDestination), errors.Is(err, errInventory):
		writeError(w, 409, err.Error())
	case errors.Is(err, errQuota):
		writeError(w, 422, err.Error())
	case err != nil:
		writeError(w, 500, "could not update server access")
	case reading:
		w.Header().Set("ETag", tag)
		writeJSON(w, 200, preview)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *accessControl) canOwn(user auth.LocalAccount) bool {
	role := a.policy.For(user.Role)
	return user.Role != auth.Admin && !user.Suspended && !user.Pending && role.Allows("create") && role.Allows("view.own")
}

// Bind the confirmation to stable identities and the reviewed inventory,
// including hidden worlds. Only aggregate hidden counts leave the server.
func (a *accessControl) previewAccess(target auth.LocalAccount, users []auth.LocalAccount, worlds []minecraft.ServerInfo, hidden map[string]bool) (accessPreview, string) {
	p := accessPreview{AccountTag: target.EditTag, Owned: []string{}, Assigned: []string{}, Available: []string{}, Managed: []string{}, Recipients: []string{}}
	hash := sha256.New()
	encode := json.NewEncoder(hash)
	_ = encode.Encode(target.EditTag)
	nonAdmins := map[string]bool{}
	for _, u := range users {
		if u.Role != auth.Admin {
			nonAdmins[u.Subject] = true
		}
		if !target.Matches(u.Principal) && a.canOwn(u) {
			p.Recipients = append(p.Recipients, u.Username)
			_ = encode.Encode(u.EditTag)
		}
	}
	canAdopt := a.canOwn(target)
	canAssign := !target.Suspended && a.canAssign(target.Role)
	for _, world := range worlds {
		name, m := world.WorldName, world.Metadata
		_ = encode.Encode([]any{name, m.CreatedAt, m.UpdatedAt, m.Owner, m.Assigned, m.MaxMemory, m.MinMemory, hidden[name]})
		owned := m.Owner != nil && target.Matches(*m.Owner)
		assigned := slices.ContainsFunc(m.Assigned, target.Matches)
		if hidden[name] {
			if owned {
				p.HiddenOwned++
			}
			if assigned {
				p.HiddenAssigned++
			}
			continue
		}
		if canAdopt && (m.Owner == nil || m.Owner.Issuer == auth.LocalIssuer && !nonAdmins[m.Owner.Subject]) {
			p.Managed = append(p.Managed, name)
		}
		switch {
		case owned:
			p.Owned = append(p.Owned, name)
		case assigned:
			p.Assigned = append(p.Assigned, name)
		case canAssign:
			p.Available = append(p.Available, name)
		}
	}
	_ = encode.Encode(p)
	return p, fmt.Sprintf(`"%x"`, hash.Sum(nil))
}

func (a *accessControl) applyAccess(in accessRequest, p accessPreview, target auth.LocalAccount, users []auth.LocalAccount, worlds []minecraft.ServerInfo, remove func() error) error {
	choices := map[string][]string{"assign": p.Available, "revoke": p.Assigned, "transfer": p.Owned, "adopt": p.Managed}
	if in.Action != "delete" && !slices.Contains(choices[in.Action], in.World) {
		return errDestination
	}
	var recipient *auth.LocalAccount
	if in.Action == "adopt" {
		recipient = &target
	} else if in.Disposition == "transfer" {
		if !slices.Contains(p.Recipients, in.Recipient) || len(p.Owned)+p.HiddenOwned == 0 {
			return errDestination
		}
		for i := range users {
			if users[i].Username == in.Recipient {
				recipient = &users[i]
				break
			}
		}
		if recipient == nil {
			return errDestination
		}
	}

	var changes []minecraft.AccessChange
	incoming := map[string]bool{}
	for _, world := range worlds {
		m := world.Metadata
		if in.Action != "delete" && in.World != world.WorldName {
			continue
		}
		owned := m.Owner != nil && target.Matches(*m.Owner)
		if in.Action == "delete" && !owned && !slices.ContainsFunc(m.Assigned, target.Matches) {
			continue
		}

		change := minecraft.AccessChange{Before: m, Owner: m.Owner, Assigned: slices.Clone(m.Assigned)}
		change.Assigned = slices.DeleteFunc(change.Assigned, target.Matches)
		switch {
		case in.Action == "assign":
			change.Assigned = grantAssignment(change.Assigned, target.Principal)
		case owned || in.Action == "adopt":
			change.Owner = nil
			if recipient != nil {
				if !canReceiveServer(a.policy.For(recipient.Role), m) {
					return errDestination
				}
				change.Owner = &recipient.Principal
				change.Assigned = slices.DeleteFunc(change.Assigned, recipient.Matches)
				incoming[world.WorldName] = true
			}
		}
		changes = append(changes, change)
	}
	return minecraft.ApplyAccessChanges(changes, func(deltas map[string]int64) error {
		if recipient == nil {
			return nil
		}
		return checkTransferQuotas(recipient.Principal, a.policy.For(recipient.Role).Quotas, worlds, incoming, deltas)
	}, remove)
}

// Apply the same configuration permissions as provisioning a new world.
func canReceiveServer(role auth.Role, m *minecraft.ServerMetadata) bool {
	if (len(m.Mods) > 0 || len(m.ImportedMods) > 0) && !role.Allows("mods.own") ||
		len(m.MountDirs) > 0 && !role.Allows("update.own") ||
		m.EnableRcon && !role.Allows("rcon.own") {
		return false
	}
	for _, dir := range m.MountDirs {
		if minecraft.ValidateMountPath(dir) != nil {
			return false
		}
	}
	return true
}
