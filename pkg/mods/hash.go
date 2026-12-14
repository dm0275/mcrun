package mods

import (
	"fmt"
	"strings"
)

// Key identifies an installed artifact, independent of display name and enabled state.
func (s Spec) Key() string {
	switch s.SourceKey() {
	case SourceLocal:
		return "local:" + strings.ToLower(s.FileName) + ":" + s.SHA256
	case SourceModrinth:
		if s.Modrinth != nil {
			return "modrinth:" + s.Modrinth.ProjectID + ":" + s.Modrinth.VersionID
		}
	case SourceCurseForge:
		if s.CurseForge != nil {
			return fmt.Sprintf("curseforge:%d:%d", s.CurseForge.ProjectID, s.CurseForge.FileID)
		}
	}
	return ""
}
