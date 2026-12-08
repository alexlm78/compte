// Package web embeds the static UI so the app ships as one binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var staticFS embed.FS

// Static is the file tree rooted at static/.
var Static, _ = fs.Sub(staticFS, "static")
