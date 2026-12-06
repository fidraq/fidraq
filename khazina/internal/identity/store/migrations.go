package store

import "embed"

const Schema = "identity"

//go:embed migrations/*.sql
var Migrations embed.FS
