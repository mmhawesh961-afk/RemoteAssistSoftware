// Package web embeds the technician console, the login page and the client
// landing page so the server ships as a single binary.
package web

import "embed"

//go:embed static
var FS embed.FS
