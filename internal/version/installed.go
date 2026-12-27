//go:build !portable

package version

// The standalone service bundles use the separate build/lock.json pins.
const (
	Portable = false
	Desktop  = "0.1.0"
	Core     = "2.7.0"
)
