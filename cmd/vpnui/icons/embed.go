// Package icons exposes the PNG frames of SplitWay's original tray icons.
package icons

import (
	"embed"
	"encoding/binary"
)

//go:embed tray-*.ico
var files embed.FS

func PNG(look string) []byte {
	data, err := files.ReadFile("tray-" + look + ".ico")
	if err != nil || len(data) < 22 {
		return nil
	}
	size := int(binary.LittleEndian.Uint32(data[14:]))
	offset := int(binary.LittleEndian.Uint32(data[18:]))
	if offset < 22 || size < 8 || offset > len(data)-size {
		return nil
	}
	return data[offset : offset+size]
}
