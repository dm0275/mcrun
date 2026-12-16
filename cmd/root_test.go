package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandFlags(t *testing.T) {
	for _, tc := range []struct {
		path      []string
		defaults  map[string]string
		args      []string
		overrides map[string]string
	}{
		{[]string{"api"}, map[string]string{"host": "0.0.0.0", "port": "8080", "ui-dir": ""},
			[]string{"--host", "127.0.0.1", "--port=9090", "--ui-dir", "ui/dist"},
			map[string]string{"host": "127.0.0.1", "port": "9090", "ui-dir": "ui/dist"}},
		{[]string{"forge", "start"}, map[string]string{"port": "auto", "rcon-port": "auto", "enable-rcon": "false"},
			[]string{"--world-name", "test", "--enable-rcon", "--port", "25566"},
			map[string]string{"world-name": "test", "enable-rcon": "true", "port": "25566"}},
	} {
		t.Run(strings.Join(tc.path, " "), func(t *testing.T) {
			cmd, rest, err := NewCLI().rootCmd.Find(tc.path)
			if err != nil || len(rest) != 0 {
				t.Fatalf("find command: %v, remaining %v", err, rest)
			}
			check := func(values map[string]string, changed bool) {
				t.Helper()
				for name, want := range values {
					flag := cmd.Flags().Lookup(name)
					if flag == nil || flag.Value.String() != want || flag.Changed != changed {
						t.Errorf("expected --%s=%s, changed=%v", name, want, changed)
					}
				}
			}
			check(tc.defaults, false)
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			check(tc.overrides, true)
		})
	}
}

func TestServerManagementCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("PATH", t.TempDir())
	run := func(args ...string) (string, error) {
		t.Helper()
		root := NewCLI().rootCmd
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}

	world := filepath.Join(home, "example")
	if err := os.Mkdir(world, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(world, "metadata.json"), []byte(`{"worldName":"example","type":"forge"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"servers", "delete"},
		{"servers", "delete", "--world-name", "invalid name"},
		{"api", "--port", "invalid"},
	} {
		if _, err := run(args...); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if out, err := run("servers", "list"); err != nil || !strings.Contains(out, "example") || !strings.Contains(out, "forge") {
		t.Fatalf("list: %q, %v", out, err)
	}
	if out, err := run("servers", "delete", "--world-name=example"); err != nil || !strings.Contains(out, "Deleted server example") {
		t.Fatalf("delete: %q, %v", out, err)
	}
	if out, err := run("servers", "list"); err != nil || !strings.Contains(out, "No servers found") {
		t.Fatalf("list after deletion: %q, %v", out, err)
	}
}
