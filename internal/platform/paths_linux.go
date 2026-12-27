//go:build linux

package platform

// SystemPaths are not configurable through IPC or GUI arguments.
func SystemPaths() Paths {
	return Paths{"/var/lib/easytier-desktop", "/opt/easytier-desktop/bin", "/run/easytier-desktop", "/etc/easytier-desktop/operator.json"}
}
