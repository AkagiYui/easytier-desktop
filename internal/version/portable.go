//go:build portable

// Package version identifies the desktop application and its bundled EasyTier core.
package version

import (
	_ "embed"
	"strings"
)

const Portable = true

//go:embed portable.txt
var portable string

// Packaging validates all four components against the upstream provenance.
var Desktop = strings.TrimSpace(portable)
var Core = Desktop[:strings.LastIndexByte(Desktop, '.')]
