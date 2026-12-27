//go:build portable

package version

import (
	_ "embed"
	"strings"
)

const Portable = true

//go:embed portable-core.txt
var portableCore string

var Core = strings.TrimSpace(portableCore)
