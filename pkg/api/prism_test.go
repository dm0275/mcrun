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
	t.Setenv("MCRUN_PRISM_MAX_UPLOAD_MIB", "")
	t.Setenv("TMPDIR", t.TempDir())
	bin := t.TempDir()
	docker := `#!/bin/sh
if [ "$1" = inspect ]; then
    case "$3:$6" in
      image:dm0275/minecraft-server:forge-1.20.1) version=47.4.28 ;;
      container:prism-test-minecraft) version=47.4.29 ;;
      *) exit 1 ;;
    esac
    printf 'MC_SERVER_TYPE=forge\nMC_VERSION=1.20.1\nFORGE_VERSION=%s\n' "$version"
    exit 0
fi
printf '%s\n' "$*" >> "$MCRUN_TEST_DOCKER_CALLS"
`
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
		"Test Pack/mmc-pack.json":                             prismTestProfile("47.4.10"),
		"Test Pack/minecraft/mods/a.jar":                      "selected",
		"Test Pack/minecraft/mods/b.jar":                      "deselected",
		"Test Pack/minecraft/mods/c.jar.disabled":             "disabled",
		"Test Pack/minecraft/config/example.toml":             "config",
		"Test Pack/minecraft/defaultconfigs/a.toml":           "defaults",
		"Test Pack/minecraft/kubejs/server/a.js":              "script",
		"Test Pack/minecraft/tacz/test.zip":                   "pack",
		"Test Pack/minecraft/limitless_vehicle/test.zip":      "vehicle",
		"Test Pack/minecraft/customnpcs/pack.mcmeta":          "npc",
		"Test Pack/minecraft/journeymap/server/global.config": "server settings",
		"Test Pack/minecraft/journeymap/data/tile.png":        "client tile",
		"Test Pack/minecraft/saves/local/level.dat":           "save",
		"Test Pack/minecraft/screenshots/game.png":            "screenshot",
		"Test Pack/minecraft/options.txt":                     "client options",
		"Test Pack/minecraft/empty/":                          "",
		"Test Pack/minecraft/example-pack/server/data.txt":    "custom server files",
		"Test Pack/minecraft/example-pack/client/data.txt":    "sibling files",
		"Test Pack/minecraft/example-pack/server/empty/":      "",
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
		MountDirs         []string
		DefaultMountDirs  []string
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &pack); err != nil || strings.Join(pack.Mods, ",") != "a.jar,b.jar" {
		t.Fatalf("unexpected preview: %s", preview.Body)
	}
	if pack.ForgeVersion != "47.4.10" || pack.ImageForgeVersion != "47.4.28" {
		t.Fatalf("expected both Forge versions in preview: %s", preview.Body)
	}
	if strings.Join(pack.MountDirs, ",") != "config,customnpcs,defaultconfigs,empty,example-pack,journeymap,kubejs,limitless_vehicle,tacz" ||
		strings.Join(pack.DefaultMountDirs, ",") != "config,defaultconfigs,kubejs" {
		t.Fatalf("unexpected folder choices: %s", preview.Body)
	}

	writePrismTestFile(t, filepath.Join(home, "existing", "world", "level.dat"), "existing world", 0o644)
	writePrismTestFile(t, filepath.Join(home, "existing", "metadata.json"), `{"worldName":"existing","port":"25565","enableRcon":true,"rconPort":"25575"}`, 0o644)
	create := func(world string, selectedMods, selectedFolders []string) *httptest.ResponseRecorder {
		enableRcon := true
		body, err := json.Marshal(CreateServerRequest{
			WorldName:      world,
			PrismImportID:  pack.ID,
			PrismMods:      selectedMods,
			PrismMountDirs: selectedFolders,
			EnableRcon:     &enableRcon,
		})
		if err != nil {
			t.Fatal(err)
		}
		return post(http.MethodPost, "/servers", string(body))
	}
	aJar := []string{"a.jar"}
	if result := create("existing", aJar, nil); result.Code != http.StatusConflict {
		t.Fatalf("overwriting existing server: %d %s", result.Code, result.Body)
	}
	if result := create("prism-test", []string{"missing.jar"}, nil); result.Code != http.StatusBadRequest {
		t.Fatalf("unknown selection: %d %s", result.Code, result.Body)
	}
	if result := create("prism-test", aJar, []string{"screenshots"}); result.Code != http.StatusBadRequest {
		t.Fatalf("unknown folder selection: %d %s", result.Code, result.Body)
	}
	if result := create("prism-test", aJar, []string{"journeymap/server"}); result.Code != http.StatusBadRequest {
		t.Fatalf("nested folder selection: %d %s", result.Code, result.Body)
	}
	folders := []string{"config", "defaultconfigs", "empty", "example-pack", "journeymap", "kubejs", "tacz"}
	if result := create("prism-test", aJar, folders); result.Code != http.StatusCreated || !strings.Contains(result.Body.String(), "starting") {
		t.Fatalf("create: %d %s", result.Code, result.Body)
	}
	if result := create("other", aJar, nil); result.Code != http.StatusNotFound {
		t.Fatalf("reused import: %d %s", result.Code, result.Body)
	}
	if result := post(http.MethodPost, "/servers", `{"worldName":"prism-test","type":"forge"}`); result.Code != http.StatusConflict {
		t.Fatalf("ordinary create overwrote a Prism server: %d %s", result.Code, result.Body)
	}

	root := filepath.Join(home, "prism-test")
	for name, content := range map[string]string{
		"mods/a.jar":                      "selected",
		"config/example.toml":             "config",
		"defaultconfigs/a.toml":           "defaults",
		"kubejs/server/a.js":              "script",
		"tacz/test.zip":                   "pack",
		"journeymap/server/global.config": "server settings",
		"journeymap/data/tile.png":        "client tile",
		"example-pack/server/data.txt":    "custom server files",
		"example-pack/client/data.txt":    "sibling files",
	} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(data) != content {
			t.Fatalf("%s: got %q, err %v", name, data, err)
		}
	}
	for _, dir := range []string{"empty", "example-pack/server/empty"} {
		info, err := os.Stat(filepath.Join(root, dir))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected empty directory %s: %v", dir, err)
		}
	}
	for _, name := range []string{"mods/b.jar", "mods/c.jar.disabled", "saves", "screenshots", "options.txt", "world/level.dat", "limitless_vehicle", "customnpcs"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected imported file %s: %v", name, err)
		}
	}

	meta, err := minecraft.LoadServerMetadata(root)
	if err != nil || len(meta.ImportedMods) != 1 || meta.ImportedMods[0] != "a.jar" || meta.PrismForgeVersion != "47.4.10" || meta.LoaderVersion != "47.4.29" {
		t.Fatalf("unexpected metadata: %+v, %v", meta, err)
	}
	if meta.Port != "25566" || meta.RconPort != "25576" {
		t.Fatalf("expected automatic ports to skip existing world, got game %s and RCON %s", meta.Port, meta.RconPort)
	}
	if strings.Join(meta.MountDirs, ",") != strings.Join(folders, ",") {
		t.Fatalf("unexpected mounts in metadata: %v", meta.MountDirs)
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
	for _, want := range []string{"forge-1.20.1", "/opt/minecraft/config", "/opt/minecraft/defaultconfigs", "/opt/minecraft/kubejs", "/opt/minecraft/journeymap", "/opt/minecraft/tacz", "JAVA_MAX_MEM=6G"} {
		if !strings.Contains(string(compose), want) {
			t.Fatalf("missing %s in regenerated Compose:\n%s", want, compose)
		}
	}
	if strings.Contains(string(compose), "/opt/minecraft/journeymap/server") {
		t.Fatalf("nested directory was mounted separately:\n%s", compose)
	}
	calls, err := os.ReadFile(dockerCalls)
	if err != nil || !strings.Contains(string(calls), "docker-compose-prism-test.yaml up -d") {
		t.Fatalf("Docker calls: %s (%v)", calls, err)
	}

	preview = prismTestRequest(server, http.MethodPost, "/imports/prism", "application/zip", archive)
	if preview.Code != http.StatusCreated {
		t.Fatalf("second preview: %d %s", preview.Code, preview.Body)
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &pack); err != nil {
		t.Fatal(err)
	}
	if result := create("prism-no-folders", aJar, []string{}); result.Code != http.StatusCreated {
		t.Fatalf("empty folder selection: %d %s", result.Code, result.Body)
	}
	noFolders := filepath.Join(home, "prism-no-folders")
	for _, dir := range pack.DefaultMountDirs {
		if _, err := os.Stat(filepath.Join(noFolders, dir)); !os.IsNotExist(err) {
			t.Fatalf("default folder %s was copied despite an empty selection: %v", dir, err)
		}
	}
}

func TestPrismImportSelectsOneWorld(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("MCRUN_PRISM_MAX_UPLOAD_MIB", "")
	bin := t.TempDir()
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
case "$1" in
  inspect) exit 1 ;;
  compose) test -f "$MCRUN_DIR/new-server/world/level.dat" ;;
esac
`, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	server := NewServer("127.0.0.1", 0)
	archive := makePrismTestZIP(t, map[string]string{
		"mmc-pack.json":                                   prismTestProfile("47.3.6"),
		".minecraft/mods/a.jar":                           "mod",
		".minecraft/saves/My base/level.dat":              "selected",
		".minecraft/saves/My base/session.lock":           "old lock",
		".minecraft/saves/My base/region/r.0.0.mca":       "terrain",
		".minecraft/saves/My base/DIM-1/region/r.1.0.mca": "nether",
		".minecraft/saves/My base/playerdata/user.dat":    "player",
		".minecraft/saves/My base copy/level.dat":         "other world",
		".minecraft/saves/My base copy/data/other.dat":    "other data",
		".minecraft/saves/incomplete/level.dat_old":       "backup",
		".minecraft/saves/incomplete/nested/level.dat":    "nested",
		".minecraft/saves/empty/level.dat":                "",
	})
	preview := prismTestRequest(server, http.MethodPost, "/imports/prism", "application/zip", archive)
	var pack struct {
		ID        string
		Worlds    []string
		MountDirs []string
	}
	if preview.Code != http.StatusCreated || json.Unmarshal(preview.Body.Bytes(), &pack) != nil ||
		strings.Contains(preview.Body.String(), "imageForgeVersion") || strings.Join(pack.Worlds, ",") != "My base,My base copy" || len(pack.MountDirs) != 0 {
		t.Fatalf("unexpected preview: %d %s", preview.Code, preview.Body)
	}
	create := func(id string, world any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"worldName": "new-server", "prismImportId": id, "prismWorld": world, "seed": "123",
		})
		if err != nil {
			t.Fatal(err)
		}
		return prismTestRequest(server, http.MethodPost, "/servers", "application/json", body)
	}
	if result := create("", "My base"); result.Code != http.StatusBadRequest {
		t.Fatalf("accepted world without import: %d %s", result.Code, result.Body)
	}
	for _, invalid := range []any{"missing", "incomplete", "incomplete/nested", "../mods", []string{"My base", "My base copy"}} {
		if result := create(pack.ID, invalid); result.Code != http.StatusBadRequest {
			t.Fatalf("selection %v: %d %s", invalid, result.Code, result.Body)
		}
	}
	if result := create(pack.ID, "My base"); result.Code != http.StatusCreated || !strings.Contains(result.Body.String(), "starting") {
		t.Fatalf("create: %d %s", result.Code, result.Body)
	}
	root := filepath.Join(home, "new-server")
	for name, want := range map[string]string{
		"world/level.dat":              "selected",
		"world/region/r.0.0.mca":       "terrain",
		"world/DIM-1/region/r.1.0.mca": "nether",
		"world/playerdata/user.dat":    "player",
		"mods/a.jar":                   "mod",
	} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Errorf("%s: got %q, err %v", name, got, err)
		}
	}
	for _, name := range []string{"saves", "world/My base", "world/data/other.dat", "world/session.lock"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected file %s: %v", name, err)
		}
	}
	if compose, err := os.ReadFile(filepath.Join(home, "docker-compose-new-server.yaml")); err != nil || strings.Contains(string(compose), "LEVEL_SEED") {
		t.Errorf("expected imported world without seed override: %s (%v)", compose, err)
	}
}

func TestPrismUploadLimit(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	server := NewServer("127.0.0.1", 0)
	for _, test := range []struct {
		name          string
		limit         string
		contentLength int64
		body          []byte
		status        int
		message       string
	}{
		{"default limit", "", (2 << 30) + 1, nil, http.StatusRequestEntityTooLarge, "2048 MiB"},
		{"configured limit", "1024", (1 << 30) + 1, nil, http.StatusRequestEntityTooLarge, "1024 MiB"},
		{"streaming limit", "1", -1, make([]byte, (1<<20)+1), http.StatusRequestEntityTooLarge, "exceeds 1 MiB"},
		{"invalid limit", "0", 0, nil, http.StatusInternalServerError, "MCRUN_PRISM_MAX_UPLOAD_MIB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MCRUN_PRISM_MAX_UPLOAD_MIB", test.limit)
			req := httptest.NewRequest(http.MethodPost, "/imports/prism", bytes.NewReader(test.body))
			req.Header.Set("Content-Type", "application/zip")
			req.ContentLength = test.contentLength
			result := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(result, req)
			if result.Code != test.status || !strings.Contains(result.Body.String(), test.message) {
				t.Fatalf("upload: %d %s", result.Code, result.Body)
			}
		})
	}
}

func TestPrismUploadRejectsInvalidArchives(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("MCRUN_PRISM_MAX_UPLOAD_MIB", "")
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
