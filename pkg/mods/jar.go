package mods

import (
	"archive/zip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func ValidJarName(name string) bool {
	return len(name) > 4 && len(name) <= 255 && name[0] != '.' && strings.EqualFold(filepath.Ext(name), ".jar") &&
		!strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) == -1
}

// Stage writes to a private location before any active mods are changed.
func Stage(artifact Artifact, dest, loader string, limit int64) (Spec, error) {
	defer artifact.Body.Close()
	s := artifact.Spec
	if !ValidJarName(s.FileName) {
		return Spec{}, errors.New("invalid JAR filename")
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return Spec{}, err
	}
	hash, verify := sha256.New(), sha512.New()
	size, err := io.Copy(io.MultiWriter(file, hash, verify), io.LimitReader(artifact.Body, limit+1))
	closeErr := file.Close()
	if err != nil {
		return Spec{}, err
	}
	if closeErr != nil {
		return Spec{}, closeErr
	}
	if size > limit {
		return Spec{}, fmt.Errorf("%s exceeds the %d MiB file limit", s.FileName, limit>>20)
	}
	if artifact.SHA512 != "" && !strings.EqualFold(hex.EncodeToString(verify.Sum(nil)), artifact.SHA512) {
		return Spec{}, fmt.Errorf("%s failed Modrinth checksum verification", s.FileName)
	}
	if err := checkJar(dest, loader); err != nil {
		return Spec{}, fmt.Errorf("%s: %w", s.FileName, err)
	}
	s.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return s, nil
}

func checkJar(path, loader string) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return errors.New("invalid JAR archive")
	}
	defer z.Close()
	if len(z.File) == 0 || len(z.File) > 50000 {
		return errors.New("invalid JAR entry count")
	}
	var forge, fabric, neo, java, client bool
	for _, entry := range z.File {
		switch entry.Name {
		case "META-INF/mods.toml":
			forge = true
		case "META-INF/neoforge.mods.toml":
			neo = true
		case "fabric.mod.json":
			fabric = true
			f, err := entry.Open()
			if err != nil {
				return err
			}
			var meta struct {
				Environment string `json:"environment"`
			}
			err = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&meta)
			f.Close()
			if err != nil {
				return errors.New("invalid Fabric metadata")
			}
			client = meta.Environment == "client"
		case "META-INF/MANIFEST.MF":
			java = true
		default:
			if strings.HasSuffix(entry.Name, ".class") {
				java = true
			}
		}
	}
	if !java && !forge && !fabric && !neo {
		return errors.New("archive has no Java or mod metadata")
	}
	if forge || fabric || neo {
		if loader == "fabric" && !fabric || loader == "forge" && !forge {
			return fmt.Errorf("not a %s mod", loader)
		}
		if loader == "fabric" && client {
			return errors.New("client-only Fabric mod")
		}
	}
	return nil
}
