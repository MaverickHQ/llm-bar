// Package share finds llm-bar's share folder (phase 3's D47, R13.2): what
// the archive ships beside the binary, share/llm-bar/, with the app, its
// tested models and the firmware (R13.1). serve and setup take -c from it,
// setup its --firmware, and doctor says which app it found and where.
package share

import (
	"os"
	"path/filepath"
)

// Env names the share folder for tests: it's taken first.
const Env = "LLMBAR_SHARE"

// Dir is the share folder: $LLMBAR_SHARE if it's set; else <the binary's
// real path>/../share/llm-bar if that's a folder, as in the archive, where
// a symlink to bin/llm-bar finds it too; else "", none, as for a checkout's
// build/llm-bar, which has no share folder.
func Dir() string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return Resolve(os.Getenv(Env), exe)
}

// Resolve is Dir for a given $LLMBAR_SHARE, env, and binary, exe.
func Resolve(env, exe string) string {
	if env != "" {
		return env
	}
	if exe == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(real), "..", "share", "llm-bar")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// App is the share folder dir's app, travel-bar (R13.1).
func App(dir string) string { return filepath.Join(dir, "apps", "travel-bar", "llm-bar.toml") }

// Models is the share folder dir's tested models, beside its app (D41).
func Models(dir string) string { return filepath.Join(dir, "apps", "travel-bar", "models.toml") }

// Firmware is the share folder dir's firmware: the images and their
// manifest (D45).
func Firmware(dir string) string { return filepath.Join(dir, "firmware") }
