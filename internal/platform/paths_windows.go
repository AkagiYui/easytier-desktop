//go:build windows

package platform

// SystemPaths fixes service state and protected executable locations.
func SystemPaths() Paths {
	return Paths{`C:\ProgramData\EasyTierDesktop\state`, `C:\Program Files\EasyTierDesktop\bin`, `C:\ProgramData\EasyTierDesktop\run`, `C:\ProgramData\EasyTierDesktop\operator.json`}
}
