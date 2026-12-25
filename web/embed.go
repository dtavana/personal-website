package web

import "embed"

// DistFS embeds the compiled Astro static site output inside web/dist.
//
//go:embed all:dist
var DistFS embed.FS
