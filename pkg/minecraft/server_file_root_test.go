//go:build go1.25

package minecraft

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServerFileUsesOpenedParent(t *testing.T) {
	dir := t.TempDir()
	tree, err := openFileTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := replaceServerFile(tree, metadataFileName, []byte("saved")); err != nil {
		t.Fatal(err)
	}
	if readTestFile(t, filepath.Join(moved, metadataFileName)) != "saved" {
		t.Fatal("missing update in opened parent")
	}
	assertAbsent(t, filepath.Join(dir, metadataFileName))
	assertNoStaging(t, moved, ".mcrun-config-")
	assertNoStaging(t, dir, ".mcrun-config-")
}
