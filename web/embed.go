// Package web embeds the built React frontend (frontend/ -> web/dist).
package web

import "embed"

// FS holds dist/, produced by `npm run build` in ../frontend.
//
//go:embed all:dist
var FS embed.FS
