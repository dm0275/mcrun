package minecraft

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testArchive(t *testing.T, extra string, mode os.FileMode) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	add := func(name, contents string, mode os.FileMode) {
		t.Helper()
		header := &zip.FileHeader{Name: name}
		header.SetMode(mode)
		entry, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, contents); err != nil {
			t.Fatal(err)
		}
	}
	add("mmc-pack.json", `{"components":[{"uid":"net.minecraft","version":"1.20.1"},{"uid":"net.minecraftforge","version":"47.3.6"}]}`, 0o644)
	add(".minecraft/mods/test.jar", "mod", 0o644)
	add(".minecraft/config/empty/", "", os.ModeDir|0o755)
	add(".minecraft/config/nested/options.txt", "settings", 0o644)
	if extra != "" {
		add(extra, "extra", mode)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestArchiveImportersRejectInvalidMembers(t *testing.T) {
	cfg := provisionTestWorld(t)
	compose := readTestFile(t, cfg.dockerComposeFile)
	metadata := filepath.Join(cfg.RootDir, metadataFileName)
	before := readTestFile(t, metadata)
	outside := filepath.Join(t.TempDir(), "outside")
	for _, tc := range []struct {
		name, member string
		mode         os.FileMode
	}{
		{"absolute", outside, 0o644},
		{"parent", "../outside", 0o644},
		{"backslash", `config\other`, 0o644},
		{"drive", "C:/other", 0o644},
		{"control", "config/line\nbreak", 0o644},
		{"symlink", ".minecraft/config/link", os.ModeSymlink | 0o777},
		{"special", ".minecraft/config/pipe", os.ModeNamedPipe | 0o644},
		{"duplicate", ".minecraft/mods/TEST.jar", 0o644},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := testArchive(t, tc.member, tc.mode)
			size := int64(len(data))
			if _, err := ReadPrismArchive(bytes.NewReader(data), size); err == nil {
				t.Fatal("Prism accepted invalid member")
			}
			_, err := AddServerMount(cfg.WorldName, "new/pack", bytes.NewReader(data), size)
			if !errors.Is(err, ErrInvalidMountArchive) {
				t.Fatalf("mount error = %v", err)
			}
			assertAbsent(t, outside, filepath.Join(cfg.RootDir, "new"))
			assertNoStaging(t, cfg.RootDir, ".mount-")
			if readTestFile(t, cfg.dockerComposeFile) != compose || readTestFile(t, metadata) != before {
				t.Fatal("failed extraction changed server configuration")
			}
		})
	}
}

func TestArchiveImporterDestinations(t *testing.T) {
	data := testArchive(t, "", 0)
	size := int64(len(data))
	pack, err := ReadPrismArchive(bytes.NewReader(data), size)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, config string
		extract      func(string) error
	}{
		{"Prism", "config", func(root string) error { return pack.Extract(root, pack.Mods, "config") }},
		{"mount", ".minecraft/config", func(root string) error { return extractMountArchive(root, bytes.NewReader(data), size) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := tc.extract(root); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, tc.config)
			if info, err := os.Stat(filepath.Join(config, "empty")); err != nil || !info.IsDir() {
				t.Fatalf("missing empty directory: %v", err)
			}
			if readTestFile(t, filepath.Join(config, "nested", "options.txt")) != "settings" {
				t.Fatal("incorrect nested contents")
			}
			root, outside := t.TempDir(), t.TempDir()
			link := filepath.Join(root, tc.config)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			if err := tc.extract(root); err == nil {
				t.Fatal("accepted a linked destination outside staging")
			}
			assertAbsent(t, filepath.Join(outside, "empty"), filepath.Join(outside, "nested"))
		})
	}
}

func assertNoStaging(t *testing.T, root, prefix string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			t.Errorf("unexpected staging directory %s", entry.Name())
		}
	}
}
