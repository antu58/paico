package migrations

import _ "embed"

//go:embed 001_init.up.sql
var InitUpSQL string

//go:embed 001_init.down.sql
var InitDownSQL string

//go:embed 002_local_catalog.up.sql
var LocalCatalogUpSQL string

//go:embed 002_local_catalog.down.sql
var LocalCatalogDownSQL string
