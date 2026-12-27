// Package web holds the front end: page templates and static files. They are
// compiled into the binary, so a release is a single file.
package web

import "embed"

// Templates are the html/template sources.
//
//go:embed templates
var Templates embed.FS

// Static is served under /static/.
//
//go:embed static
var Static embed.FS
