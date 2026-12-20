package minecraft

import (
	"context"
	"log"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var forgeBuild = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func (m *ServerMetadata) supportsPrismPack() bool {
	return m.Type == "forge" && m.Version == PrismImageTag && validateImage(m.Image, m.Version) == nil
}

// Only ask Docker for the build settings. Other environment variables can
// contain secrets, including the RCON password.
const forgeInspectFormat = `{{range .Config.Env -}}
  {{ $key := index (split . "=") 0 -}}
  {{if or (eq $key "MC_VERSION") (eq $key "MC_SERVER_TYPE") (eq $key "FORGE_VERSION") -}}
    {{println .}}
  {{- end}}
{{- end}}`

// A successful inspection with an incompatible build must not fall back to
// a previously cached version or a different image behind the same tag.
func inspectForge(ctx context.Context, kind, name string) (version string, inspected bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "inspect", "--type", kind, "--format", forgeInspectFormat, name)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	env := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			env[key] = value
		}
	}
	if env["MC_VERSION"] != PrismMinecraftVersion || env["MC_SERVER_TYPE"] != "forge" || !forgeBuild.MatchString(env["FORGE_VERSION"]) {
		return "", true
	}
	return env["FORGE_VERSION"], true
}

// PrismImageForgeVersion previews the locally installed image without pulling it.
func PrismImageForgeVersion(ctx context.Context) string {
	version, _ := inspectForge(ctx, "image", ServerImage+":"+PrismImageTag)
	return version
}

// The provisioning lock is held across startup and pack generation. A new
// container can use a different build even if the Compose tag hasn't changed.
func refreshLoaderVersion(world string) {
	meta, err := LoadWorldMetadata(world)
	if err != nil || meta.WorldName != world || !meta.supportsPrismPack() {
		return
	}
	// A successful start may have replaced the container. Clear the old
	// build if the new one cannot be verified.
	version, _ := inspectForge(context.Background(), "container", world+"-minecraft")
	meta.cacheLoaderVersion(version)
}

func (p *PrismPack) forgeVersion(ctx context.Context) string {
	// Also detect servers already running when MC Run was upgraded.
	if version, ok := inspectForge(ctx, "container", p.meta.WorldName+"-minecraft"); ok {
		p.meta.cacheLoaderVersion(version)
		return version
	}
	// Compose down removes the container. Prefer its last observed build
	// over a rolling image tag that may have moved since the server ran.
	if forgeBuild.MatchString(p.meta.LoaderVersion) {
		return p.meta.LoaderVersion
	}
	return PrismImageForgeVersion(ctx)
}

func (m *ServerMetadata) cacheLoaderVersion(version string) {
	if m.LoaderVersion == version || ValidateWorldName(m.WorldName) != nil {
		return
	}
	// Docker inspection runs after initial path validation. Anchor lookup
	// under the data directory and keep the same world open through rename.
	home, err := McRunHomeDir()
	if err != nil {
		return
	}
	data, err := openFileTree(home)
	if err != nil {
		return
	}
	defer data.Close()
	entry, err := data.Lstat(m.WorldName)
	if err != nil || !entry.IsDir() {
		return
	}
	world, err := data.OpenRoot(m.WorldName)
	if err != nil {
		return
	}
	defer world.Close()

	// Replacing linked metadata could turn a skipped hard link in mods/
	// into a single-link file eligible for a subsequent download.
	info, err := serverFileInfo(world, metadataFileName)
	if err != nil || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return
	}
	// Detection is best effort and does not change the settings revision.
	updated := *m
	updated.LoaderVersion = version
	if err := writeMetadata(world, &updated); err != nil {
		log.Printf("Could not save loader version for %s: %v", m.WorldName, err)
		return
	}
	m.LoaderVersion = version
}
