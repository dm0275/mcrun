package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dm0275/mcrun/pkg/mods"
	"github.com/pelletier/go-toml/v2"
)

var (
	ErrUnsupportedPack = errors.New("Prism downloads require a Forge 1.20.1 server")
	ErrPackPort        = errors.New("the server has no published game port")
	ErrPackLoader      = errors.New("could not detect the server's Forge version. Check Docker and start the server, then download the pack again")
	ErrPackChanged     = errors.New("the server changed; reopen the player pack settings")
	ErrPackSelection   = errors.New("choose only active mods from this server")
	ErrPackTooLarge    = errors.New("player pack exceeds the archive size or entry limit")
)

// PrismPack is a snapshot for a single request. The caller holds the
// provisioning lock until the archive or the updated selection is complete.
type PrismPack struct {
	Mods      []PackMod `json:"mods"`
	UpdatedAt time.Time `json:"updatedAt"`

	meta *ServerMetadata
	root string
	port int
}

type PackMod struct {
	Name           string `json:"name"`
	Included       bool   `json:"included"`
	ServerOnly     bool   `json:"serverOnly,omitempty"`
	ClientOptional bool   `json:"clientOptional,omitempty"`
	info           os.FileInfo
}

// LoadPrismPack includes manually installed JARs as well as managed ones.
// Inspect Forge hints only for the editor. Downloads never depend on a catalog.
func LoadPrismPack(world string, inspect bool) (*PrismPack, error) {
	home, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	meta, err := loadServerMetadataInDataDir(home, world)
	if err != nil {
		return nil, err
	}
	if meta.WorldName != world || !meta.supportsPrismPack() {
		return nil, ErrUnsupportedPack
	}
	root := filepath.Join(home, world)
	for _, path := range []string{root, filepath.Join(root, "mods")} {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, ErrOutsideDataDir
		}
	}
	compose := composePath(home, world)
	if err := validateDataPaths(home, compose); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(compose); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, ErrOutsideDataDir
	}
	ports := savedComposePorts(compose, world, 25565)
	if len(ports) == 0 {
		return nil, ErrPackPort
	}
	pack := &PrismPack{meta: meta, root: root, port: ports[0], Mods: []PackMod{}, UpdatedAt: meta.UpdatedAt}
	if err := pack.listMods(inspect); err != nil {
		return nil, err
	}
	return pack, nil
}

func (p *PrismPack) listMods(inspect bool) error {
	tree, err := openFileTree(p.root)
	if err != nil {
		return err
	}
	defer tree.Close()
	dir, err := tree.OpenFile("mods", os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	sort.Strings(names)
	serverOnly := make(map[string]bool)
	for _, spec := range p.meta.Mods {
		if spec.Source == mods.SourceModrinth && spec.Modrinth != nil && spec.Modrinth.ClientSide == "unsupported" {
			serverOnly[spec.FileName] = true
		}
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if !mods.ValidJarName(name) || !utf8.ValidString(name) {
			continue
		}
		info, err := tree.Lstat(filepath.Join("mods", name))
		if err != nil {
			return err
		}
		// A hard link could expose unrelated files under a JAR name.
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			return fmt.Errorf("duplicate player pack JAR %q", name)
		}
		seen[key] = true
		included, ok := p.meta.PrismPackOverrides[name]
		if !ok {
			included = !serverOnly[name]
		}
		mod := PackMod{Name: name, Included: included, ServerOnly: serverOnly[name], info: info}
		if inspect && !mod.ServerOnly {
			file, err := mod.open(tree)
			if err != nil {
				return err
			}
			mod.ClientOptional = forgeClientOptional(file, info.Size())
			file.Close()
		}
		p.Mods = append(p.Mods, mod)
	}
	return nil
}

func (m PackMod) open(tree *fileTree) (*os.File, error) {
	f, err := tree.OpenFile(filepath.Join("mods", m.Name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(m.info, info) || info.Size() != m.info.Size() {
		f.Close()
		return nil, ErrPackChanged
	}
	return f, nil
}

// Forge's display test describes network compatibility, not which side a
// mod runs on. Only suggest exclusion when every mod in the JAR opts in.
func forgeClientOptional(file io.ReaderAt, size int64) bool {
	jar, err := zip.NewReader(file, size)
	if err != nil {
		return false
	}
	const limit = 128 << 10
	for _, entry := range jar.File {
		if entry.Name != "META-INF/mods.toml" {
			continue
		}
		if entry.UncompressedSize64 > limit {
			return false
		}
		src, err := entry.Open()
		if err != nil {
			return false
		}
		defer src.Close()
		data, err := io.ReadAll(io.LimitReader(src, limit+1))
		var manifest struct {
			Mods []struct {
				DisplayTest string `toml:"displayTest"`
			} `toml:"mods"`
		}
		if err != nil || len(data) > limit || toml.Unmarshal(data, &manifest) != nil || len(manifest.Mods) == 0 {
			return false
		}
		for _, mod := range manifest.Mods {
			if mod.DisplayTest != "IGNORE_SERVER_VERSION" {
				return false
			}
		}
		return true
	}
	return false
}

// SaveSelection updates only pack membership. Keep overrides for disabled
// JARs so temporarily disabling one doesn't reset the administrator's choice.
func (p *PrismPack) SaveSelection(excluded []string, expected time.Time) error {
	if !expected.Equal(p.UpdatedAt) {
		return ErrPackChanged
	}
	omit := make(map[string]bool, len(excluded))
	for _, name := range excluded {
		omit[name] = true
	}
	if excluded == nil || len(omit) != len(excluded) {
		return ErrPackSelection
	}
	if p.meta.PrismPackOverrides == nil {
		p.meta.PrismPackOverrides = make(map[string]bool)
	}
	for i := range p.Mods {
		m := &p.Mods[i]
		m.Included = !omit[m.Name]
		delete(omit, m.Name)
		if m.Included == !m.ServerOnly {
			delete(p.meta.PrismPackOverrides, m.Name)
		} else {
			p.meta.PrismPackOverrides[m.Name] = m.Included
		}
	}
	if len(omit) > 0 {
		return ErrPackSelection
	}
	if err := saveMetadata(p.root, p.meta); err != nil {
		return err
	}
	p.UpdatedAt = p.meta.UpdatedAt
	return nil
}

// servers.dat is an uncompressed NBT compound containing a list of servers.
// Both strings are restricted to ASCII world names and host:port addresses.
func prismServerList(world, address string) []byte {
	var buf bytes.Buffer
	text := func(s string) {
		buf.WriteByte(byte(len(s) >> 8))
		buf.WriteByte(byte(len(s)))
		buf.WriteString(s)
	}
	buf.Write([]byte{10, 0, 0, 9}) // unnamed root compound, TAG_List
	text("servers")
	buf.Write([]byte{10, 0, 0, 0, 1}) // one TAG_Compound
	buf.WriteByte(8)                  // TAG_String
	text("name")
	text(world)
	buf.WriteByte(8)
	text("ip")
	text(address)
	buf.Write([]byte{0, 0}) // end list item and root
	return buf.Bytes()
}

// WriteZIP generates a new instance from a small allowlist. Never copy an
// uploaded instance.cfg, servers.dat, world, or server configuration.
func (p *PrismPack) WriteZIP(ctx context.Context, out io.Writer, host string) error {
	forge := p.forgeVersion(ctx)
	if forge == "" {
		return ErrPackLoader
	}
	tree, err := openFileTree(p.root)
	if err != nil {
		return err
	}
	defer tree.Close()
	world := p.meta.WorldName
	address := net.JoinHostPort(host, strconv.Itoa(p.port))
	manifest := fmt.Sprintf(`{"formatVersion":1,"components":[
		{"uid":"org.lwjgl3","version":"3.3.1","dependencyOnly":true},
		{"uid":"net.minecraft","version":%q,"important":true},
		{"uid":"net.minecraftforge","version":%q}
	]}`, PrismMinecraftVersion, forge)
	files := []struct {
		name string
		data []byte
	}{
		{"instance.cfg", []byte("[General]\nInstanceType=OneSix\nname=" + world + "\n")},
		{"mmc-pack.json", []byte(manifest)},
		{"minecraft/servers.dat", prismServerList(world, address)},
	}
	archive := zip.NewWriter(out)
	var total int64
	for _, file := range files {
		entry, err := archive.Create(file.name)
		if err != nil {
			return err
		}
		if _, err = entry.Write(file.data); err != nil {
			return err
		}
		total += int64(len(file.data))
	}
	count := len(files)
	for _, mod := range p.Mods {
		if !mod.Included {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		if count > maxPrismEntries || mod.info.Size() > maxPrismExpanded-total {
			return ErrPackTooLarge
		}
		total += mod.info.Size()
		// JARs are already compressed.
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: "minecraft/mods/" + mod.Name, Method: zip.Store})
		if err != nil {
			return err
		}
		f, err := mod.open(tree)
		if err != nil {
			return err
		}
		_, err = io.CopyN(entry, f, mod.info.Size())
		f.Close()
		if err != nil {
			return err
		}
	}
	return archive.Close()
}
