// Package curseforge reserves the provider for a future supported integration.
// Installed files remain manageable using their saved metadata.
package curseforge

import "errors"

var ErrDeferred = errors.New("CurseForge downloads are deferred. Choose Modrinth or upload a trusted JAR.")
