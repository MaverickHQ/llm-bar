package provision

import "golang.org/x/sys/unix"

// The ioctls that read and set a terminal's settings, as Linux names them.
// llm-bar pairs a bar from macOS only, but the package builds on Linux,
// where the release workflow's version and pack jobs run the release tools
// that import it (13.4: v1.0.0-rc.1's release run).
const (
	ioctlGetTermios = unix.TCGETS
	ioctlSetTermios = unix.TCSETS
)
