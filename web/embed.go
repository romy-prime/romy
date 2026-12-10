// Package web embeds Romy-Face, the browser interface served by Romy Core.
// Romy-Face is strictly an API client of /api/v1/... and contains no backend
// provider or lifecycle logic.
package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html styles.css favicon.svg src/*.js
var files embed.FS

// FS returns the embedded static assets for Romy-Face.
func FS() fs.FS {
	return files
}
