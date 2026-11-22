// The govulncheck pin, kept apart from go.mod for golangci-lint.mod's reason:
// the tool's dependency graph never enters the server module's build list.
// Used only through `go tool -modfile=govulncheck.mod govulncheck`, which is
// what `make audit` runs; bump it with
// `go -C server get -tool -modfile=govulncheck.mod golang.org/x/vuln/cmd/govulncheck@<version>`.
// Its checksums are in govulncheck.sum, a name the go command derives from
// this file's; commit the two together.
module github.com/juthoff/Media-Player/server/govulncheck

go 1.26.0

tool golang.org/x/vuln/cmd/govulncheck

require (
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/telemetry v0.0.0-20261116191925-e77a43154acb // indirect
	golang.org/x/tools v0.53.0 // indirect
	golang.org/x/vuln v1.10.0 // indirect
)
