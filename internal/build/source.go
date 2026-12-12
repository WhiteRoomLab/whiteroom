// Package build builds the public site of a Source as static files: it reads the settings, the documents and the
// theme, checks what is published, and makes the pages and the other files (4.3, 4.4).
package build

//go:generate go run ./gen

import "github.com/WhiteRoomLab/whiteroom/internal/siteplan"

// Source is what the build reads a site from; siteplan.Reader has its contract.
type Source = siteplan.Reader
