// Package web embeds the complete browser UI. No external CDN or runtime
// internet access is required.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:ui
var embedded embed.FS

func UI() fs.FS {
	sub, err := fs.Sub(embedded, "ui")
	if err != nil {
		panic(err)
	}
	return sub
}
