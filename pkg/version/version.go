package version

import (
	"fmt"
)

var (
	version string
)

func Version() string {
	return fmt.Sprintf("Version: %s", version)
}

// Release returns the version embedded in a release binary.
func Release() string {
	return version
}
