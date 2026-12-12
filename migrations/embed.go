// Package migrations embeds the SQL migration files into the Go binary,
// so deployments never depend on files being present on disk.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
