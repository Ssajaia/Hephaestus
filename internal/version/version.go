// Package version holds the build-time version string.
package version

// Version is set with -ldflags "-X github.com/ssajaia/hephaestus/internal/version.Version=vX.Y.Z"
// during a release build. It stays "dev" for a plain `go build` or `go run`.
var Version = "dev"
