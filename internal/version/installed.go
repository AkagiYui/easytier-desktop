//go:build !portable

package version

// The standalone service bundles use the separate build/lock.json pins.
const (
	Portable = false
	Core     = "2.7.0"
)
