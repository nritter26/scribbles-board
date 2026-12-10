// Package migrations embeds the numbered SQL migrations applied at startup.
package migrations

import "embed"

// FS holds the numbered .sql migration files.
//
//go:embed *.sql
var FS embed.FS
