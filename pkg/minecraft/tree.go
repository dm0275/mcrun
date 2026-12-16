//go:build go1.25

package minecraft

import "os"

// Go 1.25 added Root.MkdirAll. Keep the directory open through extraction.
type fileTree = os.Root

func openFileTree(dir string) (*fileTree, error) {
	return os.OpenRoot(dir)
}
