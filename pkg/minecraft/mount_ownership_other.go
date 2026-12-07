//go:build !linux

package minecraft

// Native non-Linux provisioning leaves ownership to the host's Docker sharing.
func giveMinecraftOwnership(string, string, bool) error {
	return nil
}
