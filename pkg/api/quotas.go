package api

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

func memoryMiB(value string) (int64, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) > 1 {
		n, err := strconv.ParseUint(value[:len(value)-1], 10, 31)
		if err == nil && n > 0 {
			switch value[len(value)-1] {
			case 'M':
				return int64(n), nil
			case 'G':
				return int64(n) * 1024, nil
			}
		}
	}
	return 0, errors.New("memory must be a positive whole number followed by M or G")
}

// All quota decisions run under the same lock as create, start and edit.
// An operator starting someone else's world consumes the owner's quota.
func (s *Server) checkQuota(w http.ResponseWriter, id auth.Identity, cfg *minecraft.MinecraftConfig, creating, starting bool) bool {
	if id.Role == auth.Admin {
		return true
	}
	if !creating {
		meta, err := minecraft.LoadWorldMetadata(cfg.WorldName)
		if err != nil {
			deny(w)
			return false
		}
		if meta.Owner == nil {
			return true
		}
		if !meta.Owner.Matches(id.Principal) {
			owner, ok := s.access.resolve(*meta.Owner)
			if !ok {
				writeError(w, 409, "world owner unavailable")
				return false
			}
			id = owner
		}
		if id.Role == auth.Admin {
			return true
		}
		if cfg.MaxMemory == "" {
			cfg.MaxMemory, cfg.MinMemory = meta.MaxMemory, meta.MinMemory
		}
		if cfg.RootDir == "" {
			home, err := minecraft.McRunHomeDir()
			if err != nil {
				writeError(w, 500, "server directory unavailable")
				return false
			}
			cfg.RootDir = filepath.Join(home, cfg.WorldName)
		}
	}
	q := s.access.policy.For(id.Role).Quotas
	if err := applyQuotas(id.Principal, q, cfg, creating, starting); err != nil {
		writeError(w, 422, err.Error())
		return false
	}
	return true
}

func applyQuotas(owner auth.Principal, q auth.Quotas, cfg *minecraft.MinecraftConfig, creating, starting bool) error {
	heap, err := memoryMiB(cfg.MaxMemory)
	if err != nil {
		return err
	}
	minimum, err := memoryMiB(cfg.MinMemory)
	if err != nil {
		return err
	}
	if minimum > heap {
		return errors.New("minimum memory exceeds maximum memory")
	}
	if q.MaxMemoryMiB > 0 && heap > q.MaxMemoryMiB {
		return fmt.Errorf("world memory limit is %d MiB", q.MaxMemoryMiB)
	}
	worlds, err := minecraft.OwnedServers(owner)
	if err != nil {
		return errors.New("could not verify world quotas")
	}
	if creating && q.MaxOwned > 0 && len(worlds) >= q.MaxOwned {
		return fmt.Errorf("ownership limit is %d worlds", q.MaxOwned)
	}
	active := 0
	total := heap
	remaining := q.MaxStorageMiB << 20
	for _, world := range worlds {
		if world.WorldName == cfg.WorldName {
			continue
		}
		if starting && q.MaxRunning > 0 {
			switch minecraft.GetServerStatus(world.WorldName) {
			case "stopped", "exited", "dead":
			case "unknown":
				return errors.New("could not verify running world count")
			default:
				active++
			}
		}
		if q.MaxTotalMemoryMiB > 0 {
			mem, err := memoryMiB(world.Metadata.MaxMemory)
			if err != nil {
				return errors.New("could not verify total memory")
			}
			total += mem
		}
		if q.MaxStorageMiB > 0 {
			remaining, err = minecraft.RemainingStorage(world.Path, remaining)
			if err != nil {
				return err
			}
		}
	}
	if starting && q.MaxRunning > 0 && active >= q.MaxRunning {
		return fmt.Errorf("running limit is %d worlds", q.MaxRunning)
	}
	if q.MaxTotalMemoryMiB > 0 && total > q.MaxTotalMemoryMiB {
		return fmt.Errorf("combined configured memory limit is %d MiB", q.MaxTotalMemoryMiB)
	}
	if q.MaxStorageMiB > 0 {
		cfg.StorageBudget = &remaining
		if starting && !creating {
			_, err := minecraft.RemainingStorage(cfg.RootDir, remaining)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// A transfer neither starts nor stops servers. Charge the recipient for the
// entire resulting inventory, including running and hidden incoming worlds.
func checkTransferQuotas(owner auth.Principal, q auth.Quotas, worlds []minecraft.ServerInfo, incoming map[string]bool, deltas map[string]int64) error {
	owned := make([]minecraft.ServerInfo, 0)
	remaining := q.MaxStorageMiB << 20
	for _, world := range worlds {
		m := world.Metadata
		if incoming[world.WorldName] || m.Owner != nil && owner.Matches(*m.Owner) {
			owned = append(owned, world)
			remaining -= deltas[world.WorldName]
		}
	}
	if q.MaxOwned > 0 && len(owned) > q.MaxOwned {
		return fmt.Errorf("%w (maximum %d servers)", errQuota, q.MaxOwned)
	}
	var total int64
	active := 0
	for _, world := range owned {
		m := world.Metadata
		if incoming[world.WorldName] || q.MaxTotalMemoryMiB > 0 {
			heap, err := memoryMiB(m.MaxMemory)
			if err != nil {
				return fmt.Errorf("%w (memory)", errQuota)
			}
			if incoming[world.WorldName] && m.MinMemory != "" {
				minimum, err := memoryMiB(m.MinMemory)
				if err != nil || minimum > heap {
					return fmt.Errorf("%w (memory)", errQuota)
				}
			}
			if incoming[world.WorldName] && q.MaxMemoryMiB > 0 && heap > q.MaxMemoryMiB {
				return fmt.Errorf("%w (maximum %d MiB per server)", errQuota, q.MaxMemoryMiB)
			}
			total += heap
			if q.MaxTotalMemoryMiB > 0 && total > q.MaxTotalMemoryMiB {
				return fmt.Errorf("%w (maximum %d MiB combined)", errQuota, q.MaxTotalMemoryMiB)
			}
		}
		if q.MaxRunning > 0 {
			switch minecraft.GetServerStatus(world.WorldName) {
			case "stopped", "exited", "dead":
			case "unknown":
				return fmt.Errorf("%w (running status)", errQuota)
			default:
				active++
			}
			if active > q.MaxRunning {
				return fmt.Errorf("%w (maximum %d running)", errQuota, q.MaxRunning)
			}
		}
		if q.MaxStorageMiB > 0 {
			var err error
			remaining, err = minecraft.RemainingStorage(world.Path, remaining)
			if err != nil {
				return fmt.Errorf("%w (storage)", errQuota)
			}
		}
	}
	return nil
}
