// Package migrations embeds the goose SQL migrations so the binary can migrate
// its own database (on `serve` start, or via `jarvis migrate`).
//
// Files are forward-only: NNNN_name.sql with "-- +goose Up" / "-- +goose Down"
// sections. Never edit a migration that has been merged; add a new one.
package migrations

import "embed"

// FS holds every *.sql migration in this directory.
//
//go:embed *.sql
var FS embed.FS
