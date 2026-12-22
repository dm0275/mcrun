package minecraft

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ServerInfo describes minimal metadata for a provisioned server directory.
type ServerInfo struct {
	WorldName  string          `json:"worldName"`
	Path       string          `json:"path,omitempty"`
	HasCompose bool            `json:"hasCompose"`
	Status     string          `json:"status"`
	GamePort   int             `json:"gamePort,omitempty"`
	Metadata   *ServerMetadata `json:"metadata,omitempty"`
}

// ListServers lists provisioned worlds, excluding names in .mcrunignore.
func ListServers() ([]ServerInfo, error) {
	return listServers(true)
}

func listServers(includeStatus bool) ([]ServerInfo, error) {
	return readInventory(includeStatus, false)
}

func readInventory(includeStatus, requireOwnership bool) ([]ServerInfo, error) {
	mcRunDir, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(mcRunDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ServerInfo{}, nil
		}
		return nil, err
	}

	// Port allocation uses the same inventory without the visibility filter.
	var ignored map[string]bool
	if includeStatus {
		ignored, err = ignoredWorlds(mcRunDir)
		if err != nil {
			return nil, err
		}
	}
	servers := make([]ServerInfo, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		if ValidateWorldName(name) != nil || ignored[name] {
			continue
		}

		info := ServerInfo{
			WorldName: name,
			Path:      filepath.Join(mcRunDir, name),
		}

		composeFile := composePath(mcRunDir, name)
		if validateDataPaths(mcRunDir, composeFile) == nil {
			if file, err := os.Stat(composeFile); err == nil {
				info.HasCompose = file.Mode().IsRegular()
			}
		}
		if meta, err := loadServerMetadataInDataDir(mcRunDir, name); err == nil && meta.WorldName == name {
			if owner := meta.Owner; requireOwnership && owner != nil && (owner.Issuer == "" || owner.Subject == "") {
				return nil, errors.New("incomplete world ownership")
			}
			info.Metadata = meta
		} else if requireOwnership {
			// Plain directories are not worlds. A saved world with missing,
			// unreadable or inconsistent metadata cannot safely be attributed.
			if info.HasCompose || !errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("cannot establish world ownership")
			}
		}
		if info.Metadata == nil && !info.HasCompose {
			continue
		}
		if includeStatus {
			info.Status = GetServerStatus(name)
			if info.HasCompose {
				if ports := savedComposePorts(composeFile, name, 25565); len(ports) > 0 {
					info.GamePort = ports[0]
				}
			}
		}

		servers = append(servers, info)
	}

	sort.Slice(servers, func(i, j int) bool {
		return servers[i].WorldName < servers[j].WorldName
	})

	return servers, nil
}

func ignoredWorlds(dataDir string) (map[string]bool, error) {
	file := filepath.Join(dataDir, ".mcrunignore")
	if err := validateDataPaths(dataDir, file); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ignored := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name != "" && !strings.HasPrefix(name, "#") {
			ignored[name] = true
		}
	}
	return ignored, nil
}

// AccountInventory returns visible worlds without Docker status or port lookups.
// Account pages use OwnedServers separately for quotas, which include hidden worlds.
func AccountInventory() ([]ServerInfo, error) {
	dir, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	ignored, err := ignoredWorlds(dir)
	if err != nil {
		return nil, err
	}
	worlds, err := listServers(false)
	if err != nil {
		return nil, err
	}
	visible := worlds[:0]
	for _, w := range worlds {
		if !ignored[w.WorldName] && w.Metadata != nil {
			visible = append(visible, w)
		}
	}
	return visible, nil
}

// AccessInventory includes hidden worlds so deletion cannot orphan their grants.
// A missing or inconsistent ownership record blocks the operation.
func AccessInventory() ([]ServerInfo, map[string]bool, error) {
	dir, err := McRunHomeDir()
	if err != nil {
		return nil, nil, err
	}
	ignored, err := ignoredWorlds(dir)
	if err != nil {
		return nil, nil, err
	}
	worlds, err := readInventory(false, true)
	if err != nil {
		return nil, nil, err
	}
	for _, w := range worlds {
		for _, member := range w.Metadata.Assigned {
			if member.Issuer == "" || member.Subject == "" {
				return nil, nil, errors.New("incomplete world assignment")
			}
		}
	}
	return worlds, ignored, nil
}
