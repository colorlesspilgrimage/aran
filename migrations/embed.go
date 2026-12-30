// Package migrations embeds the SQL migration files for the control and per-org databases.
package migrations

import "embed"

// FS holds control/*.sql and org/*.sql, applied in filename order.
//
//go:embed control/*.sql org/*.sql
var FS embed.FS
