package auth

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
)

const suspendedVersion = 3

var (
	ErrLastAdmin          = errors.New("cannot remove, demote or suspend the last active administrator")
	ErrPromotionPassword  = errors.New("the player must set a password of at least 15 characters before promotion")
	ErrAccountUnavailable = errors.New("account unavailable for this action")
	ErrStaleEdit          = errors.New("this account changed. Reopen its details and try again")
)

// Give the dashboard a precondition for edits without exposing the session
// revision. Recreating a username or replacing a reset link changes the tag.
func (c credential) editTag() string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(c.Revision+string(c.LinkDigest))))
}

func (c *credential) changeRole(role string) error {
	if !ValidRole(role) {
		return ErrAccountUnavailable
	}
	if c.PlayerOnly && role != Player {
		return ErrPromotionPassword
	}
	c.Role = role
	return nil
}

// ManageAccount is the dashboard boundary. Never delegate web requests to
// the CLI's unrestricted role command. Both accounts are read under the same
// lock as password resets, link redemption and host-side account changes.
func (l Local) ManageAccount(actor Identity, revision, username, tag, action, role string) error {
	path, err := l.path(username)
	if err != nil {
		return ErrAccountUnavailable
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	if actor.Role != Admin || !l.Current(actor, revision) {
		return ErrAccountChanged
	}
	c, ok := l.read(username)
	if !ok || c.Role == Admin || c.Pending || c.Subject == actor.Subject {
		return ErrAccountUnavailable
	}
	if tag != c.editTag() {
		return ErrStaleEdit
	}
	switch action {
	case "role":
		if role == Admin || role == c.Role {
			return ErrAccountUnavailable
		}
		if err := c.changeRole(role); err != nil {
			return err
		}
	case "suspend", "reactivate":
		suspend := action == "suspend"
		if role != "" || c.Suspended == suspend {
			return ErrAccountUnavailable
		}
		c.Suspended = suspend
	default:
		return ErrAccountUnavailable
	}
	return l.save(path, c)
}

// checkAdminLoss must run under the account lock, before removing an
// active administrator's access. Only another usable identity counts.
func (l Local) checkAdminLoss(c credential) error {
	if c.Role != Admin || c.Suspended {
		return nil
	}
	users, err := l.List()
	if err != nil {
		return err
	}
	for _, user := range users {
		if user.Role == Admin && !user.Suspended && !user.Pending && user.Subject != c.Subject {
			return nil
		}
	}
	return ErrLastAdmin
}

// SetSuspended is for host operators, including recovery of admin accounts.
func (l Local) SetSuspended(username string, suspended bool) error {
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
	if !ok || c.Pending || c.Suspended == suspended {
		return ErrAccountUnavailable
	}
	if suspended {
		if err := l.checkAdminLoss(c); err != nil {
			return err
		}
	}
	c.Suspended = suspended
	return l.save(path, c)
}

// WithManagedAccess runs a world access operation against stable local
// identities. The caller must acquire the provisioning lock first. remove
// may only be called as the last step of a confirmed account deletion.
func (l Local) WithManagedAccess(actor Identity, revision, username string, apply func(target LocalAccount, users []LocalAccount, remove func() error) error) error {
	path, err := l.path(username)
	if err != nil {
		return ErrAccountUnavailable
	}
	unlock, err := l.lockAccounts()
	if err != nil {
		return err
	}
	defer unlock()
	if actor.Role != Admin || !l.Current(actor, revision) {
		return ErrAccountChanged
	}
	target, ok := l.Account(username)
	if !ok || target.Role == Admin || target.Matches(actor.Principal) {
		return ErrAccountUnavailable
	}
	users, err := l.List()
	if err != nil {
		return err
	}
	return apply(target, users, func() error { return os.Remove(path) })
}
