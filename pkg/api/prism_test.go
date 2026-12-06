package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/pkg/mods"
)

func TestPrismImportCreatesAndPreservesServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("CURSEFORGE_API_KEY", "")
	bin := t.TempDir()
	docker := "#!/bin/sh\nif [ \"$1\" = inspect ]; then exit 1; fi\n" +
		"printf '%s\\n' \"$*\" >> \"$MCRUN_TEST_DOCKER_CALLS\"\n"
	writePrismTestFile(t, filepath.Join(bin, "docker"), docker, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dockerCalls := filepath.Join(t.TempDir(), "docker-calls")
	t.Setenv("MCRUN_TEST_DOCKER_CALLS", dockerCalls)
	server := NewServer("127.0.0.1", 0)

	post := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return prismTestRequest(server, method, path, "application/json", []byte(body))
	}
	archive := makePrismTestZIP(t, map[string]string{
		"Test Pack/mmc-pack.json":                   prismTestProfile("47.4.10"),
		"Test Pack/minecraft/mods/a.jar":            "selected",
		"Test Pack/minecraft/mods/b.jar":            "deselected",
		"Test Pack/minecraft/mods/c.jar.disabled":   "disabled",
		"Test Pack/minecraft/config/example.toml":   "config",
		"Test Pack/minecraft/defaultconfigs/a.toml": "defaults",
		"Test Pack/minecraft/kubejs/server/a.js":    "script",
		"Test Pack/minecraft/saves/local/level.dat": "save",
	})
	preview := prismTestRequest(server, http.MethodPost, "/imports/prism", "application/zip", archive)
	if preview.Code != http.StatusCreated {
		t.Fatalf("preview: %d %s", preview.Code, preview.Body)
	}
	var pack struct {
		ID                string
		Mods              []string
		ForgeVersion      string
		ImageForgeVersion string
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &pack); err != nil || strings.Join(pack.Mods, ",") != "a.jar,b.jar" {
		t.Fatalf("unexpected preview: %s", preview.Body)
	}
	if pack.ForgeVersion != "47.4.10" || pack.ImageForgeVersion != "47.3.6" {
		t.Fatalf("expected both Forge versions in preview: %s", preview.Body)
	}

	writePrismTestFile(t, filepath.Join(home, "existing", "world", "level.dat"), "existing world", 0o644)
	create := func(world, selected string) *httptest.ResponseRecorder {
		return post(http.MethodPost, "/servers", `{"worldName":"`+world+
			`","prismImportId":"`+pack.ID+`","prismMods":`+selected+`}`)
	}
	if result := create("existing", `["a.jar"]`); result.Code != http.StatusConflict {
		t.Fatalf("overwriting existing server: %d %s", result.Code, result.Body)
	}
	if result := create("prism-test", `["missing.jar"]`); result.Code != http.StatusBadRequest {
		t.Fatalf("unknown selection: %d %s", result.Code, result.Body)
	}
	if result := create("prism-test", `["a.jar"]`); result.Code != http.StatusCreated || !strings.Contains(result.Body.String(), "starting") {
		t.Fatalf("create: %d %s", result.Code, result.Body)
	}
	if result := create("other", `["a.jar"]`); result.Code != http.StatusNotFound {
		t.Fatalf("reused import: %d %s", result.Code, result.Body)
	}
	if result := post(http.MethodPost, "/servers", `{"worldName":"prism-test","type":"forge"}`); result.Code != http.StatusConflict {
		t.Fatalf("ordinary create overwrote a Prism server: %d %s", result.Code, result.Body)
	}

	root := filepath.Join(home, "prism-test")
	for name, content := range map[string]string{
		"mods/a.jar":            "selected",
		"config/example.toml":   "config",
		"defaultconfigs/a.toml": "defaults",
		"kubejs/server/a.js":    "script",
	} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(data) != content {
			t.Fatalf("%s: got %q, err %v", name, data, err)
		}
	}
	for _, name := range []string{"mods/b.jar", "mods/c.jar.disabled", "saves", "world/level.dat"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected imported file %s: %v", name, err)
		}
	}

	meta, err := minecraft.LoadServerMetadata(root)
	if err != nil || len(meta.ImportedMods) != 1 || meta.ImportedMods[0] != "a.jar" || meta.PrismForgeVersion != "47.4.10" {
		t.Fatalf("unexpected metadata: %+v, %v", meta, err)
	}
	writePrismTestFile(t, filepath.Join(root, "mods", "manual.jar"), "manual", 0o644)
	writePrismTestFile(t, filepath.Join(root, "mods", "managed.jar"), "managed", 0o644)
	meta.Mods = []mods.Spec{{
		Source:     mods.SourceCurseForge,
		FileName:   "managed.jar",
		CurseForge: &mods.CurseForgeSpec{ProjectID: 1},
	}}
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writePrismTestFile(t, filepath.Join(root, "metadata.json"), string(data), 0o644)

	result := post(http.MethodPatch, "/servers/prism-test", `{"maxMemory":"6G","mods":[]}`)
	if result.Code != http.StatusOK {
		t.Fatalf("update: %d %s", result.Code, result.Body)
	}
	for _, name := range []string{"a.jar", "manual.jar"} {
		if _, err := os.Stat(filepath.Join(root, "mods", name)); err != nil {
			t.Fatalf("update removed %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "mods", "managed.jar")); !os.IsNotExist(err) {
		t.Fatalf("managed JAR was not removed: %v", err)
	}
	compose, err := os.ReadFile(filepath.Join(home, "docker-compose-prism-test.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"forge-1.20.1", ":/opt/minecraft/config", ":/opt/minecraft/defaultconfigs", ":/opt/minecraft/kubejs", "JAVA_MAX_MEM=6G"} {
		if !strings.Contains(string(compose), want) {
			t.Fatalf("missing %s in regenerated Compose:\n%s", want, compose)
		}
	}
	calls, err := os.ReadFile(dockerCalls)
	if err != nil || !strings.Contains(string(calls), "docker-compose-prism-test.yaml up -d") {
		t.Fatalf("Docker calls: %s (%v)", calls, err)
	}
}

func TestPrismUploadRejectsInvalidArchives(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	server := NewServer("127.0.0.1", 0)
	profile := prismTestProfile("47.3.6")
	for _, test := range []struct {
		name    string
		profile string
		extra   string
		status  int
		message string
	}{
		{"escaping path", profile, ".minecraft/config/../../outside", http.StatusBadRequest, "invalid ZIP path"},
		{"duplicate JAR", profile, ".minecraft/mods/A.jar", http.StatusBadRequest, "duplicate Prism file"},
		{"Minecraft version", strings.Replace(profile, "1.20.1", "1.20.4", 1), "", http.StatusUnprocessableEntity, "Minecraft 1.20.4"},
		{"loader", strings.Replace(profile, "net.minecraftforge", "net.fabricmc.fabric-loader", 1), "", http.StatusUnprocessableEntity, "must declare Minecraft and Forge"},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{
				"mmc-pack.json":         test.profile,
				".minecraft/mods/a.jar": "mod",
			}
			if test.extra != "" {
				files[test.extra] = "extra"
			}
			archive := makePrismTestZIP(t, files)
			result := prismTestRequest(server, http.MethodPost, "/imports/prism", "application/zip", archive)
			if result.Code != test.status || !strings.Contains(result.Body.String(), test.message) {
				t.Fatalf("preview: %d %s", result.Code, result.Body)
			}
		})
	}
}

func prismTestRequest(server *Server, method, path, contentType string, payload []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", contentType)
	result := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(result, req)
	return result
}

func prismTestProfile(forge string) string {
	return `{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.20.1"},{"uid":"net.minecraftforge","version":"` +
		forge + `"}]}`
}

func makePrismTestZIP(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for name, content := range files {
		file, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func writePrismTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
