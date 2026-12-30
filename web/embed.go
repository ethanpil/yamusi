// Package web embeds the built web app. It lives beside the app's source because go:embed can't
// reach outside its own directory. Package internal/web serves the files.
package web

import (
	"embed"
	"io/fs"
)

// The all: prefix includes dist/.gitkeep, so Go code builds before the web app does.
//
//go:embed all:dist
var dist embed.FS

// Dist returns the contents of web/dist. Without a web build it holds no index.html.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // Unreachable: "dist" is a valid path.
	}
	return sub
}
