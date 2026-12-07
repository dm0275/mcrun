package minecraft

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const legacyLANServicePrefix = "_mcrun-lan-"

// LANWorld is a running world's published IPv4 game endpoint. An empty HostIP
// means the port is published on all IPv4 interfaces.
type LANWorld struct {
	Name   string `json:"name"`
	Port   int    `json:"port"`
	HostIP string `json:"hostIp,omitempty"`
}

type gamePortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// LANDiscoveryAvailable reports whether this deployment supports Compose LAN discovery.
func LANDiscoveryAvailable() bool {
	if runtime.GOOS != "linux" || !composeLANDiscoveryEnabled() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// The dashboard also runs on Linux inside Docker Desktop. Ask the engine.
	info, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.OSType}}\t{{.OperatingSystem}}\t{{.KernelVersion}}").Output()
	return err == nil && supportsLANBackend(string(info))
}

func composeLANDiscoveryEnabled() bool {
	return strings.TrimSpace(os.Getenv("MCRUN_LAN_DISCOVERY")) == "compose"
}

func supportsLANBackend(info string) bool {
	fields := strings.Split(strings.TrimSpace(strings.ToLower(info)), "\t")
	return len(fields) == 3 && fields[0] == "linux" && fields[1] != "" && fields[2] != "" &&
		!strings.Contains(fields[1], "docker desktop") && !strings.Contains(fields[2], "linuxkit")
}

func showInLAN(preference *bool) bool {
	return preference == nil || *preference
}

// SetWorldLANDiscovery saves the preference read by the shared announcer.
// The caller holds the provisioning lock.
func SetWorldLANDiscovery(world string, enabled bool) error {
	meta, err := LoadWorldMetadata(world)
	if err != nil {
		return err
	}
	composeFile, err := GetComposeFile(&MinecraftConfig{WorldName: world})
	if err != nil {
		return err
	}
	meta.ShowInLANGames = &enabled
	return saveMetadata(filepath.Join(filepath.Dir(composeFile), world, metadataFileName), meta)
}

// LANWorlds lists the actual published game ports of enabled, running worlds.
func LANWorlds(ctx context.Context) ([]LANWorld, error) {
	home, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	ignored, err := ignoredWorlds(home)
	if err != nil {
		return nil, err
	}
	servers, err := listServers(false)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]string)
	for _, server := range servers {
		if server.HasCompose && server.Metadata != nil && !ignored[server.WorldName] && showInLAN(server.Metadata.ShowInLANGames) {
			enabled[server.WorldName+"-minecraft"] = server.WorldName
		}
	}
	worlds := make([]LANWorld, 0)
	if len(enabled) == 0 {
		return worlds, nil
	}
	running, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "status=running", "--format", "{{.Names}}").Output()
	if err != nil {
		return nil, fmt.Errorf("list running Minecraft containers: %w", err)
	}
	args := []string{"inspect", "--type", "container", "--format",
		`{{.Name}}	{{if .State.Running}}{{json (index .NetworkSettings.Ports "25565/tcp")}}{{else}}null{{end}}`}
	for _, name := range strings.Fields(string(running)) {
		if _, ok := enabled[name]; ok {
			args = append(args, name)
		}
	}
	if len(args) == 5 {
		return worlds, nil
	}
	data, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("inspect published game ports: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		name, ports, ok := strings.Cut(line, "\t")
		world := enabled[strings.TrimPrefix(name, "/")]
		if !ok || world == "" {
			continue
		}
		var bindings []gamePortBinding
		if err := json.Unmarshal([]byte(ports), &bindings); err != nil {
			return nil, fmt.Errorf("decode game ports for %q: %w", world, err)
		}
		worlds = append(worlds, publishedLANPorts(world, bindings)...)
	}
	return worlds, nil
}

func publishedLANPorts(world string, bindings []gamePortBinding) []LANWorld {
	var worlds []LANWorld
	for _, binding := range bindings {
		port := parsePort(binding.HostPort)
		if port == 0 {
			continue
		}
		if binding.HostIP == "" || binding.HostIP == "0.0.0.0" {
			worlds = append(worlds, LANWorld{Name: world, Port: port})
		} else if ip := net.ParseIP(binding.HostIP).To4(); ip != nil && !ip.IsLoopback() {
			worlds = append(worlds, LANWorld{Name: world, Port: port, HostIP: ip.String()})
		}
	}
	return worlds
}

// RetireLegacyLANAnnouncers removes the per-world announcer containers installed
// by earlier releases. Match their service, command and network before removal.
func RetireLegacyLANAnnouncers(ctx context.Context) error {
	data, err := exec.CommandContext(ctx, "docker", "ps", "-a", "--no-trunc", "--format",
		`{{.ID}}	{{.Label "com.docker.compose.service"}}`).Output()
	if err != nil {
		return fmt.Errorf("list legacy LAN announcers: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		id, service, _ := strings.Cut(line, "\t")
		world, legacy := strings.CutPrefix(service, legacyLANServicePrefix)
		if !legacy || ValidateWorldName(world) != nil {
			continue
		}
		inspect, err := exec.CommandContext(ctx, "docker", "inspect", "--type", "container", "--format",
			`{{.HostConfig.NetworkMode}}	{{json .Config.Cmd}}`, id).Output()
		if err != nil {
			return fmt.Errorf("inspect legacy LAN announcer for %q: %w", world, err)
		}
		network, command, _ := strings.Cut(strings.TrimSpace(string(inspect)), "\t")
		var args []string
		if network != "host" || json.Unmarshal([]byte(command), &args) != nil ||
			len(args) != 6 || args[0] != "advertise-lan" || args[1] != "--port" || args[3] != "--bind-ip" || args[5] != world {
			continue
		}
		if err := exec.CommandContext(ctx, "docker", "rm", "-f", id).Run(); err != nil {
			return fmt.Errorf("retire legacy LAN announcer for %q: %w", world, err)
		}
	}
	return nil
}
