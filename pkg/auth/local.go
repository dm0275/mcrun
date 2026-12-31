// Package auth provides identities for the MC Run management API.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const LocalIssuer = "local"
const defaultPasswordLength = 15

type Local struct {
	Directory string
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func ValidUsername(name string) bool {
	return usernamePattern.MatchString(name)
}

func (l Local) path(username string) (string, error) {
	if l.Directory == "" {
		return "", errors.New("account directory is unavailable")
	}
	if !ValidUsername(username) {
		return "", errors.New("use 1–32 lowercase letters, digits, underscores or hyphens, starting with a letter or digit")
	}
	// World names cannot start with a dot.
	return filepath.Join(l.Directory, ".admin-"+username+".json"), nil
}

type credential struct {
	Revision string `json:"revision"`
	Subject  string `json:"subject"`
	Role     string `json:"role"`
	Version  int    `json:"version"`
	Salt     []byte `json:"salt"`
	Hash     []byte `json:"hash"`
	// Remember whether promotion requires a reset without storing the length.
	PlayerOnly  bool   `json:"playerOnly,omitempty"`
	Pending     bool   `json:"pending,omitempty"`
	Suspended   bool   `json:"suspended,omitempty"`
	LinkDigest  []byte `json:"linkDigest,omitempty"`
	LinkExpires int64  `json:"linkExpires,omitempty"`
}

// Local credentials use Argon2id with 64 MiB, three passes and two lanes.
func hash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
}

// SetAdmin atomically creates or replaces a local credential. The new revision
// also invalidates existing sessions, including when reusing a password.
func (l Local) SetAdmin(username, password string) error {
	return l.SetAccount(username, password, Admin)
}

// MinimumPasswordLength reads the same on-disk policy as the API, including
// when the CLI runs in a separate process.
func (l Local) MinimumPasswordLength(role string) (int, error) {
	if role != Player {
		return defaultPasswordLength, nil
	}
	policy, err := LoadPolicy(l.Directory)
	if err != nil {
		return 0, err
	}
	return policy.Player.MinPasswordLength, nil
}

// LocalAccount includes invitation state, but never a password or link digest.
type LocalAccount struct {
	Identity
	Pending     bool
	Suspended   bool
	LinkExpires int64
	EditTag     string `json:"-"`
}

func (l Local) Account(username string) (LocalAccount, bool) {
	c, ok := l.read(username)
	if !ok {
		return LocalAccount{}, false
	}
	return LocalAccount{Identity: c.identity(username), Pending: c.Pending, Suspended: c.Suspended, LinkExpires: c.LinkExpires, EditTag: c.editTag()}, true
}

// List includes pending invitations. Invalid files, symlinks and
// temporary writes are excluded by the same checks used at login.
func (l Local) List() ([]LocalAccount, error) {
	entries, err := os.ReadDir(l.Directory)
	if err != nil {
		return nil, err
	}
	result := []LocalAccount{}
	for _, entry := range entries {
		name, matched := strings.CutPrefix(entry.Name(), ".admin-")
		if !matched || !strings.HasSuffix(name, ".json") {
			continue
		}
		if id, ok := l.Account(strings.TrimSuffix(name, ".json")); ok {
			result = append(result, id)
		}
	}
	return result, nil
}

// Atomic rename protects readers. Serialize read-modify-write operations
// across the CLI and API so a password change cannot undo a revocation.
func (l Local) lockAccounts() (func(), error) {
	f, err := os.OpenFile(filepath.Join(l.Directory, ".accounts.lock"), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

var (
	ErrAccountChanged = errors.New("account changed, sign in again")
	ErrPasswordPolicy = errors.New("password does not meet the account policy")
)

func (l Local) SetAccount(username, password, role string) error {
	return l.setPassword(username, password, role, nil, "")
}

// ChangePassword requires a freshly authenticated identity and revision.
// Unlike CLI provisioning, it cannot create an account or change its role.
func (l Local) ChangePassword(id Identity, revision, password string) error {
	return l.setPassword(id.Username, password, id.Role, &id, revision)
}

func (l Local) passwordCredential(password, role string) (credential, error) {
	minimum, err := l.MinimumPasswordLength(role)
	if err != nil {
		return credential{}, err
	}
	length := utf8.RuneCountInString(password)
	if length < minimum || len(password) > 1024 || !utf8.ValidString(password) || strings.IndexFunc(password, unicode.IsSpace) >= 0 {
		return credential{}, fmt.Errorf("%w, choose a password of at least %d characters and at most 1024 bytes, without spaces or other whitespace", ErrPasswordPolicy, minimum)
	}
	c := credential{Version: 2, Subject: rand.Text(), Role: role, Salt: make([]byte, 16)}
	rand.Read(c.Salt)
	c.Hash = hash(password, c.Salt)
	c.PlayerOnly = length < defaultPasswordLength
	return c, nil
}

func (l Local) setPassword(username, password, role string, expected *Identity, revision string) error {
	if !ValidRole(role) {
		return errors.New("choose admin, creator, operator or player")
	}
	path, err := l.path(username)
	if err != nil {
		return err
	}
	c, err := l.passwordCredential(password, role)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.Directory, 0700); err != nil {
		return err
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	old, ok := l.read(username)
	if expected != nil && (!ok || old.Suspended || old.identity(username) != *expected || old.Revision != revision) {
		return ErrAccountChanged
	}
	if ok {
		if role != Admin {
			if err := l.checkAdminLoss(old); err != nil {
				return err
			}
		}
		c.Subject = old.Subject
		c.Suspended = old.Suspended
	}
	return l.save(path, c)
}

// ChangeRole keeps the immutable subject and password hash. Rotate the
// session revision so a later promotion cannot reactivate an old session.
func (l Local) ChangeRole(username, role string) error {
	if !ValidRole(role) {
		return errors.New("choose admin, creator, operator or player")
	}
	path, err := l.path(username)
	if err != nil {
		return err
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	c, ok := l.read(username)
	if !ok || c.Pending {
		return errors.New("account unavailable")
	}
	if role != Admin {
		if err := l.checkAdminLoss(c); err != nil {
			return err
		}
	}
	if err := c.changeRole(role); err != nil {
		return fmt.Errorf("%w. Use account set %s --role %s", err, username, role)
	}
	return l.save(path, c)
}

func (l Local) save(path string, c credential) error {
	// Older builds must reject suspended credentials, even if they ignore
	// the new JSON field. Active accounts retain the existing file format.
	c.Version = 2
	if c.Suspended {
		c.Version = suspendedVersion
	}
	c.Revision = rand.Text()
	c.LinkDigest, c.LinkExpires = nil, 0
	return l.writeCredential(path, c)
}

func (l Local) writeCredential(path string, c credential) error {
	f, err := os.CreateTemp(l.Directory, ".admin-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(c); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (l Local) RemoveAccount(username string) error {
	path, err := l.path(username)
	if err != nil {
		return err
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	if c, ok := l.read(username); ok {
		if err := l.checkAdminLoss(c); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

func (l Local) read(username string) (credential, bool) {
	path, err := l.path(username)
	if err != nil {
		return credential{}, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return credential{}, false
	}
	data, err := os.ReadFile(path)
	var c credential
	if err != nil || json.Unmarshal(data, &c) != nil {
		return credential{}, false
	}
	if c.Suspended != (c.Version == suspendedVersion) || (c.Suspended && (c.Pending || c.LinkExpires != 0 || len(c.LinkDigest) != 0)) {
		return credential{}, false
	}
	if c.Pending {
		if c.Version != 2 || c.Role == Admin || len(c.Salt) != 0 || len(c.Hash) != 0 {
			return credential{}, false
		}
	} else if len(c.Salt) != 16 || len(c.Hash) != 32 {
		return credential{}, false
	}
	if c.PlayerOnly && (c.Version == 1 || c.Role != Player) {
		return credential{}, false
	}
	if c.Version == 1 {
		c.Revision = string(c.Salt)
		c.Role = Admin
		c.Subject = "legacy:" + username
	} else if (c.Version != 2 && c.Version != suspendedVersion) || c.Revision == "" || c.Subject == "" || !ValidRole(c.Role) {
		return credential{}, false
	}
	return c, true
}

func (l Local) Authenticate(username, password string) (Identity, string, bool) {
	c, ok := l.read(username)
	if !ok || c.Pending || c.Suspended {
		ok = false
		// Spend the same password hashing work for unknown usernames.
		c.Salt = make([]byte, 16)
		c.Hash = make([]byte, 32)
	}
	if subtle.ConstantTimeCompare(hash(password, c.Salt), c.Hash) != 1 || !ok {
		return Identity{}, "", false
	}
	return c.identity(username), c.Revision, true
}

func (c credential) identity(username string) Identity {
	return Identity{Principal: Principal{Issuer: LocalIssuer, Subject: c.Subject, Username: username}, Role: c.Role}
}

func (l Local) Lookup(username string) (Identity, bool) {
	c, ok := l.read(username)
	if !ok {
		return Identity{}, false
	}
	return c.identity(username), true
}

// Suspended owners still exist for world assignments and quota accounting.
// Authenticate and Current separately enforce access to the dashboard.
func (l Local) Resolve(p Principal) (Identity, bool) {
	id, ok := l.Lookup(p.Username)
	return id, ok && id.Matches(p)
}

func (l Local) Current(id Identity, revision string) bool {
	if id.Issuer != LocalIssuer {
		return false
	}
	c, ok := l.read(id.Username)
	return ok && !c.Pending && !c.Suspended && c.Subject == id.Subject && c.Role == id.Role && c.Revision == revision
}
