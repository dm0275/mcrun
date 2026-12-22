package minecraft

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
)

type AccessChange struct {
	Before   *ServerMetadata
	Owner    *auth.Principal
	Assigned []auth.Principal
}

var ErrAccessRollback = errors.New("could not restore all world access records")

// Preserve unrelated settings, including metadata keys added by newer builds.
func (change AccessChange) encode(original []byte) ([]byte, error) {
	var current ServerMetadata
	before := change.Before
	if json.Unmarshal(original, &current) != nil || current.WorldName != before.WorldName ||
		!current.UpdatedAt.Equal(before.UpdatedAt) || !slices.Equal(current.Assigned, before.Assigned) ||
		(current.Owner == nil) != (before.Owner == nil) || current.Owner != nil && *current.Owner != *before.Owner {
		return nil, errors.New("world access changed")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(original, &fields); err != nil {
		return nil, err
	}
	for key := range fields {
		if strings.EqualFold(key, "owner") || strings.EqualFold(key, "assigned") || strings.EqualFold(key, "updatedAt") {
			delete(fields, key)
		}
	}
	if change.Owner != nil {
		fields["owner"], _ = json.Marshal(change.Owner)
	}
	if len(change.Assigned) > 0 {
		fields["assigned"], _ = json.Marshal(change.Assigned)
	}
	fields["updatedAt"], _ = json.Marshal(time.Now().UTC())
	return json.MarshalIndent(fields, "", "  ")
}

// ApplyAccessChanges requires the provisioning lock. Prepare every edit and
// check quotas against the final metadata sizes before publishing any file.
// Keep the original bytes for rollback, including if credential removal fails.
func ApplyAccessChanges(changes []AccessChange, validate func(map[string]int64) error, finish func() error) error {
	type edit struct {
		dir           *fileTree
		before, after []byte
	}
	home, err := McRunHomeDir()
	if err != nil {
		return err
	}
	root, err := openFileTree(home)
	if err != nil {
		return err
	}
	defer root.Close()
	files := make([]edit, 0, len(changes))
	deltas := make(map[string]int64, len(changes))
	for _, change := range changes {
		name := change.Before.WorldName
		if err := ValidateWorldName(name); err != nil {
			return err
		}
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			return ErrOutsideDataDir
		}
		dir, err := root.OpenRoot(name)
		if err != nil {
			return err
		}
		defer dir.Close()
		original, err := readServerFileAt(dir, metadataFileName)
		if err != nil {
			return err
		}
		next, err := change.encode(original)
		if err != nil {
			return err
		}
		deltas[name] = int64(len(next)) - int64(len(original))
		files = append(files, edit{dir, original, next})
	}
	if validate != nil {
		if err := validate(deltas); err != nil {
			return err
		}
	}
	written := 0
	for _, file := range files {
		data, readErr := readServerFileAt(file.dir, metadataFileName)
		if readErr != nil || !bytes.Equal(data, file.before) {
			err = errors.New("world metadata changed")
			break
		}
		err = replaceServerFile(file.dir, metadataFileName, file.after)
		if err != nil {
			break
		}
		written++
	}
	if err == nil && finish != nil {
		err = finish()
	}
	if err != nil {
		for _, file := range files[:written] {
			if restoreErr := replaceServerFile(file.dir, metadataFileName, file.before); restoreErr != nil {
				err = errors.Join(err, ErrAccessRollback, restoreErr)
			}
		}
	}
	return err
}
