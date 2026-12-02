package kit

import (
	"runtime/debug"
	"strings"
	"sync"
)

// UserAgent is the User-Agent every request llm-bar makes to a source's or a
// tool's API carries: "llm-bar/" and the build's version, or "llm-bar/dev"
// when the build has none, as under go run and go test (task 17.2a). Some
// APIs answer Go's default agent, Go-http-client, with 403 Forbidden.
//
// The version is the main module's, which go build stamps from the
// repository's commit, without its leading "v".
func UserAgent() string { return userAgent() }

var userAgent = sync.OnceValue(func() string {
	version := "dev"
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimPrefix(bi.Main.Version, "v"); v != "" && v != "(devel)" {
			version = v
		}
	}
	return "llm-bar/" + version
})
