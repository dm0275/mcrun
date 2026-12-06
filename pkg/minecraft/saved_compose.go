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
