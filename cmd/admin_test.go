package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
)

func TestAdminCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	local := auth.Local{Directory: home}
	password := "long-temporary-test-password"
	run := func(input string, args ...string) error {
		t.Helper()
		var output bytes.Buffer
		cmd := NewCLI().rootCmd
		cmd.SetOut(&output)
		cmd.SetErr(&output)
		cmd.SetIn(strings.NewReader(input))
		cmd.SetArgs(append([]string{"admin"}, args...))
		err := cmd.Execute()
		if strings.Contains(output.String(), password) {
			t.Fatal("password printed")
		}
		return err
	}
	for _, tc := range []struct{ name, password string }{
		{"../tester", password}, {"tester", "short"}, {"tester", strings.Repeat(" ", 15)}, {"tester", strings.Repeat("x", 1025)},
	} {
		if run(tc.password, "set", tc.name, "--password-stdin") == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if err := run(password+"\n", "set", "tester", "--password-stdin"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".admin-tester.json")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("expected private credential")
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(password)) {
		t.Fatal("expected hashed password")
	}
	id, rev, ok := local.Authenticate("tester", password)
	if !ok || id.Role != auth.Admin || !local.Current(id, rev) {
		t.Fatal("could not use saved account")
	}
	if err := run(password, "set", "other", "--password-stdin"); err != nil {
		t.Fatal(err)
	}
	if err := run("", "remove", "tester"); err != nil {
		t.Fatal(err)
	}
	if local.Current(id, rev) {
		t.Fatal("removed account is still valid")
	}
	if _, _, ok := local.Authenticate("other", password); !ok {
		t.Fatal("unrelated admin removed")
	}
}

func TestAccountRoleChange(t *testing.T) {
	local := auth.Local{Directory: t.TempDir()}
	t.Setenv("MCRUN_DIR", local.Directory)
	const password = "temporary-passphrase-for-tests"
	run := func(args ...string) error {
		cmd := NewCLI().rootCmd
		cmd.SetIn(strings.NewReader(password + "\n"))
		cmd.SetArgs(append([]string{"account"}, args...))
		return cmd.Execute()
	}
	if run("set", "alex", "--password-stdin") == nil {
		t.Fatal("account set requires an explicit role")
	}
	if err := run("set", "alex", "--role", "creator", "--password-stdin"); err != nil {
		t.Fatal(err)
	}
	id, revision, ok := local.Authenticate("alex", password)
	if !ok || id.Role != auth.Creator {
		t.Fatal("creator unavailable")
	}
	if err := run("role", "alex", "operator"); err != nil {
		t.Fatal(err)
	}
	updated, _, ok := local.Authenticate("alex", password)
	if !ok || updated.Role != auth.Operator || !updated.Matches(id.Principal) {
		t.Fatal("role change lost the identity or password")
	}
	if err := run("role", "alex", "creator"); err != nil {
		t.Fatal(err)
	}
	if local.Current(id, revision) {
		t.Fatal("old session reactivated")
	}
}

func TestPlayerPasswordPolicy(t *testing.T) {
	local := auth.Local{Directory: t.TempDir()}
	t.Setenv("MCRUN_DIR", local.Directory)
	set := func(role, password string) error {
		t.Helper()
		cmd := NewCLI().rootCmd
		cmd.SetIn(strings.NewReader(password + "\n"))
		cmd.SetArgs([]string{"account", "set", "alex", "--role", role, "--password-stdin"})
		return cmd.Execute()
	}
	const short = "abcdefgh"
	if err := set(auth.Player, short); err == nil {
		t.Fatal("default player minimum should be 15")
	}
	policy := filepath.Join(local.Directory, ".authorization.yaml")
	if err := os.WriteFile(policy, []byte("player: {minPasswordLength: 8}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{auth.Admin, auth.Creator, auth.Operator, auth.Player} {
		for _, password := range []string{" leadingpassword", "trailingpassword ", "two wordsarelong", "embedded\twhitespace", "unicode\u00a0whitespace", "linebreak\npassword", strings.Repeat("é", 7)} {
			if err := local.SetAccount("alex", password, role); err == nil {
				t.Fatalf("invalid password accepted for %s", role)
			}
		}
		if role != auth.Player && set(role, strings.Repeat("a", 14)) == nil {
			t.Fatalf("short password accepted for %s", role)
		}
	}
	if err := set(auth.Player, short); err != nil {
		t.Fatal(err)
	}
	player, revision, ok := local.Authenticate("alex", short)
	if !ok || player.Role != auth.Player {
		t.Fatal("player could not sign in")
	}
	if err := os.WriteFile(policy, []byte("player: {minPasswordLength: 12}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if set(auth.Player, short) == nil {
		t.Fatal("ignored updated minimum on reset")
	}
	for _, role := range []string{auth.Admin, auth.Creator, auth.Operator} {
		if local.ChangeRole("alex", role) == nil {
			t.Fatalf("promoted short password to %s", role)
		}
	}
	if !local.Current(player, revision) {
		t.Fatal("rejected changes altered account")
	}
	if err := set(auth.Operator, "abcdefghijklmno"); err != nil {
		t.Fatal(err)
	}
	updated, ok := local.Lookup("alex")
	if !ok || !updated.Matches(player.Principal) || updated.Role != auth.Operator || local.Current(player, revision) {
		t.Fatal("reset and promotion must preserve subject and revoke old sessions")
	}
}

func TestAccountSuspensionCLI(t *testing.T) {
	local := auth.Local{Directory: t.TempDir()}
	t.Setenv("MCRUN_DIR", local.Directory)
	const pass = "temporary-test-password"
	run := func(action, user string) error {
		cmd := NewCLI().rootCmd
		cmd.SetArgs([]string{"account", action, user})
		return cmd.Execute()
	}
	if err := local.SetAdmin("first", pass); err != nil {
		t.Fatal(err)
	}
	if run("suspend", "first") == nil {
		t.Fatal("suspended last administrator")
	}
	if err := local.SetAdmin("second", pass); err != nil {
		t.Fatal(err)
	}
	if err := run("suspend", "first"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := local.Authenticate("first", pass); ok {
		t.Fatal("suspended administrator signed in")
	}
	if run("suspend", "second") == nil {
		t.Fatal("counted suspended administrator")
	}
	if err := run("reactivate", "first"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := local.Authenticate("first", pass); !ok {
		t.Fatal("reactivation failed")
	}
}
