// Package buildinfo holds the build's version (set at link time) and the
// process start time, for /readyz and the admin dashboard.
//
//	go build -ldflags "-X jarvis-bot/internal/platform/buildinfo.Version=1.2.3"
package buildinfo

import "time"

// Version is the release (git describe / image tag); "dev" for local builds.
var Version = "dev"

// Commit is the git commit the binary was built from ("" if unknown).
var Commit = ""

var started = time.Now()

// Started is when this process started.
func Started() time.Time { return started }
