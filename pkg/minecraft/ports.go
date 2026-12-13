package minecraft

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dm0275/mcrun/utils"
	"gopkg.in/yaml.v3"
)

const maxTCPPort = 65535

// AssignServerPorts resolves automatic ports and validates manual overrides.
// The caller saves the resolved values in the world's metadata and Compose file.
func AssignServerPorts(cfg *MinecraftConfig) error {
	game, err := requestedPort(cfg.Port, "game port")
	if err != nil {
		return err
	}
	var rcon int
	if cfg.EnableRcon {
		rcon, err = requestedPort(cfg.RconPort, "RCON port")
		if err != nil {
			return err
		}
		if game != 0 && game == rcon {
			return fmt.Errorf("game port and RCON port must differ")
		}
	}

	reserved, err := reservedPorts(cfg.WorldName)
	if err != nil {
		return err
	}
	if owner, taken := reserved[game]; game != 0 && taken {
		return fmt.Errorf("game port %d is %s", game, owner)
	}
	if owner, taken := reserved[rcon]; rcon != 0 && taken {
		return fmt.Errorf("RCON port %d is %s", rcon, owner)
	}
	// Hold explicit choices before finding any automatic ones.
	if rcon != 0 {
		reserved[rcon] = "selected for RCON"
	}
	if game == 0 {
		game, err = firstFreePort(25565, reserved)
		if err != nil {
			return fmt.Errorf("assign game port: %w", err)
		}
	}
	if cfg.EnableRcon && rcon == 0 {
		reserved[game] = "selected for gameplay"
		rcon, err = firstFreePort(25575, reserved)
		if err != nil {
			return fmt.Errorf("assign RCON port: %w", err)
		}
	}
	cfg.Port = strconv.Itoa(game)
	if cfg.EnableRcon {
		cfg.RconPort = strconv.Itoa(rcon)
	}
	return nil
}

func requestedPort(value, label string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "auto") {
		return 0, nil
	}
	port := parsePort(value)
	if port == 0 {
		return 0, fmt.Errorf("%s must be Auto or a number from 1 to %d", label, maxTCPPort)
	}
	return port, nil
}

func parsePort(value string) int {
	port, err := strconv.ParseUint(value, 10, 16)
	if err != nil {
		return 0
	}
	return int(port)
}

func firstFreePort(start int, reserved map[int]string) (int, error) {
	for port := start; port <= maxTCPPort; port++ {
		if _, taken := reserved[port]; !taken {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no available TCP port between %d and %d", start, maxTCPPort)
}

func reservedPorts(excludeWorld string) (map[int]string, error) {
	servers, err := listServers(false)
	if err != nil {
		return nil, err
	}
	reserved := make(map[int]string)
	for _, server := range servers {
		meta := server.Metadata
		if strings.EqualFold(server.WorldName, excludeWorld) {
			continue
		}
		owner := "reserved by server " + server.WorldName
		if meta == nil {
			for _, port := range savedComposePorts(composePath(filepath.Dir(server.Path), server.WorldName), server.WorldName, 0) {
				reserved[port] = owner
			}
			continue
		}
		if port := parsePort(strings.TrimSpace(meta.Port)); port != 0 {
			reserved[port] = owner
		}
		if port := parsePort(strings.TrimSpace(meta.RconPort)); meta.EnableRcon && port != 0 {
			reserved[port] = owner
		}
	}
	addDockerPorts(reserved, excludeWorld+"-minecraft")
	return reserved, nil
}

// A target of zero returns all published TCP ports.
func savedComposePorts(filename, world string, target int) []int {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	ports := yamlValue(composeService(&doc, world), "ports")
	if ports == nil || ports.Kind != yaml.SequenceNode {
		return nil
	}
	var published []int
	for _, binding := range ports.Content {
		var host, container string
		if binding.Kind == yaml.ScalarNode {
			value, protocol, _ := strings.Cut(binding.Value, "/")
			if protocol != "" && protocol != "tcp" {
				continue
			}
			if pos := strings.LastIndexByte(value, ':'); pos >= 0 {
				container = value[pos+1:]
				host = value[:pos]
				host = host[strings.LastIndexByte(host, ':')+1:]
			}
		} else if port := yamlValue(binding, "published"); port != nil {
			if protocol := yamlValue(binding, "protocol"); protocol == nil || protocol.Value == "tcp" {
				host = port.Value
				if port := yamlValue(binding, "target"); port != nil {
					container = port.Value
				}
			}
		}
		if target != 0 && parsePort(container) != target {
			continue
		}
		if port := parsePort(host); port != 0 {
			published = append(published, port)
		}
	}
	return published
}

// Docker can report host bindings from containers outside mcrun. Saved world
// reservations still apply when the daemon is unavailable.
func addDockerPorts(reserved map[int]string, excludeContainer string) {
	out, err := utils.Exec(utils.ExecConfig{
		Command: "docker",
		Args:    []string{"ps", "--format", "{{.Names}}\t{{.Ports}}"},
	})
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		name, bindings, found := strings.Cut(line, "\t")
		if !found || name == excludeContainer {
			continue
		}
		for _, binding := range strings.Split(bindings, ",") {
			host, target, published := strings.Cut(strings.TrimSpace(binding), "->")
			if !published || !strings.HasSuffix(target, "/tcp") {
				continue
			}
			first, last, isRange := strings.Cut(host[strings.LastIndexByte(host, ':')+1:], "-")
			start, end := parsePort(first), parsePort(last)
			if !isRange {
				end = start
			}
			for port := start; start != 0 && port <= end; port++ {
				if _, taken := reserved[port]; !taken {
					reserved[port] = "published by container " + name
				}
			}
		}
	}
}
