// Package version identifies the desktop application and the bundled EasyTier core.
package version

import (
	_ "embed"
	"strings"
)

//go:embed desktop.txt
var desktop string

// Desktop is shared by all targets, independent of the selected core.
var Desktop = strings.TrimSpace(desktop)
