// Package migrations carries the SQLite schema migrations as an embedded
// filesystem, and nothing else.
//
// It holds no logic on purpose. Applying a migration is a storage concern and
// lives in internal/storage; this package exists only because go:embed cannot
// reach outside its own directory, and the migrations live at server/migrations
// rather than under internal/storage — the same constraint that makes the build
// copy web/dist into internal/webui/dist rather than embedding it where it was
// built.
//
// They are embedded rather than read from disk because the add-on image is the
// binary and ffmpeg, with no migrations directory in it. A server that cannot
// find its schema at startup is a deployment that fails on first boot, on the
// machine furthest from anyone able to fix it.
package migrations

import "embed"

// FS holds every migration in this directory.
//
// The pattern is a glob rather than a list, so adding a migration is a matter
// of adding the file: there is no registry that can fall out of step with the
// directory, and therefore no way to write a migration that is silently never
// applied. The runner sorts by filename, which is what the four-digit prefix is
// for.
//
//go:embed *.sql
var FS embed.FS
