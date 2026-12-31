package minecraft

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPrismSaveOwnership(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires Linux root to exercise mount ownership")
	}
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for _, name := range []string{"mmc-pack.json", "minecraft/mods/example.jar",
		"minecraft/saves/city/level.dat", "minecraft/saves/city/serverconfig/forge-server.toml",
		"minecraft/saves/city/region/r.0.0.mca"} {
		f, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	pack, err := ReadPrismArchive(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := pack.ExtractWorld(root, "city"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"level.dat", "serverconfig", "serverconfig/forge-server.toml", "region", "region/r.0.0.mca"} {
		info, err := os.Stat(filepath.Join(root, "world", name))
		if err != nil {
			t.Fatal(err)
		}
		owner := info.Sys().(*syscall.Stat_t)
		if owner.Uid != minecraftUID || owner.Gid != minecraftGID || info.Mode().Perm()&0o200 == 0 {
			t.Errorf("%s is not writable by the Minecraft user: owner %d:%d, mode %o", name, owner.Uid, owner.Gid, info.Mode().Perm())
		}
	}
}
