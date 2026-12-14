// Package release embeds the same version used by the installer and CI.
package release

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var version string
var Version = strings.TrimSpace(version)
