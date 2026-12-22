// Package web contains the static interface. It is kept in a Go package so
// the server binary can carry the files and start without a separate build
// step or a node toolchain.
package web

import "embed"

//go:embed index.html app.js styles.css
var FS embed.FS
