package minecraft

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestComposeLANDiscoveryMode(t *testing.T) {
	for _, mode := range []string{"", "off", "native", "compose"} {
		t.Setenv("MCRUN_LAN_DISCOVERY", mode)
		if got, want := composeLANDiscoveryEnabled(), mode == "compose"; got != want {
			t.Errorf("discovery enabled for %q = %t, want %t", mode, got, want)
		}
	}
}

func TestLANDockerBackend(t *testing.T) {
	for _, test := range []struct {
		info      string
		supported bool
	}{
		{"linux\tDebian GNU/Linux 13\t6.12.76-amd64", true},
		{"linux\tDocker Desktop\t6.12.76-linuxkit", false},
		{"linux\tAlpine Linux\t6.12.76-linuxkit", false},
		{"windows\tWindows Server\t10.0", false},
		{"linux\t\tunknown", false},
	} {
		if got := supportsLANBackend(test.info); got != test.supported {
			t.Errorf("supportsLANBackend(%q) = %t, want %t", test.info, got, test.supported)
		}
	}
}

func TestLANWorldInventory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	for _, world := range []string{"first", "second", "stopped", "hidden"} {
		cfg := NewMinecraftForgeConfig()
		cfg.WorldName = world
		for _, prepare := range []func(*MinecraftConfig) error{SetupDirectories, GenerateComposeFile, SaveServerMetadata} {
			if err := prepare(cfg); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".mcrunignore"), []byte("hidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	installLANDockerFixture(t, `case "$1" in
  ps) printf 'first-minecraft\nsecond-minecraft\nhidden-minecraft\nmcrun-lan-announcer\n' ;;
  inspect)
    shift 5
    for name; do
      case "$name" in
        first-minecraft) printf '/first-minecraft\t[{"HostIp":"0.0.0.0","HostPort":"25576"},{"HostIp":"::","HostPort":"25576"}]\n' ;;
        second-minecraft) printf '/second-minecraft\t[{"HostIp":"192.0.2.10","HostPort":"25577"},{"HostIp":"127.0.0.1","HostPort":"25578"}]\n' ;;
        *) exit 1 ;;
      esac
    done ;;
  *) exit 1 ;;
esac`)
	first := LANWorld{Name: "first", Port: 25576}
	second := LANWorld{Name: "second", Port: 25577, HostIP: "192.0.2.10"}
	worlds, err := LANWorlds(context.Background())
	if err != nil || !reflect.DeepEqual(worlds, []LANWorld{first, second}) {
		t.Fatalf("inventory = %+v, %v", worlds, err)
	}
	compose := composePath(home, "first")
	saved, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetWorldLANDiscovery("first", false); err != nil {
		t.Fatal(err)
	}
	worlds, err = LANWorlds(context.Background())
	if err != nil || !reflect.DeepEqual(worlds, []LANWorld{second}) {
		t.Fatalf("inventory after toggle = %+v, %v", worlds, err)
	}
	if current, err := os.ReadFile(compose); err != nil || !reflect.DeepEqual(current, saved) {
		t.Fatalf("saved Compose file changed: %v", err)
	}
}

func TestRetireLegacyLANAnnouncers(t *testing.T) {
	removed := filepath.Join(t.TempDir(), "removed")
	t.Setenv("MCRUN_TEST_REMOVED", removed)
	installLANDockerFixture(t, `case "$1" in
  ps) printf 'old\t_mcrun-lan-older-world\nother\t_mcrun-lan-other\nshared\tlan-announcer\ngame\tgame\n' ;;
  inspect)
    case "$6" in
      old) printf 'host\t["advertise-lan","--port","25565","--bind-ip","","older-world"]\n' ;;
      other) printf 'host\t["other-command"]\n' ;;
      *) exit 1 ;;
    esac ;;
  rm) printf '%s\n' "$3" >> "$MCRUN_TEST_REMOVED" ;;
  *) exit 1 ;;
esac`)
	if err := RetireLegacyLANAnnouncers(context.Background()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(removed); err != nil || strings.TrimSpace(string(data)) != "old" {
		t.Fatalf("removed containers = %q, %v", data, err)
	}
}

func installLANDockerFixture(t *testing.T, body string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
