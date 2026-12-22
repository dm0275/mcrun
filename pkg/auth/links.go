package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"os"
	"strings"
	"time"
)

var (
	ErrInvalidLink  = errors.New("this link is invalid, expired or already used")
	ErrLinkConflict = errors.New("account changed or unavailable for this operation")
)

type LinkRequest struct {
	EditTag  string `json:"-"`
	Action   string `json:"action"`
	Username string `json:"username"`
	Role     string `json:"role,omitempty"`
}

type IssuedLink struct {
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}

// ManageLink checks the administrator again under the same lock used by the
// host CLI. Only an invitation may create a new identity. Issuing or revoking
// a reset does not change credentials or invalidate the user's sessions.
func (l Local) ManageLink(actor Identity, revision string, request LinkRequest, assign func(Principal) error) (IssuedLink, error) {
	path, err := l.path(request.Username)
	if err != nil {
		return IssuedLink{}, ErrLinkConflict
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return IssuedLink{}, err
	}
	defer unlock()
	if actor.Role != Admin || !l.Current(actor, revision) {
		return IssuedLink{}, ErrAccountChanged
	}

	c, exists := l.read(request.Username)
	if request.Action == "invite" {
		// Even an unreadable file or dangling symlink reserves a username.
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) || !ValidRole(request.Role) || request.Role == Admin {
			return IssuedLink{}, ErrLinkConflict
		}
		c = credential{Version: 2, Subject: rand.Text(), Revision: rand.Text(), Role: request.Role, Pending: true}
		if assign != nil {
			if err := assign(c.identity(request.Username).Principal); err != nil {
				return IssuedLink{}, err
			}
		}
	} else {
		if !exists || c.Suspended || c.Role == Admin || c.Subject == actor.Subject || request.Role != "" {
			return IssuedLink{}, ErrLinkConflict
		}
		// A form opened before a replacement, password reset or another
		// administrator's link change must not affect the new state.
		if request.EditTag != c.editTag() {
			return IssuedLink{}, ErrStaleEdit
		}
		switch request.Action {
		case "revoke":
			if len(c.LinkDigest) == 0 {
				return IssuedLink{}, ErrLinkConflict
			}
			c.LinkExpires, c.LinkDigest = 0, nil
			return IssuedLink{}, l.writeCredential(path, c)
		case "reissue":
			if !c.Pending {
				return IssuedLink{}, ErrLinkConflict
			}
		case "reset":
			if c.Pending {
				return IssuedLink{}, ErrLinkConflict
			}
		default:
			return IssuedLink{}, ErrLinkConflict
		}
	}
	lifetime := 30 * time.Minute
	if c.Pending {
		lifetime = 24 * time.Hour
	}
	token := request.Username + "." + rand.Text()
	digest := sha256.Sum256([]byte(token))
	c.LinkDigest = digest[:]
	c.LinkExpires = time.Now().Add(lifetime).Unix()
	if err := l.writeCredential(path, c); err != nil {
		return IssuedLink{}, err
	}
	return IssuedLink{Token: token, Expires: c.LinkExpires}, nil
}

func (l Local) linkCredential(token string) (string, credential, bool) {
	name, secret, ok := strings.Cut(token, ".")
	if !ok || secret == "" || !ValidUsername(name) {
		return "", credential{}, false
	}
	c, ok := l.read(name)
	digest := sha256.Sum256([]byte(token))
	if !ok || c.Suspended || c.Role == Admin || time.Now().Unix() >= c.LinkExpires ||
		subtle.ConstantTimeCompare(c.LinkDigest, digest[:]) != 1 {
		return "", credential{}, false
	}
	return name, c, true
}

func (l Local) InspectLink(token string) (LocalAccount, error) {
	name, c, ok := l.linkCredential(token)
	if !ok {
		return LocalAccount{}, ErrInvalidLink
	}
	return LocalAccount{Identity: c.identity(name), Pending: c.Pending, LinkExpires: c.LinkExpires}, nil
}

// Verify before expensive password work, then verify again under lock.
// The single atomic credential replacement consumes the link, preserves the
// subject and invalidates all previous sessions, including on a CLI reset.
func (l Local) RedeemLink(token, password string) error {
	username, previous, ok := l.linkCredential(token)
	if !ok {
		return ErrInvalidLink
	}
	next, err := l.passwordCredential(password, previous.Role)
	if err != nil {
		return err
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	_, current, ok := l.linkCredential(token)
	if !ok || current.Revision != previous.Revision || current.identity(username) != previous.identity(username) {
		return ErrInvalidLink
	}
	next.Subject = current.Subject
	path, err := l.path(username)
	if err != nil {
		return err
	}
	return l.save(path, next)
}
