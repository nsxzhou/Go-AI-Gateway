package migrations

import "embed"

// FS embeds all PostgreSQL SQL migration scripts in this directory.
//
//go:embed *.sql
var FS embed.FS
