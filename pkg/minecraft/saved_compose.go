package minecraft

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func validateSavedCompose(filename, worldName string, environment map[string]string) error {
	cmd := exec.Command("docker", "compose", "-f", filename, "config", "--no-env-resolution", "--format", "json")
	cmd.Env = os.Environ()
	for key, value := range environment {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("read saved Compose configuration: %w", err)
	}
	return validateResolvedCompose(data, filepath.Dir(filename), worldName)
}

func validateResolvedCompose(data []byte, dataDir, worldName string) error {
	var project struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal(data, &project); err != nil {
		return fmt.Errorf("decode saved Compose configuration: %w", err)
	}
	if len(project.Services) != 1 || project.Services[worldName] == nil {
		return fmt.Errorf("%w: expected a single service named %q", ErrUnsafeCompose, worldName)
	}

	var service struct {
		Environment map[string]*string `json:"environment"`
		Ports       []struct {
			Target int    `json:"target"`
			HostIP string `json:"host_ip"`
		} `json:"ports"`
		Image         string          `json:"image"`
		Build         json.RawMessage `json:"build"`
		Privileged    bool            `json:"privileged"`
		VolumesFrom   []string        `json:"volumes_from"`
		Devices       json.RawMessage `json:"devices"`
		DeviceRules   []string        `json:"device_cgroup_rules"`
		ContainerName string          `json:"container_name"`
		Volumes       []struct {
			Type   string `json:"type"`
			Source string `json:"source"`
		} `json:"volumes"`
	}
	if err := json.Unmarshal(project.Services[worldName], &service); err != nil {
		return fmt.Errorf("decode saved Compose service: %w", err)
	}
	if len(service.Build) != 0 || service.Privileged || len(service.VolumesFrom) != 0 ||
		len(service.Devices) != 0 || len(service.DeviceRules) != 0 ||
		service.ContainerName != worldName+"-minecraft" {
		return fmt.Errorf("%w: expected a standard mcrun Minecraft container", ErrUnsafeCompose)
	}
	// Reject saved legacy publications before Compose can expose them again.
	enabled := service.Environment["ENABLE_RCON"]
	hasRcon := enabled != nil && strings.EqualFold(*enabled, "true")
	for _, port := range service.Ports {
		if port.Target != 25575 {
			continue
		}
		hasRcon = true
		bindIP, err := rconBindIP()
		if err != nil || port.HostIP != bindIP {
			return fmt.Errorf("%w: save the server settings again to restrict RCON access", ErrUnsafeCompose)
		}
	}
	if hasRcon {
		password := service.Environment["RCON_PASSWORD"]
		if password == nil || !UsableRconPassword(*password) {
			return fmt.Errorf("%w: save the server settings again to rotate the RCON password", ErrUnsafeCompose)
		}
	}
	repository, tag, _ := strings.Cut(service.Image, ":")
	if err := validateImage(repository, tag); err != nil {
		return fmt.Errorf("%w: %v", ErrUnsafeCompose, err)
	}
	for _, volume := range service.Volumes {
		if volume.Type != "bind" || !filepath.IsAbs(volume.Source) {
			return fmt.Errorf("%w: Minecraft storage must use bind mounts under MCRUN_DIR", ErrUnsafeCompose)
		}
		// Compose may re-escape literal dollar signs when printing its model.
		source := strings.ReplaceAll(volume.Source, "$$", "$")
		if err := validateDataPaths(dataDir, source); err != nil {
			return fmt.Errorf("%w: %w", ErrUnsafeCompose, err)
		}
	}
	return nil
}
