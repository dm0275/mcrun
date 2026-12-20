// Package auth provides identities for the MC Run management API.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const LocalIssuer = "local"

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

func (l Local) SetAccount(username, password, role string) error {
	if !ValidRole(role) {
		return errors.New("choose admin, creator, operator or player")
	}
	path, err := l.path(username)
	if err != nil {
		return err
	}
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 || len(password) > 1024 || strings.TrimSpace(password) == "" || strings.ContainsAny(password, "\r\n") {
		return errors.New("choose a nonblank, single-line password of at least 15 characters and at most 1024 bytes")
	}
	if err := os.MkdirAll(l.Directory, 0700); err != nil {
		return err
	}
	c := credential{Version: 2, Subject: rand.Text(), Role: role, Salt: make([]byte, 16)}
	if old, ok := l.read(username); ok {
		c.Subject = old.Subject
	}
	rand.Read(c.Salt)
	c.Hash = hash(password, c.Salt)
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
	c, ok := l.read(username)
	if !ok {
		return errors.New("account unavailable")
	}
	c.Version, c.Role = 2, role
	return l.save(path, c)
}

func (l Local) save(path string, c credential) error {
	c.Revision = rand.Text()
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
	if err != nil || json.Unmarshal(data, &c) != nil || len(c.Salt) != 16 || len(c.Hash) != 32 {
		return credential{}, false
	}
	if c.Version == 1 {
		c.Revision = string(c.Salt)
		c.Role = Admin
		c.Subject = "legacy:" + username
	} else if c.Version != 2 || c.Revision == "" || c.Subject == "" || !ValidRole(c.Role) {
		return credential{}, false
	}
	return c, true
}

func (l Local) Authenticate(username, password string) (Identity, string, bool) {
	c, ok := l.read(username)
	if !ok {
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

func (l Local) Resolve(p Principal) (Identity, bool) {
	id, ok := l.Lookup(p.Username)
	return id, ok && id.Matches(p)
}

func (l Local) Current(id Identity, revision string) bool {
	if id.Issuer != LocalIssuer {
		return false
	}
	c, ok := l.read(id.Username)
	return ok && c.Subject == id.Subject && c.Role == id.Role && c.Revision == revision
}
