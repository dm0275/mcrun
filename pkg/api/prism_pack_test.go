package api

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/pkg/mods"
)

func packServer(t *testing.T) (*Server, *minecraft.MinecraftConfig) {
	t.Helper()
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("MCRUN_GAME_HOST", "")
	t.Setenv("TMPDIR", t.TempDir())
	bin := t.TempDir()
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
case "$1:$3:$6" in
  inspect:container:alpine-minecraft) version="$TEST_CONTAINER_FORGE" ;;
  inspect:image:dm0275/minecraft-server:forge-1.20.1) version="$TEST_IMAGE_FORGE" ;;
  compose:*)
    if [ "$4" = config ]; then
      echo '{"services":{"alpine":{"container_name":"alpine-minecraft","image":"dm0275/minecraft-server:forge-1.20.1"}}}'
    fi
    exit 0 ;;
  *) exit 1 ;;
esac
[ -n "$version" ] || exit 1
printf 'MC_SERVER_TYPE=forge\nMC_VERSION=%s\nFORGE_VERSION=%s\n' "$TEST_MC_VERSION" "$version"
`, 0755)
	t.Setenv("PATH", bin)
	t.Setenv("TEST_MC_VERSION", "1.20.1")
	t.Setenv("TEST_CONTAINER_FORGE", "47.4.29")
	t.Setenv("TEST_IMAGE_FORGE", "47.4.28")
	cfg := minecraft.NewMinecraftForgeConfig()
	cfg.WorldName = "alpine"
	cfg.Port = "25578"
	cfg.EnableRcon = true
	cfg.RconPassword = "private-password"
	if err := minecraft.SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := minecraft.GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	return NewServer("127.0.0.1", 0), cfg
}

const packURL = "/servers/alpine/prism-pack"

func downloadPack(t *testing.T, server *Server) map[string]string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://play.lan:8080"+packURL, nil)
	res := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(res, req)
	if res.Code != 200 || res.Header().Get("Content-Type") != "application/zip" ||
		res.Header().Get("Content-Disposition") != `attachment; filename="alpine-prism.zip"` ||
		res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download: %d %v %.200s", res.Code, res.Header(), res.Body)
	}
	z, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, entry := range z.File {
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name] = string(data)
	}
	if len(z.File) != len(files) {
		t.Fatal("duplicate entry")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(os.TempDir(), "mcrun-player-*")); len(leftovers) > 0 {
		t.Fatal(leftovers)
	}
	return files
}

func TestPrismPackDownload(t *testing.T) {
	server, cfg := packServer(t)
	cfg.PrismForgeVersion = "47.4.10"
	cfg.ImportedMods = []string{"active.jar", "disabled.jar"}
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"world/level.dat", "config/password.txt", "mods/.hidden.jar", "mods/sub/nested.jar", "mods/x.jar.disabled", ".prism-disabled-mods/disabled.jar", ".disabled-mods/managed.jar", "servers.dat", "instance.cfg"} {
		writePrismTestFile(t, filepath.Join(cfg.RootDir, path), "private", 0644)
	}
	writePrismTestFile(t, filepath.Join(cfg.ModsDir, "active.jar"), "mod", 0644)
	if err := os.Symlink(filepath.Join(cfg.RootDir, "metadata.json"), filepath.Join(cfg.ModsDir, "secret.jar")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(cfg.RootDir, "metadata.json"), filepath.Join(cfg.ModsDir, "linked.jar")); err != nil {
		t.Fatal(err)
	}
	files := downloadPack(t, server)
	if len(files) != 4 || files["minecraft/mods/active.jar"] != "mod" || files["instance.cfg"] != "[General]\nInstanceType=OneSix\nname=alpine\n" {
		t.Fatalf("unexpected files: %q", files)
	}
	// Uncompressed NBT: root compound, servers list of one compound with name and ip.
	want, err := hex.DecodeString("0a0000090007736572766572730a000000010800046e616d650006616c70696e650800026970000e706c61792e6c616e3a32353537380000")
	if err != nil || !bytes.Equal([]byte(files["minecraft/servers.dat"]), want) {
		t.Fatalf("bad NBT: %x", files["minecraft/servers.dat"])
	}
	roundtrip := makePrismTestZIP(t, files)
	pack, err := minecraft.ReadPrismArchive(bytes.NewReader(roundtrip), int64(len(roundtrip)))
	if err != nil || pack.MinecraftVersion != "1.20.1" || pack.ForgeVersion != "47.4.29" || !slices.Equal(pack.Mods, []string{"active.jar"}) {
		t.Fatalf("round trip: %+v %v", pack, err)
	}
	t.Setenv("MCRUN_GAME_HOST", "2001:db8::20")
	writePrismTestFile(t, filepath.Join(cfg.ModsDir, "manual.JAR"), "added", 0644)
	next := downloadPack(t, server)
	if len(next) != 5 || next["minecraft/mods/manual.JAR"] != "added" || !strings.Contains(next["minecraft/servers.dat"], "[2001:db8::20]:25578") {
		t.Fatalf("stale pack: %q", next)
	}
}

func TestPrismPackLoaderLifecycle(t *testing.T) {
	server, cfg := packServer(t)
	checkBuild := func(want string) {
		t.Helper()
		manifest := downloadPack(t, server)["mmc-pack.json"]
		if !strings.Contains(manifest, `"uid":"net.minecraftforge","version":"`+want+`"`) {
			t.Fatalf("want Forge %s, got %s", want, manifest)
		}
	}

	// Existing servers may have no saved loader version after upgrading.
	t.Setenv("TEST_CONTAINER_FORGE", "")
	checkBuild("47.4.28")
	t.Setenv("TEST_CONTAINER_FORGE", "47.4.29")
	checkBuild("47.4.29")
	cfg.MaxMemory = "5G"
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CONTAINER_FORGE", "")
	checkBuild("47.4.29")

	// A rolling tag can pick up a new build on the next start.
	t.Setenv("TEST_CONTAINER_FORGE", "47.4.30")
	if err := minecraft.StartServerFromCompose(cfg.WorldName); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CONTAINER_FORGE", "")
	t.Setenv("TEST_IMAGE_FORGE", "")
	checkBuild("47.4.30")

	cfg.Version = "forge-1.20.4"
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	if meta, err := minecraft.LoadWorldMetadata(cfg.WorldName); err != nil || meta.LoaderVersion != "" {
		t.Fatal("loader cache survived an image change", err)
	}
}

func TestPrismPackUnknownLoader(t *testing.T) {
	server, cfg := packServer(t)
	cfg.PrismForgeVersion = "47.4.10"
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	checkUnknown := func() {
		t.Helper()
		res := prismTestRequest(server, http.MethodGet, packURL, "", nil)
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "Forge version") {
			t.Fatalf("expected loader error, got %d %.200s", res.Code, res.Body)
		}
	}

	t.Setenv("TEST_CONTAINER_FORGE", "")
	t.Setenv("TEST_IMAGE_FORGE", "")
	checkUnknown()
	if err := minecraft.StartServer(cfg); err != nil {
		t.Fatal("missing loader should not prevent startup", err)
	}
	// Conflicting Docker metadata must never silently reuse a different build.
	t.Setenv("TEST_CONTAINER_FORGE", "47.4.29")
	downloadPack(t, server)
	t.Setenv("TEST_IMAGE_FORGE", "47.4.28")
	t.Setenv("TEST_MC_VERSION", "1.20.4")
	checkUnknown()
	t.Setenv("TEST_MC_VERSION", "1.20.1")
	t.Setenv("TEST_CONTAINER_FORGE", "invalid")
	checkUnknown()
}

func TestPrismPackSelection(t *testing.T) {
	server, cfg := packServer(t)
	cfg.Mods = []mods.Spec{{Source: mods.SourceModrinth, FileName: "admin.jar", Modrinth: &mods.ModrinthSpec{ProjectID: "abc", VersionID: "v1", ClientSide: "unsupported"}}}
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	optional := `[[mods]]
displayTest = "IGNORE_SERVER_VERSION"
`
	for name, manifest := range map[string]string{
		"admin.jar": "", "maybe.jar": optional, "mixed.jar": optional + "[[mods]]\nmodId='both'", "regular.jar": "[[dependencies.test]]\nside='SERVER'",
	} {
		data := makePrismTestZIP(t, map[string]string{"META-INF/mods.toml": manifest})
		writePrismTestFile(t, filepath.Join(cfg.ModsDir, name), string(data), 0644)
	}
	request := func(method, body string, status int) minecraft.PrismPack {
		t.Helper()
		result := prismTestRequest(server, method, packURL+"/mods", "application/json", []byte(body))
		if result.Code != status || strings.Contains(result.Body.String(), cfg.RconPassword) {
			t.Fatalf("%s: %d %s", method, result.Code, result.Body)
		}
		var pack minecraft.PrismPack
		if status == 200 {
			if err := json.Unmarshal(result.Body.Bytes(), &pack); err != nil {
				t.Fatal(err)
			}
		}
		return pack
	}
	p := request("GET", "", 200)
	if len(p.Mods) != 4 || !p.Mods[0].ServerOnly || p.Mods[0].Included || !p.Mods[1].Included || !p.Mods[1].ClientOptional || p.Mods[2].ClientOptional || p.Mods[3].ClientOptional {
		t.Fatalf("suggestions: %+v", p.Mods)
	}
	initial := downloadPack(t, server)
	if len(initial) != 6 || initial["minecraft/mods/admin.jar"] != "" {
		t.Fatal("incorrect default selection")
	}
	save := func(names []string, status int) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"expectedUpdatedAt": p.UpdatedAt, "excludedMods": names})
		request("PATCH", string(payload), status)
	}
	save([]string{"../other.jar"}, 400)
	save([]string{"maybe.jar", "maybe.jar"}, 400)
	save([]string{"maybe.jar", "regular.jar"}, 200)
	save([]string{}, 409)
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	next := downloadPack(t, server)
	if len(next) != 5 || next["minecraft/mods/admin.jar"] == "" || next["minecraft/mods/mixed.jar"] == "" {
		t.Fatal("selection not preserved")
	}
	p = request("GET", "", 200)
	if len(p.Mods) != 4 || p.Mods[1].Included || !p.Mods[0].Included {
		t.Fatalf("changed active mods: %+v", p.Mods)
	}
	save([]string{"admin.jar", "maybe.jar", "mixed.jar", "regular.jar"}, 200)
	if len(downloadPack(t, server)) != 3 {
		t.Fatal("expected instance without mods")
	}
}

func TestPrismPackRestrictions(t *testing.T) {
	server, cfg := packServer(t)
	check := func(method, path string, code int) {
		t.Helper()
		res := prismTestRequest(server, method, path, "application/json", nil)
		if res.Code != code {
			t.Errorf("%s %s: %d %s", method, path, res.Code, res.Body)
		}
	}
	check("GET", "/servers/missing/prism-pack", 404)
	check("POST", packURL, 405)
	check("PATCH", packURL+"/mods", 400)
	check("GET", packURL+"/other", 404)
	t.Setenv("MCRUN_GAME_HOST", "https://not-a-host/path")
	check("GET", packURL, 400)
	t.Setenv("MCRUN_GAME_HOST", "minecraft.lan")
	for _, image := range []struct{ loader, version string }{
		{"vanilla", "1.20.1"}, {"fabric", "fabric-1.20.1"}, {"forge", "forge-1.20.4"},
	} {
		cfg.ServerType, cfg.Version = image.loader, image.version
		if err := minecraft.SaveServerMetadata(cfg); err != nil {
			t.Fatal(err)
		}
		check("GET", packURL, 422)
	}
	cfg.Version = "forge-1.20.1"
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(cfg.ModsDir, cfg.ModsDir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), cfg.ModsDir); err != nil {
		t.Fatal(err)
	}
	check("GET", packURL, 400)
}

func TestPrismPackMissingPortAndSizeLimit(t *testing.T) {
	server, cfg := packServer(t)
	path := filepath.Join(cfg.ModsDir, "huge.jar")
	writePrismTestFile(t, path, "jar", 0o644)
	if err := os.Truncate(path, 2<<30); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		res := prismTestRequest(server, http.MethodGet, packURL, "", nil)
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("expected %q, got %d %.200s", want, res.Code, res.Body)
		}
	}
	check("archive size")
	writePrismTestFile(t, filepath.Join(cfg.McRunDir, "docker-compose-alpine.yaml"),
		"services:\n  alpine:\n    ports: ['25575:25575']\n", 0o644)
	check("published game port")
}
