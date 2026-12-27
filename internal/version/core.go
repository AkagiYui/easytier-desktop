package version

import (
	_ "embed"
	"strings"
)

//go:embed core.txt
var coreVersion string

var Core = strings.TrimSpace(coreVersion)
