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

// Identity is also suitable for a verified OIDC issuer and subject. Roles
// come from local authorization policy, never from the login request.
type Identity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
	Role    string `json:"role"`
}

const (
	LocalIssuer = "local"
	Admin       = "admin"
)

type Local struct {
	Directory string
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func (l Local) path(username string) (string, error) {
	if l.Directory == "" {
		return "", errors.New("admin directory is unavailable")
	}
	if !usernamePattern.MatchString(username) {
		return "", errors.New("use 1–32 lowercase letters, digits, underscores or hyphens, starting with a letter or digit")
	}
	// World names cannot start with a dot.
	return filepath.Join(l.Directory, ".admin-"+username+".json"), nil
}

type credential struct {
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	Hash    []byte `json:"hash"`
}

// Version 1 uses Argon2id with 64 MiB, three passes and two lanes.
func hash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
}

// SetAdmin atomically creates or replaces a local credential. The new salt
// also invalidates existing sessions, including when reusing a password.
func (l Local) SetAdmin(username, password string) error {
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
	c := credential{Version: 1, Salt: make([]byte, 16)}
	rand.Read(c.Salt)
	c.Hash = hash(password, c.Salt)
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

func (l Local) RemoveAdmin(username string) error {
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
	if err != nil || json.Unmarshal(data, &c) != nil || c.Version != 1 || len(c.Salt) != 16 || len(c.Hash) != 32 {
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
	return Identity{Issuer: LocalIssuer, Subject: username, Role: Admin}, string(c.Salt), true
}

func (l Local) Current(id Identity, revision string) bool {
	if id.Issuer != LocalIssuer {
		return false
	}
	c, ok := l.read(id.Subject)
	return ok && string(c.Salt) == revision
}
