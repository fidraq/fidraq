package store

import "embed"

const Schema = "payments"

//go:embed migrations/*.sql
var Migrations embed.FS
