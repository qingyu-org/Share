// Package ipdata embeds the ip2region IPv4 and IPv6 xdb databases that are
// downloaded at build time. The data directory always contains a placeholder
// file so clean checkouts compile; releases replace it with the latest xdb.
package ipdata

import (
	"embed"
	"io/fs"
)

//go:embed data
var files embed.FS

// Read returns one of the embedded xdb files by base name.
func Read(name string) ([]byte, bool) {
	data, err := fs.ReadFile(files, "data/"+name)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}
