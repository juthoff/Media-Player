// Command mediaserver indexes a video library and serves it over HTTP.
//
// This is the scaffold entrypoint: it exists so the module compiles and the
// build, run and test targets have something to act on. Configuration loading,
// the SQLite index and the HTTP server arrive with the server foundation
// (issue #4), which replaces the body of main below.
package main

import "fmt"

// main prints what this binary is and exits successfully. It deliberately does
// not read configuration, open the index or listen on a port: `make build`,
// `make run` and `make test` all need a binary that compiles and exits cleanly
// before there is a server to start.
func main() {
	fmt.Println("mediaserver: scaffold build, no server implemented yet")
}
