package main

import "github.com/MaverickHQ/llm-bar/internal/share"

// The share folder's defaults (phase 3's D47): with a share folder, -c is
// its app and setup's --firmware its firmware; without one, as in a
// checkout, -c is required, as before.

// appOrShare is app, -c's value, or, if it's empty, the share folder's app;
// "" with neither.
func appOrShare(app string) string {
	if app != "" {
		return app
	}
	if dir := share.Dir(); dir != "" {
		return share.App(dir)
	}
	return ""
}

// firmwareOrShare is dir, --firmware's value, or, if it's empty, the share
// folder's firmware; "" with neither.
func firmwareOrShare(dir string) string {
	if dir != "" {
		return dir
	}
	if d := share.Dir(); d != "" {
		return share.Firmware(d)
	}
	return ""
}
