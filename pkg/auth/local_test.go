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
	if err := l.SetAdmin("backup", password); err != nil {
		t.Fatal(err)
	}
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

func TestManagedAccountStaleChanges(t *testing.T) {
	l := Local{Directory: t.TempDir()}
	const pass = "temporary-test-password"
	if err := l.SetAdmin("admin", pass); err != nil {
		t.Fatal(err)
	}
	actor, revision, ok := l.Authenticate("admin", pass)
	if !ok {
		t.Fatal("sign-in")
	}
	if err := l.SetAccount("alex", pass, Creator); err != nil {
		t.Fatal(err)
	}
	old, _ := l.Account("alex")
	if err := l.RemoveAccount("alex"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccount("alex", pass, Creator); err != nil {
		t.Fatal(err)
	}
	if err := l.ManageAccount(actor, revision, "alex", old.EditTag, "suspend", ""); !errors.Is(err, ErrStaleEdit) {
		t.Fatal("edited replacement user")
	}
	current, _ := l.Account("alex")
	if err := l.SetAdmin("admin", pass); err != nil {
		t.Fatal(err)
	}
	if err := l.ManageAccount(actor, revision, "alex", current.EditTag, "role", Operator); !errors.Is(err, ErrAccountChanged) {
		t.Fatal("accepted stale administrator")
	}
	actor, revision, _ = l.Authenticate("admin", pass)
	if err := l.ManageAccount(actor, revision, "alex", current.EditTag, "role", Admin); err == nil {
		t.Fatal("dashboard admin promotion")
	}
	if err := l.ManageAccount(actor, revision, "alex", current.EditTag, "suspend", ""); err != nil {
		t.Fatal(err)
	}
	disabled, _ := l.Account("alex")
	if err := l.ManageAccount(actor, revision, "alex", disabled.EditTag, "role", Player); err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccount("alex", "reset-test-password", Player); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := l.Authenticate("alex", "reset-test-password"); ok {
		t.Fatal("CLI reset bypassed suspension")
	}
	persisted := Local{Directory: l.Directory}
	target, ok := persisted.Account("alex")
	if !ok || target.Role != Player || !target.Suspended || target.Subject != current.Subject {
		t.Fatal("lost suspended user after restart")
	}
	if err := persisted.ManageAccount(actor, revision, "alex", target.EditTag, "reactivate", ""); err != nil {
		t.Fatal(err)
	}
	if id, _, ok := persisted.Authenticate("alex", "reset-test-password"); !ok || id.Role != Player {
		t.Fatal("reactivation failed")
	}
}

func TestLastActiveAdministrator(t *testing.T) {
	l := Local{Directory: t.TempDir()}
	const pass = "long-test-password"
	for _, name := range []string{"first", "second"} {
		if err := l.SetAdmin(name, pass); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.SetSuspended("second", true); err != nil {
		t.Fatal(err)
	}
	id, rev, ok := l.Authenticate("first", pass)
	if !ok {
		t.Fatal("sign-in")
	}
	for action, change := range map[string]func() error{
		"remove":              func() error { return l.RemoveAccount("first") },
		"demote":              func() error { return l.ChangeRole("first", Operator) },
		"reset with demotion": func() error { return l.SetAccount("first", "replacement-password", Creator) },
		"suspend":             func() error { return l.SetSuspended("first", true) },
	} {
		if err := change(); !errors.Is(err, ErrLastAdmin) || !l.Current(id, rev) {
			t.Fatalf("%s changed the last active admin or returned the wrong error: %v", action, err)
		}
	}
	if err := l.SetAdmin("first", "replacement-password"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetSuspended("second", false); err != nil {
		t.Fatal(err)
	}

	// Cross-command races must leave exactly one active administrator.
	results := make(chan error, 2)
	go func() { results <- l.ChangeRole("first", Player) }()
	go func() { results <- l.RemoveAccount("second") }()
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrLastAdmin) || b == nil && errors.Is(a, ErrLastAdmin)) {
		t.Fatalf("concurrent changes: %v, %v", a, b)
	}
}
