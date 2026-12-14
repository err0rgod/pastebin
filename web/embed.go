package web

import "embed"

// Files is the site: HTML templates, CSS, logo, and the copy script.
//
//go:embed templates static
var Files embed.FS
