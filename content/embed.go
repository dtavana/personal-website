package content

import "embed"

// FS embeds all portfolio YAML data and project Markdown files.
//
//go:embed *.yaml projects/*.md
var FS embed.FS
