package minecraft

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
)

func TestAccessRollbackOnFailedRemoval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	owner := auth.Principal{Issuer: "local", Subject: "owner"}
	var changes []AccessChange
	originals := map[string]string{}
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(home, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "metadata.json")
		originals[path] = `{"worldName":"` + name + `","custom":"preserve"}`
		if err := os.WriteFile(path, []byte(originals[path]), 0600); err != nil {
			t.Fatal(err)
		}
		changes = append(changes, AccessChange{Before: &ServerMetadata{WorldName: name}, Owner: &owner})
	}
	failure := errors.New("cannot remove account")
	err := ApplyAccessChanges(changes, nil, func() error {
		for _, name := range []string{"one", "two"} {
			m, err := LoadWorldMetadata(name)
			if err != nil || m.Owner == nil || !owner.Matches(*m.Owner) {
				t.Fatal("account removal before ownership updates")
			}
		}
		return failure
	})
	if err != failure {
		t.Fatal(err)
	}
	for path, want := range originals {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatal("rollback failed", err)
		}
	}
}
