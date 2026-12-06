// Package presets embeds the rule presets (feature 003 US5) for the service. The files are
// written by tools/presets; do not edit them here: edit tools/presets/src and run it.
package presets

import "embed"

// Files holds every preset (<id>.txt) and index.json.
//
//go:embed *.txt index.json
var Files embed.FS
