package mods

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	SourceModrinth   = "modrinth"
	SourceLocal      = "local"
	SourceCurseForge = "curseforge" // Retained for existing worlds.
)

var ErrUnknownModSource = errors.New("unknown mod source")
var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type CurseForgeSpec struct {
	ProjectID   int    `json:"projectId"`
	FileID      int    `json:"fileId,omitempty"`
	GameVersion string `json:"gameVersion,omitempty"`
	Loader      string `json:"loader,omitempty"`
}

type ModrinthSpec struct {
	ClientSide string `json:"clientSide,omitempty"`
	ProjectID  string `json:"projectId"`
	VersionID  string `json:"versionId"`
	Version    string `json:"version,omitempty"`
}

type Spec struct {
	Source      string                        `json:"source"`
	Name        string                        `json:"name,omitempty"`
	URL         string                        `json:"url,omitempty"`
	DownloadURL string                        `json:"downloadUrl,omitempty"`
	FileName    string                        `json:"fileName,omitempty"`
	Hash        string                        `json:"hash,omitempty"` // Legacy CurseForge specification hash.
	SHA256      string                        `json:"sha256,omitempty"`
	Disabled    bool                          `json:"disabled,omitempty"`
	CurseForge  *CurseForgeSpec               `json:"curseforge,omitempty"`
	Modrinth    *ModrinthSpec                 `json:"modrinth,omitempty"`
	OpenUpload  func() (io.ReadCloser, error) `json:"-"`
}

func (s Spec) Normalized() Spec {
	s.Source = s.SourceKey()
	return s
}

func (s Spec) SourceKey() string { return strings.ToLower(strings.TrimSpace(s.Source)) }

func (s Spec) Validate() error {
	switch s.SourceKey() {
	case SourceCurseForge:
		if s.CurseForge == nil || s.CurseForge.ProjectID <= 0 {
			return errors.New("invalid legacy CurseForge project")
		}
	case SourceModrinth:
		if s.Modrinth == nil || !identifier.MatchString(s.Modrinth.ProjectID) || !identifier.MatchString(s.Modrinth.VersionID) {
			return errors.New("select a Modrinth project and version")
		}
	case SourceLocal:
		if !ValidJarName(s.FileName) {
			return errors.New("invalid local JAR filename")
		}
	default:
		return fmt.Errorf("%w: %s", ErrUnknownModSource, s.Source)
	}
	return nil
}

type Target struct {
	Loader      string
	GameVersion string
}

func (t Target) Validate() error {
	if t.Loader != "forge" && t.Loader != "fabric" {
		return errors.New("choose a Forge or Fabric server to add mods")
	}
	if !identifier.MatchString(strings.ReplaceAll(t.GameVersion, ".", "_")) || strings.Contains(t.GameVersion, "..") {
		return errors.New("invalid Minecraft version")
	}
	return nil
}

// Only providers can supply file content. URLs and paths from JSON are never opened.
type Artifact struct {
	Spec   Spec
	Body   io.ReadCloser
	SHA512 string
}

type Provider interface {
	Open(context.Context, Target, Spec) (Artifact, error)
}

type LocalProvider struct{}

func (LocalProvider) Open(_ context.Context, _ Target, s Spec) (Artifact, error) {
	if s.OpenUpload == nil {
		return Artifact{}, errors.New("select a local JAR to upload")
	}
	body, err := s.OpenUpload()
	return Artifact{Body: body, Spec: Spec{Source: SourceLocal, Name: s.FileName, FileName: s.FileName}}, err
}

func ValidIdentifier(id string) bool { return identifier.MatchString(id) }
