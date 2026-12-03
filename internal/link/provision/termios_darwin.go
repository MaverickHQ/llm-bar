package provision

import "golang.org/x/sys/unix"

// The ioctls that read and set a terminal's settings, as macOS names them.
const (
	ioctlGetTermios = unix.TIOCGETA
	ioctlSetTermios = unix.TIOCSETA
)
