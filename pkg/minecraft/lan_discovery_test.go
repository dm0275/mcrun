package minecraft

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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

func TestSelectLANGamePort(t *testing.T) {
	bindings := []gamePortBinding{{"127.0.0.1", "25565"}, {"::", "25565"}, {"0.0.0.0", "25576"}}
	if got := selectGamePort(bindings, "192.0.2.10"); got != (gamePortBinding{"192.0.2.10", "25576"}) {
		t.Fatalf("wrong LAN binding: %+v", got)
	}
	if got := selectGamePort(bindings[:2], ""); got.HostPort != "" {
		t.Fatalf("advertised an IPv6 or loopback binding: %+v", got)
	}
}

func TestLANComposeLifecycle(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux discovery backend")
	}
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("MCRUN_LAN_DISCOVERY", "")
	t.Setenv("MCRUN_LAN_IP", "192.0.2.10")
	t.Setenv("MCRUN_ANNOUNCER_IMAGE", "mcrun-test:local")
	t.Setenv("MCRUN_TEST_OS", "Debian")
	bin := t.TempDir()
	logFile := filepath.Join(bin, "commands")
	t.Setenv("MCRUN_TEST_DOCKER_LOG", logFile)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$MCRUN_TEST_DOCKER_LOG"
case "$1" in
  info) printf 'linux\t%s\t6.12.76-amd64\n' "$MCRUN_TEST_OS" ;;
  inspect) printf '[{"HostIp":"0.0.0.0","HostPort":"25576"}]\n' ;;
  compose)
    if [ "$4" = config ]; then
      file="${3##*/}"
      world="${file#docker-compose-}"
      world="${world%.yaml}"
      printf '{"services":{"%s":{"image":"dm0275/minecraft-server:forge-1.20.1","container_name":"%s-minecraft"}}}\n' "$world" "$world"
    elif [ "$5" = '-' ]; then
      cat >> "$MCRUN_TEST_DOCKER_LOG"
      printf '\n' >> "$MCRUN_TEST_DOCKER_LOG"
    fi ;;
  *) exit 1 ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := NewMinecraftForgeConfig()
	cfg.WorldName = "forge-lan"
	for _, op := range []func(*MinecraftConfig) error{SetupDirectories, GenerateComposeFile, SaveServerMetadata, StartServer} {
		if err := op(cfg); err != nil {
			t.Fatal(err)
		}
	}
	if LANDiscoveryAvailable() {
		t.Fatal("discovery is available without deployment opt-in")
	}
	t.Setenv("MCRUN_LAN_DISCOVERY", "compose")
	if !LANDiscoveryAvailable() {
		t.Fatal("discovery is unavailable after opt-in on Linux")
	}
	if err := StartServerFromCompose(cfg.WorldName); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(cfg.dockerComposeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetWorldLANDiscovery(cfg.WorldName, false); err != nil {
		t.Fatal(err)
	}
	if err := SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	if showInLAN(cfg.ShowInLANGames) {
		t.Fatal("regenerating metadata re-enabled discovery")
	}
	if err := StartServerFromCompose(cfg.WorldName); err != nil {
		t.Fatal(err)
	}
	if err := SetWorldLANDiscovery(cfg.WorldName, true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCRUN_TEST_OS", "Docker Desktop")
	if err := StartServerFromCompose(cfg.WorldName); err != nil {
		t.Fatal(err)
	}
	if err := StopServer(cfg.dockerComposeFile); err != nil {
		t.Fatal(err)
	}
	if current, err := os.ReadFile(cfg.dockerComposeFile); err != nil || !bytes.Equal(current, saved) {
		t.Fatalf("saved Compose file changed: %v", err)
	}
	commands, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	for fragment, want := range map[string]int{
		"up -d --no-deps --pull never _mcrun-lan-forge-lan": 2,
		"rm -s -f _mcrun-lan-forge-lan":                     3,
		"info --format":                                     4,
		"-f - down":                                         1,
		`"advertise-lan","--port","25576","--bind-ip","192.0.2.10","forge-lan"`: 2,
		`"network_mode":"host"`: 2,
	} {
		if got := strings.Count(string(commands), fragment); got != want {
			t.Errorf("%q occurred %d times, want %d\n%s", fragment, got, want, commands)
		}
	}
}
