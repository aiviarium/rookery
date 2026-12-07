// Package plugin carries the plugin kinds, the Heron package a plugin's
// definition is written in, so a release reads plugin.heron with the kinds
// of its own plugin API and no network.
package plugin

import (
	"embed"
	"io/fs"
)

//go:embed package.heron
var files embed.FS

// Import is the import a definition writes for the kinds.
const Import = "git+https://github.com/aiviarium/rookery//rookery/plugin@v1"

// Name is the package's name as a definition's nodes name it: the
// repository and folder of Import.
const Name = "github.com/aiviarium/rookery/rookery/plugin"

// Major is the major version of the kinds this release carries.
const Major = 1

// FS is the kinds' package, with package.heron at its root.
func FS() fs.FS { return files }

// Std are the standard packages the kinds import, which a definition may
// import too.
var Std = []string{"std/schema", "std/types"}
