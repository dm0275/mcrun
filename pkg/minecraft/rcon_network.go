package minecraft

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

func UsableRconPassword(password string) bool {
	value := strings.TrimSpace(password)
	return value != "" && !strings.EqualFold(value, "minecraft") && !strings.ContainsAny(password, "\x00\r\n")
}

func (cfg *MinecraftConfig) EnsureRconPassword() {
	if cfg.EnableRcon && !UsableRconPassword(cfg.RconPassword) {
		cfg.RconPassword = rand.Text()
	}
}

// Only the host operator can change the bind address, never a dashboard user.
func rconBindIP() (string, error) {
	value := strings.TrimSpace(os.Getenv("MCRUN_RCON_BIND_IP"))
	if value == "" {
		return "127.0.0.1", nil
	}
	ip, err := netip.ParseAddr(value)
	if err != nil || !ip.Is4() {
		return "", errors.New("MCRUN_RCON_BIND_IP must be an IPv4 address")
	}
	return ip.String(), nil
}

// ConnectRconNetwork joins the dashboard to the world's bridge for a single
// console operation. The host's loopback interface is outside the dashboard
// container. Only inspect routing and provenance, never the environment.
func ConnectRconNetwork(ctx context.Context, world string) (string, func(), error) {
	file, err := GetComposeFile(&MinecraftConfig{WorldName: world})
	if err != nil {
		return "", nil, err
	}
	self, err := os.Hostname()
	if err != nil || !serverComponentPattern.MatchString(self) {
		return "", nil, errors.New("missing dashboard container identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	const format = `{{index .Config.Labels "com.docker.compose.project.config_files"}}
{{index .Config.Labels "com.docker.compose.project"}}
{{json .NetworkSettings.Networks}}`
	out, err := exec.CommandContext(ctx, "docker", "inspect", "--type", "container", "--format", format, world+"-minecraft").Output()
	if err != nil {
		return "", nil, err
	}
	fields := strings.SplitN(string(out), "\n", 3)
	var networks map[string]struct{ NetworkID, IPAddress string }
	if len(fields) != 3 || fields[0] != file || fields[1] == "" || json.Unmarshal([]byte(fields[2]), &networks) != nil {
		return "", nil, errors.New("unexpected Minecraft container")
	}
	endpoint := networks[fields[1]+"_rcon-"+world]
	ip, err := netip.ParseAddr(endpoint.IPAddress)
	if err != nil || !ip.Is4() || !serverComponentPattern.MatchString(endpoint.NetworkID) {
		return "", nil, errors.New("missing world network")
	}
	if err := exec.CommandContext(ctx, "docker", "network", "connect", "--gw-priority=-1", endpoint.NetworkID, self).Run(); err != nil {
		return "", nil, fmt.Errorf("join world network: %w", err)
	}
	return ip.String(), func() {
		// Cleanup must outlive a cancelled HTTP request.
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		if err := exec.CommandContext(cleanup, "docker", "network", "disconnect", endpoint.NetworkID, self).Run(); err != nil {
			log.Printf("disconnect dashboard from world %q: %v", world, err)
		}
	}, nil
}
