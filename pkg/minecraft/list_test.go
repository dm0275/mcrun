package minecraft

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListServers(t *testing.T) {
	temp := t.TempDir()
	// prepare directories
	must := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("failed to create dir: %v", err)
		}
	}

	must(filepath.Join(temp, "cache"))
	worldOne := filepath.Join(temp, "world-one")
	must(worldOne)
	must(filepath.Join(temp, "tmp"))
	must(filepath.Join(temp, "legacy"))
	must(filepath.Join(temp, "hidden"))
	if err := os.WriteFile(filepath.Join(temp, ".mcrunignore"), []byte("# Hidden worlds\n\n hidden \r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyCompose := `services:
  legacy:
    ports:
      - "25575:25575"
      - "25570:25565/udp"
      - "[::]:25576:25565"
`
	if err := os.WriteFile(filepath.Join(temp, "docker-compose-legacy.yaml"), []byte(legacyCompose), 0o644); err != nil {
		t.Fatal(err)
	}

	compose := filepath.Join(temp, "docker-compose-world-one.yaml")
	worldCompose := `services:
  world-one:
    ports:
      - target: 25565
        published: "25577"
`
	if err := os.WriteFile(compose, []byte(worldCompose), 0o644); err != nil {
		t.Fatalf("failed to write compose file: %v", err)
	}

	metaCfg := &MinecraftConfig{
		WorldName:  "world-one",
		RootDir:    worldOne,
		Version:    "1.20.1",
		Port:       "25565",
		ServerType: "forge",
	}
	if err := SaveServerMetadata(metaCfg); err != nil {
		t.Fatalf("failed to save metadata: %v", err)
	}
	metaCfg.WorldName = "hidden"
	metaCfg.RootDir = filepath.Join(temp, "hidden")
	if err := SaveServerMetadata(metaCfg); err != nil {
		t.Fatal(err)
	}

	t.Setenv("MCRUN_DIR", temp)

	servers, err := ListServers()
	if err != nil {
		t.Fatalf("ListServers() error = %v", err)
	}

	if len(servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(servers))
	}

	if servers[0].WorldName != "legacy" || !servers[0].HasCompose || servers[0].Metadata != nil || servers[0].GamePort != 25576 {
		t.Fatalf("unexpected first server: %+v", servers[0])
	}
	if servers[1].WorldName != "world-one" || !servers[1].HasCompose || servers[1].Metadata == nil || servers[1].Metadata.Type != "forge" || servers[1].GamePort != 25577 {
		t.Fatalf("unexpected second server: %+v", servers[1])
	}
}
