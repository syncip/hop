// Package version holds build information, set via -ldflags at release time.
package version

// Version is overwritten by the release build: -X github.com/syncip/wurmloch/internal/version.Version=v1.2.3
var Version = "dev"
