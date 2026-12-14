package web

import "embed"

// Files is the site: HTML templates and the built CSS, logo, and script.
//
//go:embed templates static
var Files embed.FS
