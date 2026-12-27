//go:build darwin

package platform

// SystemPaths keeps daemon binaries separate from movable GUI app bundles.
func SystemPaths() Paths {
	return Paths{"/Library/Application Support/EasyTierDesktop/state", "/Library/Application Support/EasyTierDesktop/app/bin", "/private/var/run/easytier-desktop", "/Library/Application Support/EasyTierDesktop/operator.json"}
}
