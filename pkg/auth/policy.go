package auth

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

const (
	Admin    = "admin"
	Creator  = "creator"
	Operator = "operator"
	Player   = "player"
)

func ValidRole(role string) bool {
	return role == Admin || role == Creator || role == Operator || role == Player
}

// Principal is a persistent account reference. Only issuer and subject are
// authoritative. Username is a display label and local directory lookup key.
type Principal struct {
	Issuer   string `json:"issuer"`
	Subject  string `json:"subject"`
	Username string `json:"username"`
}

func (p Principal) Matches(other Principal) bool {
	return p.Issuer != "" && p.Subject != "" && p.Issuer == other.Issuer && p.Subject == other.Subject
}

type Identity struct {
	Principal
	Role string `json:"role"`
}

type Quotas struct {
	MaxOwned          int   `yaml:"maxOwned" json:"maxOwned"`
	MaxRunning        int   `yaml:"maxRunning" json:"maxRunning"`
	MaxMemoryMiB      int64 `yaml:"maxMemoryMiB" json:"maxMemoryMiB"`
	MaxTotalMemoryMiB int64 `yaml:"maxTotalMemoryMiB" json:"maxTotalMemoryMiB"`
	MaxStorageMiB     int64 `yaml:"maxStorageMiB" json:"maxStorageMiB"`
}

type Role struct {
	Capabilities []string `yaml:"capabilities" json:"capabilities"`
	Quotas       Quotas   `yaml:"quotas" json:"quotas"`
}

// Only players can opt into a shorter minimum.
type PlayerPolicy struct {
	Role              `yaml:",inline"`
	MinPasswordLength int `yaml:"minPasswordLength"`
}

type Policy struct {
	Creator  Role         `yaml:"creator"`
	Operator Role         `yaml:"operator"`
	Player   PlayerPolicy `yaml:"player"`
}

var worldActions = []string{"view", "start", "stop", "logs", "rcon", "pack", "update", "mods", "access", "delete"}

func DefaultPolicy() Policy {
	creator := Role{Capabilities: []string{"create", "import", "upload", "view.assigned", "pack.assigned"}, Quotas: Quotas{
		MaxOwned: 3, MaxRunning: 2, MaxMemoryMiB: 6144, MaxTotalMemoryMiB: 10240, MaxStorageMiB: 51200,
	}}
	for _, action := range worldActions {
		creator.Capabilities = append(creator.Capabilities, action+".own")
	}
	return Policy{
		Creator:  creator,
		Operator: Role{Capabilities: []string{"view.assigned", "pack.assigned", "start.assigned", "stop.assigned", "logs.assigned", "rcon.assigned"}},
		Player: PlayerPolicy{
			Role:              Role{Capabilities: []string{"view.assigned", "pack.assigned"}},
			MinPasswordLength: defaultPasswordLength,
		},
	}
}

// A missing file selects defaults. Explicit lists replace the complete set of
// grants for a role. Unspecified quota fields retain their defaults.
func LoadPolicy(directory string) (Policy, error) {
	p := DefaultPolicy()
	f, err := os.Open(filepath.Join(directory, ".authorization.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return Policy{}, err
	}
	defer f.Close()
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err := d.Decode(&p); err != nil {
		return Policy{}, err
	}
	if d.Decode(new(any)) != io.EOF {
		return Policy{}, errors.New("expected a single authorization policy")
	}
	if n := p.Player.MinPasswordLength; n < 8 || n > defaultPasswordLength {
		return Policy{}, fmt.Errorf("player.minPasswordLength must be between 8 and %d", defaultPasswordLength)
	}
	for _, role := range []Role{p.Creator, p.Operator, p.Player.Role} {
		q := role.Quotas
		if q.MaxOwned < 0 || q.MaxRunning < 0 || q.MaxMemoryMiB < 0 || q.MaxTotalMemoryMiB < 0 || q.MaxStorageMiB < 0 || q.MaxStorageMiB > 1<<42 {
			return Policy{}, errors.New("invalid quota")
		}
		for _, c := range role.Capabilities {
			if !validCapability(c) {
				return Policy{}, fmt.Errorf("invalid capability %q", c)
			}
		}
	}
	return p, nil
}

func validCapability(c string) bool {
	if c == "create" || c == "import" || c == "upload" {
		return true
	}
	for _, a := range worldActions {
		if c == a+".own" || (a != "delete" && a != "access" && c == a+".assigned") {
			return true
		}
	}
	return false
}

func (p Policy) For(role string) Role {
	switch role {
	case Admin:
		return Role{Capabilities: []string{"*"}}
	case Creator:
		return p.Creator
	case Operator:
		return p.Operator
	case Player:
		return p.Player.Role
	default:
		return Role{}
	}
}

func (r Role) Allows(c string) bool {
	return slices.Contains(r.Capabilities, "*") || slices.Contains(r.Capabilities, c)
}

// WorldActions resolves scopes on the server. An assignment never confers
// ownership. A missing owner on a pre-existing world grants no implicit rights.
func (r Role) WorldActions(user Principal, owner *Principal, assigned []Principal) []string {
	own := owner != nil && user.Matches(*owner)
	shared := slices.ContainsFunc(assigned, user.Matches)
	var result []string
	for _, a := range worldActions {
		if r.Allows("*") || own && r.Allows(a+".own") || shared && r.Allows(a+".assigned") {
			result = append(result, a)
		}
	}
	if !slices.Contains(result, "view") {
		return nil
	}
	return result
}
