package migrations

import _ "embed"

//go:embed 001_init.up.sql
var InitUpSQL string

//go:embed 001_init.down.sql
var InitDownSQL string
