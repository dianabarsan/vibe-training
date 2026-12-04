// Package web holds the built React app, embedded into the Go program.
package web

import (
	"embed"
	"io/fs"
)

// The all: prefix includes dist/.gitkeep, so the embed compiles on a fresh
// clone before the app has been built.
//
//go:embed all:dist
var dist embed.FS

// Dist is the built app (the contents of web/dist), ready to serve.
var Dist = mustSub(dist, "dist")

// mustSub panics only if the embed directive above names a missing directory,
// which is a programmer mistake caught at startup.
func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
