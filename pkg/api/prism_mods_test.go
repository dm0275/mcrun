package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestEditBundledPrismMods(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	cfg := minecraft.NewMinecraftForgeConfig()
	cfg.WorldName = "prism-test"
	cfg.PrismForgeVersion = "47.4.28"
	oculus := "oculus-mc1.20.1-1.8.0.jar"
	cfg.ImportedMods = []string{oculus, "keep.jar"}
	if err := minecraft.SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	writePrismTestFile(t, filepath.Join(cfg.ModsDir, oculus), "oculus", 0o644)
	writePrismTestFile(t, filepath.Join(cfg.ModsDir, "keep.jar"), "keep", 0o644)
	writePrismTestFile(t, filepath.Join(cfg.ModsDir, "manual.jar"), "manual", 0o644)
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}

	server := NewServer("127.0.0.1", 0)
	update := func(body string, status int) []byte {
		t.Helper()
		res := prismTestRequest(server, http.MethodPatch, "/servers/prism-test", "application/json", []byte(body))
		if res.Code != status {
			t.Fatalf("update: %d %s", res.Code, res.Body)
		}
		return res.Body.Bytes()
	}
	checkFile := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q, %v; want %q", path, got, err, want)
		}
	}
	checkDisabled := func(want []string) {
		t.Helper()
		meta, err := minecraft.LoadWorldMetadata(cfg.WorldName)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(meta.ImportedMods, cfg.ImportedMods) || !slices.Equal(meta.DisabledPrismMods, want) {
			t.Fatalf("unexpected bundled mod state: %v, disabled %v", meta.ImportedMods, meta.DisabledPrismMods)
		}
	}

	active := filepath.Join(cfg.ModsDir, oculus)
	disabled := filepath.Join(cfg.RootDir, ".prism-disabled-mods", oculus)
	update(`{"disabledPrismMods":["manual.jar"]}`, http.StatusBadRequest)
	checkFile(filepath.Join(cfg.ModsDir, "manual.jar"), "manual")

	disableOculus := `{"disabledPrismMods":["` + oculus + `"]}`
	compose := filepath.Join(cfg.McRunDir, "docker-compose-prism-test.yaml")
	if err := os.Mkdir(compose, 0o755); err != nil {
		t.Fatal(err)
	}
	update(disableOculus, http.StatusInternalServerError)
	checkFile(active, "oculus")
	checkDisabled(nil)
	if err := os.Remove(compose); err != nil {
		t.Fatal(err)
	}

	var result struct {
		Metadata minecraft.ServerMetadata
	}
	if err := json.Unmarshal(update(disableOculus, http.StatusOK), &result); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Metadata.DisabledPrismMods, []string{oculus}) {
		t.Fatalf("unexpected update response: %+v", result.Metadata)
	}
	if _, err := os.Stat(active); !os.IsNotExist(err) {
		t.Fatalf("disabled JAR is still active: %v", err)
	}
	checkFile(disabled, "oculus")
	checkFile(filepath.Join(cfg.ModsDir, "keep.jar"), "keep")
	update(`{"maxMemory":"4G"}`, http.StatusOK)
	checkDisabled([]string{oculus})
	update(disableOculus, http.StatusOK)

	writePrismTestFile(t, active, "local replacement", 0o644)
	update(disableOculus, http.StatusConflict)
	checkFile(active, "local replacement")
	checkFile(disabled, "oculus")
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
	update(`{"disabledPrismMods":[]}`, http.StatusOK)
	checkFile(active, "oculus")
	checkDisabled(nil)
	if _, err := os.Stat(disabled); !os.IsNotExist(err) {
		t.Fatalf("restored JAR is still in the disabled folder: %v", err)
	}
}
