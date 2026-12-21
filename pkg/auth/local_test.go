package auth

import (
	"errors"
	"testing"
)

func TestStalePasswordChangeCannotOverwriteCLI(t *testing.T) {
	l := Local{Directory: t.TempDir()}
	const password = "initial-test-password"
	if err := l.SetAdmin("alex", password); err != nil {
		t.Fatal(err)
	}
	id, rev, ok := l.Authenticate("alex", password)
	if !ok {
		t.Fatal("authentication failed")
	}
	stale := func() {
		t.Helper()
		if err := l.ChangePassword(id, rev, "different-password"); !errors.Is(err, ErrAccountChanged) {
			t.Fatalf("stale update returned %v", err)
		}
	}
	if err := l.SetAdmin("alex", "reset-test-password"); err != nil {
		t.Fatal(err)
	}
	stale()
	if err := l.ChangeRole("alex", Player); err != nil {
		t.Fatal(err)
	}
	stale()
	if err := l.RemoveAccount("alex"); err != nil {
		t.Fatal(err)
	}
	stale()
	if _, ok := l.Lookup("alex"); ok {
		t.Fatal("account recreated")
	}
	if err := l.SetAccount("alex", password, Player); err != nil {
		t.Fatal(err)
	}
	stale()
	if current, _, ok := l.Authenticate("alex", password); !ok || current.Role != Player || current.Matches(id.Principal) {
		t.Fatal("replacement account overwritten")
	}
}
