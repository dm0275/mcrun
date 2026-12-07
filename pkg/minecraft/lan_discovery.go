package minecraft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dm0275/mcrun/pkg/version"
	"github.com/dm0275/mcrun/utils"
)

type lanDiscoveryBackend interface {
	start(composeFile, world string, binding gamePortBinding) error
}

type linuxLANDiscovery struct{}

type gamePortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// LANDiscoveryAvailable reports whether this deployment can advertise worlds.
func LANDiscoveryAvailable() bool {
	return lanBackend() != nil
}

func lanBackend() lanDiscoveryBackend {
	if runtime.GOOS != "linux" || !composeLANDiscoveryEnabled() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// The dashboard's OS is also Linux inside Docker Desktop. Ask the engine.
	info, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.OSType}}\t{{.OperatingSystem}}\t{{.KernelVersion}}").Output()
	if err != nil || !supportsLANBackend(string(info)) {
		return nil
	}
	return linuxLANDiscovery{}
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

// SetWorldLANDiscovery updates the saved preference and reconciles a running
// world's announcer. The caller holds the provisioning lock.
func SetWorldLANDiscovery(world string, enabled bool) error {
	meta, err := LoadWorldMetadata(world)
	if err != nil {
		return err
	}
	cfg := &MinecraftConfig{WorldName: world}
	composeFile, err := GetComposeFile(cfg)
	if err != nil {
		return err
	}
	if err := validateSavedCompose(composeFile, world, map[string]string{
		"JAVA_MIN_MEM": meta.MinMemory,
		"JAVA_MAX_MEM": meta.MaxMemory,
	}); err != nil {
		return err
	}
	previous := meta.ShowInLANGames
	if err := reconcileLANDiscovery(composeFile, world, &enabled); err != nil {
		return err
	}
	meta.ShowInLANGames = &enabled
	if err := saveMetadata(filepath.Join(filepath.Dir(composeFile), world, metadataFileName), meta); err != nil {
		return errors.Join(err, reconcileLANDiscovery(composeFile, world, previous))
	}
	return nil
}

func reconcileLANDiscovery(composeFile, world string, preference *bool) error {
	if !showInLAN(preference) || !composeLANDiscoveryEnabled() {
		return runLANCompose(composeFile, world, nil, "rm", "-s", "-f", lanServiceName(world))
	}
	backend := lanBackend()
	if backend == nil {
		return nil
	}
	binding, err := runningGamePort(world, strings.TrimSpace(os.Getenv("MCRUN_LAN_IP")))
	if err != nil {
		return err
	}
	if binding.HostPort == "" {
		return runLANCompose(composeFile, world, nil, "rm", "-s", "-f", lanServiceName(world))
	}
	return backend.start(composeFile, world, binding)
}

func runningGamePort(world, bindIP string) (gamePortBinding, error) {
	out, err := utils.Exec(utils.ExecConfig{
		Command: "docker",
		Args: []string{"inspect", "--format",
			`{{if .State.Running}}{{json (index .NetworkSettings.Ports "25565/tcp")}}{{end}}`, world + "-minecraft"},
	})
	if err != nil {
		if strings.Contains(out, "No such object") || strings.Contains(out, "No such container") {
			return gamePortBinding{}, nil
		}
		return gamePortBinding{}, fmt.Errorf("inspect Minecraft game port: %w: %s", err, strings.TrimSpace(out))
	}
	if strings.TrimSpace(out) == "" {
		return gamePortBinding{}, nil
	}
	var bindings []gamePortBinding
	if err := json.Unmarshal([]byte(out), &bindings); err != nil {
		return gamePortBinding{}, fmt.Errorf("decode Minecraft game ports: %w", err)
	}
	return selectGamePort(bindings, bindIP), nil
}

func selectGamePort(bindings []gamePortBinding, bindIP string) gamePortBinding {
	for _, binding := range bindings {
		if parsePort(binding.HostPort) == 0 {
			continue
		}
		if binding.HostIP == "" || binding.HostIP == "0.0.0.0" {
			return gamePortBinding{HostIP: bindIP, HostPort: binding.HostPort}
		}
		if ip := net.ParseIP(binding.HostIP); ip.To4() != nil && !ip.IsLoopback() && (bindIP == "" || ip.Equal(net.ParseIP(bindIP))) {
			return binding
		}
	}
	return gamePortBinding{}
}

func lanServiceName(world string) string {
	// World names must start with an alphanumeric character. Reserve this prefix
	// so announcers stay distinct even when worlds share a Compose project name.
	return "_mcrun-lan-" + world
}

func (linuxLANDiscovery) start(composeFile, world string, binding gamePortBinding) error {
	image := strings.TrimSpace(os.Getenv("MCRUN_ANNOUNCER_IMAGE"))
	pull := "never"
	if image == "" {
		if release := version.Release(); release != "" {
			image = "dm0275/mcrun:v" + strings.TrimPrefix(release, "v")
			pull = "missing"
		} else {
			image = "mcrun-mcrun:latest"
		}
	}
	name := lanServiceName(world)
	return runLANCompose(composeFile, world, map[string]any{
		"image":        image,
		"command":      []string{"advertise-lan", "--port", binding.HostPort, "--bind-ip", binding.HostIP, world},
		"network_mode": "host",
		"user":         "65534:65534",
		"read_only":    true,
		"cap_drop":     []string{"ALL"},
		"security_opt": []string{"no-new-privileges:true"},
		"healthcheck":  map[string]bool{"disable": true},
		"restart":      "on-failure:3",
	}, "up", "-d", "--no-deps", "--pull", pull, name)
}

func runLANCompose(composeFile, world string, service map[string]any, args ...string) error {
	if service == nil {
		// Compose only needs the managed service name to stop or remove it.
		service = map[string]any{"image": "dm0275/mcrun"}
	}
	override, err := json.Marshal(map[string]any{"services": map[string]any{lanServiceName(world): service}})
	if err != nil {
		return err
	}
	out, err := utils.Exec(utils.ExecConfig{
		Command: "docker",
		Args:    append([]string{"compose", "-f", composeFile, "-f", "-"}, args...),
		Stdin:   bytes.NewReader(override),
	})
	if err != nil {
		return fmt.Errorf("manage LAN announcer for %q: %w: %s", world, err, strings.TrimSpace(out))
	}
	return nil
}
