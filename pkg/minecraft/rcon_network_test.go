package minecraft

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateRconDefaults(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("MCRUN_RCON_BIND_IP", "")
	var previous string
	for i, password := range []string{"", "minecraft", "private-test-password"} {
		cfg := NewMinecraftConfig()
		cfg.WorldName = fmt.Sprintf("private-%d", i)
		cfg.EnableRcon = true
		cfg.RconPassword = password
		if err := SetupDirectories(cfg); err != nil {
			t.Fatal(err)
		}
		if err := GenerateComposeFile(cfg); err != nil {
			t.Fatal(err)
		}
		if err := SaveServerMetadata(cfg); err != nil {
			t.Fatal(err)
		}
		meta, err := LoadWorldMetadata(cfg.WorldName)
		if err != nil || !UsableRconPassword(meta.RconPassword) || meta.RconPassword == previous {
			t.Fatal("missing or reused credential")
		}
		if i == 2 && meta.RconPassword != password {
			t.Fatal("custom password lost")
		}
		previous = meta.RconPassword
		data := readTestFile(t, cfg.dockerComposeFile)
		for _, want := range []string{"127.0.0.1:25575:25575", "RCON_PASSWORD=" + previous, "rcon-" + cfg.WorldName} {
			if !strings.Contains(data, want) {
				t.Fatal("incorrect private Compose settings")
			}
		}
		t.Setenv("MCRUN_RCON_BIND_IP", "192.0.2.1")
		if err := GenerateComposeFile(cfg); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(readTestFile(t, cfg.dockerComposeFile), "192.0.2.1:25575:25575") {
			t.Fatal("missing explicit host binding")
		}
		t.Setenv("MCRUN_RCON_BIND_IP", "invalid")
		if err := GenerateComposeFile(cfg); err == nil {
			t.Fatal("invalid host binding allowed")
		}
		t.Setenv("MCRUN_RCON_BIND_IP", "")
	}
}

func TestSavedRconPolicy(t *testing.T) {
	t.Setenv("MCRUN_RCON_BIND_IP", "")
	for _, tc := range []struct {
		ip, password string
		valid        bool
	}{
		{"", "custom-password", false}, {"0.0.0.0", "custom-password", false},
		{"127.0.0.1", "minecraft", false}, {"127.0.0.1", "", false}, {"127.0.0.1", "custom-password", true},
	} {
		project := fmt.Sprintf(`{"services":{"test":{"image":"dm0275/minecraft-server:1.20.1","container_name":"test-minecraft","ports":[{"host_ip":%q,"target":25575}],"environment":{"ENABLE_RCON":"true","RCON_PASSWORD":%q}}}}`, tc.ip, tc.password)
		err := validateResolvedCompose([]byte(project), t.TempDir(), "test")
		if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrUnsafeCompose) {
			t.Fatalf("binding %q: %v", tc.ip, err)
		}
	}
}

func TestRconNetworkIdentityAndCleanup(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("PATH", bin)
	t.Setenv("CALLS", filepath.Join(home, "calls"))
	file := filepath.Join(home, composeFileName("test"))
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
inspect) printf '%s\nproject\n%s\n' "$CONFIG" '{"project_rcon-test":{"NetworkID":"abc123","IPAddress":"172.20.0.2"}}';;
network) echo "$*" >> "$CALLS";;
*) exit 2;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG", "another-project")
	if _, _, err := ConnectRconNetwork(context.Background(), "test"); err == nil {
		t.Fatal("unrelated container accepted")
	}
	t.Setenv("CONFIG", file)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ip, disconnect, err := ConnectRconNetwork(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	disconnect()
	host, _ := os.Hostname()
	if ip != "172.20.0.2" || readTestFile(t, os.Getenv("CALLS")) != "network connect --gw-priority=-1 abc123 "+host+"\nnetwork disconnect abc123 "+host+"\n" {
		t.Fatal("unexpected network lifecycle")
	}
}
