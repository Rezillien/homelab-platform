// Package web embeds the demo's page: plain HTML, CSS and JavaScript, no
// build step and nothing loaded from other origins.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static returns the files to serve at /.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
