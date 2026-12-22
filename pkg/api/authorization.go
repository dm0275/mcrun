package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

func (s *Server) actions(id auth.Identity, meta *minecraft.ServerMetadata) []string {
	role := s.access.policy.For(id.Role)
	if meta == nil {
		return role.WorldActions(id.Principal, nil, nil)
	}
	return role.WorldActions(id.Principal, meta.Owner, meta.Assigned)
}

func deny(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "permission denied")
}

func (s *Server) canAct(id auth.Identity, world string, actions ...string) bool {
	if id.Role == auth.Admin {
		return true
	}
	meta, err := minecraft.LoadWorldMetadata(world)
	if err != nil || meta.WorldName != world || len(actions) == 0 {
		return false
	}
	allowed := s.actions(id, meta)
	for _, action := range actions {
		if !slices.Contains(allowed, action) {
			return false
		}
	}
	return true
}

// Check the same metadata that the action will operate on. In particular a
// delete/recreate or a revoked assignment cannot race a queued request.
func (s *Server) lockWorld(w http.ResponseWriter, r *http.Request, world string, actions ...string) func() {
	unlock := s.lockProvisioning(w, r)
	if unlock == nil {
		return nil
	}
	if s.canAct(identity(r), world, actions...) {
		return unlock
	}
	unlock()
	deny(w)
	return nil
}

// Keep persisted security data out of general API responses.
func redact(meta *minecraft.ServerMetadata) {
	if meta != nil {
		meta.RconPassword = ""
		meta.Owner = nil
		meta.Assigned = nil
	}
}

func (s *Server) visibleServers(id auth.Identity, servers []minecraft.ServerInfo) []any {
	result := make([]any, 0, len(servers))
	for _, server := range servers {
		actions := s.actions(id, server.Metadata)
		if len(actions) == 0 {
			continue
		}
		if id.Role != auth.Admin {
			server.Path = ""
		}
		meta := server.Metadata
		if meta != nil && !slices.Contains(actions, "update") && !slices.Contains(actions, "mods") {
			// Only safe connection details for players and operators.
			safe := map[string]any{"type": meta.Type, "version": meta.Version}
			if slices.Contains(actions, "rcon") {
				safe["enableRcon"] = meta.EnableRcon
			}
			result = append(result, map[string]any{
				"worldName": server.WorldName, "status": server.Status, "gamePort": server.GamePort,
				"metadata": safe, "capabilities": actions,
			})
			continue
		}
		redact(meta)
		result = append(result, struct {
			minecraft.ServerInfo
			Capabilities []string `json:"capabilities"`
		}{server, actions})
	}
	return result
}

func (a *accessControl) canAssign(role string) bool {
	return role != auth.Admin && a.policy.For(role).Allows("view.assigned")
}

// Clear stale local references on an explicit grant to a reused username.
// Other issuers can have the same display name.
func removeAssignment(members []auth.Principal, username string) []auth.Principal {
	return slices.DeleteFunc(members, func(p auth.Principal) bool {
		return p.Issuer == auth.LocalIssuer && p.Username == username
	})
}

func grantAssignment(members []auth.Principal, member auth.Principal) []auth.Principal {
	return append(removeAssignment(members, member.Username), member)
}

func (s *Server) handleAccess(w http.ResponseWriter, r *http.Request, world string) {
	var change struct {
		Username string `json:"username"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost, http.MethodDelete:
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&change) != nil || change.Username == "" {
			writeError(w, 400, "expected a username")
			return
		}
	default:
		writeError(w, 405, "method not allowed")
		return
	}
	if auth.ValidUsername(change.Username) {
		audit(r).Target = change.Username
	}
	unlock := s.lockWorld(w, r, world, "access")
	if unlock == nil {
		return
	}
	defer unlock()
	meta, err := minecraft.LoadWorldMetadata(world)
	if err != nil || meta.WorldName != world {
		writeError(w, 404, "world metadata unavailable")
		return
	}
	if r.Method != http.MethodGet {
		if r.Method == http.MethodPost {
			member, ok := s.access.local.Account(change.Username)
			if !ok || member.Suspended || !s.access.canAssign(member.Role) || meta.Owner != nil && member.Matches(*meta.Owner) {
				writeError(w, 400, "choose an eligible non-admin account other than the owner")
				return
			}
			meta.Assigned = grantAssignment(meta.Assigned, member.Principal)
		} else {
			// Removal must work even after a local account has been deleted.
			meta.Assigned = removeAssignment(meta.Assigned, change.Username)
		}
		if err := minecraft.SaveAssignments(world, meta.Assigned); err != nil {
			writeError(w, 500, "could not save assignments")
			return
		}
	}
	type member struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	members := []member{}
	for _, p := range meta.Assigned {
		role := "inactive"
		if user, ok := s.access.resolve(p); ok {
			role = user.Role
		}
		members = append(members, member{p.Username, role})
	}
	owner := ""
	if meta.Owner != nil {
		owner = meta.Owner.Username
	}
	writeJSON(w, 200, map[string]any{"owner": owner, "members": members})
}

// Non-admin creation is never an upsert. Check both independent storage
// locations, including legacy, hidden and partially provisioned worlds.
func (s *Server) authorizeCreate(w http.ResponseWriter, r *http.Request, cfg *minecraft.MinecraftConfig, req CreateServerRequest, upload bool) bool {
	id := identity(r)
	if id.Role != auth.Admin {
		role := s.access.policy.For(id.Role)
		if !role.Allows("create") || !role.Allows("view.own") ||
			(len(cfg.Mods) > 0 || req.PrismImportID != "") && !role.Allows("mods.own") ||
			upload && !role.Allows("upload") || req.PrismImportID != "" && !role.Allows("import") ||
			len(cfg.MountDirs) > 0 && !role.Allows("update.own") ||
			cfg.EnableRcon && !role.Allows("rcon.own") {
			deny(w)
			return false
		}
		for _, dir := range cfg.MountDirs {
			if minecraft.ValidateMountPath(dir) != nil {
				writeError(w, 400, "invalid mount path")
				return false
			}
		}
	}
	inUse, err := minecraft.WorldNameInUse(cfg.WorldName)
	if err != nil {
		writeError(w, 500, "could not check world name")
		return false
	}
	if inUse {
		if id.Role == auth.Admin {
			return true
		}
		writeError(w, 409, "world name unavailable")
		return false
	}
	cfg.Owner = &id.Principal
	return s.checkQuota(w, id, cfg, true, true)
}
