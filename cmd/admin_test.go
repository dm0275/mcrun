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
	password := "long temporary test password"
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
