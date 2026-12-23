// Package migrations carries the SQL files inside the program, so a release can
// run them without the repository.
package migrations

import "embed"

// Files is every migration, up and down.
//
//go:embed *.sql
var Files embed.FS
