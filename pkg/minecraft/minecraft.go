package minecraft

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/dm0275/mcrun/utils"
)

var ErrPortBind = errors.New("a host TCP port is already in use")

func GetComposeFile(mcconfig *MinecraftConfig) (string, error) {
	if err := ValidateWorldName(mcconfig.WorldName); err != nil {
		return "", err
	}
	mcRunDir, err := McRunHomeDir()
	if err != nil {
		return "", err
	}

	dockerComposeFilePath := composePath(mcRunDir, mcconfig.WorldName)
	if err := validateDataPaths(mcRunDir, dockerComposeFilePath); err != nil {
		return "", err
	}
	if _, err := os.Stat(dockerComposeFilePath); err != nil {
		return "", err
	}

	return dockerComposeFilePath, nil
}

func GenerateComposeFile(mcconfig *MinecraftConfig) error {
	if err := mcconfig.ValidateProvisioning(); err != nil {
		return err
	}
	if err := mcconfig.validateDataPaths(); err != nil {
		return err
	}
	if err := mcconfig.prepareMountSources(); err != nil {
		return err
	}
	bindIP, err := rconBindIP()
	if err != nil && mcconfig.EnableRcon {
		return err
	}
	mcconfig.EnsureRconPassword()
	dockerComposeData := `services:
  {{ quote .WorldName }}:
    tty: true
    stdin_open: true
    image: {{ quote (printf "%s:%s" .Image .Version) }}
    container_name: {{ quote (printf "%s-minecraft" .WorldName) }}
    ports:
      - {{ quote (printf "%s:25565" .Port) }}
      {{- if .EnableRcon }}
      - {{ quote (printf "%s:%s:25575" .RconBindIP .RconPort) }}
    networks:
      - {{ quote (printf "rcon-%s" .WorldName) }}
      {{- end }}
    volumes:
      - type: bind
        source: {{ quote .WorldDir }}
        target: /opt/minecraft/world
      - type: bind
        source: {{ quote .ModsDir }}
        target: /opt/minecraft/mods
      {{- if .LocalServerConfig }}
      - type: bind
        source: {{ quote .ServerConfigFile }}
        target: /opt/minecraft/server.properties
      {{- end }}
      {{- range $dir := .MountDirs }}
      - type: bind
        source: {{ quote (join $.RootDir $dir) }}
        target: {{ quote (printf "/opt/minecraft/%s" $dir) }}
        bind:
          create_host_path: true
      {{- end }}
    environment:
      - {{ quote (printf "JAVA_MIN_MEM=%s" .MinMemory) }}
      - {{ quote (printf "JAVA_MAX_MEM=%s" .MaxMemory) }}
      {{- if .LocalServerConfig }}
      - LOAD_PROPERTY_FILE=true
      {{- end }}
      {{- if .GameMode }}
      - {{ quote (printf "GAMEMODE=%s" .GameMode) }}
      {{- end }}
      {{- if .EnableCmdBlock }}
      - ENABLE_CMD_BLOCK=true
      {{- end}}
      {{- if .EnableRcon }}
      - ENABLE_RCON=true
      - RCON_PORT=25575
      - {{ quote (printf "RCON_PASSWORD=%s" .RconPassword) }}
      {{- end}}
      - MAX_PLAYERS
      - DIFFICULTY
      - MOTD
      - MAX_TICK_TIME
      - GENERATOR_SETTINGS
      - ALLOW_NETHER
      - FORCE_GAMEMODE
      - ENABLE_QUERY
      - PLAYER_IDLE_TIMEOUT
      - SPAWN_MONSTERS
      - OP_PERMISSION_LEVEL
      - PVP
      - LEVEL_TYPE
      - HARDCORE
      - NETWORK_COMPRESSION_THRESHOLD
      - RESOURCE_PACK_SHA1
      - MAX_WORLD_SIZE
      {{- if .Seed }}
      - {{ quote (printf "LEVEL_SEED=%s" .Seed) }}
      {{- end}}
{{- if .EnableRcon }}
networks:
  {{ quote (printf "rcon-%s" .WorldName) }}: {}
{{- end }}
volumes:
  world: {}
  data: {}
  mods: {}
`

	data := &bytes.Buffer{}
	tmpl := template.Must(template.New("").Funcs(template.FuncMap{
		"join": filepath.Join,
		"quote": func(value string) string {
			// Quote the YAML scalar and disable Compose environment interpolation.
			return strconv.Quote(escapeComposeValue(value))
		},
	}).Parse(dockerComposeData))
	if err := tmpl.Execute(data, struct {
		*MinecraftConfig
		RconBindIP string
	}{mcconfig, bindIP}); err != nil {
		return err
	}

	// Publish a complete file without truncating an existing hard-linked file.
	if err := writeServerFile(mcconfig.McRunDir, composeFileName(mcconfig.WorldName), data.Bytes()); err != nil {
		return err
	}

	mcconfig.dockerComposeFile = composePath(mcconfig.McRunDir, mcconfig.WorldName)

	return nil
}

func escapeComposeValue(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

func StartServer(mcconfig *MinecraftConfig) error {
	execCfg := utils.ExecConfig{
		Command: "docker",
		Args: []string{
			"compose",
			"-f",
			mcconfig.dockerComposeFile,
			"up",
			"-d",
		},
		Environment: map[string]string{
			"JAVA_MIN_MEM": mcconfig.MinMemory,
			"JAVA_MAX_MEM": mcconfig.MaxMemory,
		},
	}

	return runComposeUp(execCfg, mcconfig.WorldName)
}

func StartServerFromCompose(worldName string) error {
	if strings.TrimSpace(worldName) == "" {
		return fmt.Errorf("world name is required to start server")
	}

	cfg := NewMinecraftConfig()
	cfg.WorldName = worldName
	composeFile, err := GetComposeFile(cfg)
	if err != nil {
		return err
	}

	execCfg := utils.ExecConfig{
		Command: "docker",
		Args: []string{
			"compose",
			"-f",
			composeFile,
			"up",
			"-d",
		},
	}

	if mcRunDir, err := McRunHomeDir(); err == nil {
		if meta, metaErr := loadServerMetadataInDataDir(mcRunDir, worldName); metaErr == nil {
			if strings.TrimSpace(meta.MinMemory) != "" {
				cfg.MinMemory = meta.MinMemory
			}
			if strings.TrimSpace(meta.MaxMemory) != "" {
				cfg.MaxMemory = meta.MaxMemory
			}
		}
	}

	execCfg.Environment = map[string]string{
		"JAVA_MIN_MEM": cfg.MinMemory,
		"JAVA_MAX_MEM": cfg.MaxMemory,
	}

	if err := validateSavedCompose(composeFile, worldName, execCfg.Environment); err != nil {
		return err
	}
	return runComposeUp(execCfg, worldName)
}

func runComposeUp(cfg utils.ExecConfig, worldName string) error {
	out, err := utils.Exec(cfg)
	if err != nil {
		fmt.Println(out)
		if strings.Contains(out, "port is already allocated") || strings.Contains(out, "address already in use") {
			return ErrPortBind
		}
		return err
	}
	refreshLoaderVersion(worldName)
	return nil
}

func StopServer(dockerComposeFile string) error {
	execCfg := utils.ExecConfig{
		Command: "docker",
		Args: []string{
			"compose",
			"-f",
			dockerComposeFile,
			"down",
		},
	}

	out, err := utils.Exec(execCfg)
	if err != nil {
		fmt.Println(out)
		return err
	}

	return nil
}

func DeleteServerResources(worldName string) error {
	if err := ValidateWorldName(worldName); err != nil {
		return err
	}

	mcRunDir, err := McRunHomeDir()
	if err != nil {
		return err
	}

	rootDir := filepath.Join(mcRunDir, worldName)
	composeFile := composePath(mcRunDir, worldName)
	if err := validateDataPaths(mcRunDir, rootDir, composeFile); err != nil {
		return err
	}

	if utils.FileExists(composeFile) {
		if err := os.Remove(composeFile); err != nil {
			return err
		}
	}

	if utils.FileExists(rootDir) {
		return os.RemoveAll(rootDir)
	}

	return fmt.Errorf("server directory %s does not exist: %w", rootDir, os.ErrNotExist)
}

// GetServerStatus inspects the docker container backing the specified world and
// returns the container state (running, exited, etc.). Missing containers result
// in a "stopped" status.
func GetServerStatus(worldName string) string {
	if strings.TrimSpace(worldName) == "" {
		return "unknown"
	}

	containerName := fmt.Sprintf("%s-minecraft", worldName)
	execCfg := utils.ExecConfig{
		Command: "docker",
		Args:    []string{"inspect", "-f", "{{.State.Status}}", containerName},
	}

	out, err := utils.Exec(execCfg)
	if err != nil {
		if strings.Contains(out, "No such object") {
			return "stopped"
		}
		return "unknown"
	}

	status := strings.TrimSpace(out)
	if status == "" {
		status = "unknown"
	}
	return status
}
