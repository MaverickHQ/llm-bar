package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// profileToRun is the profile serve and check run for the app at app when
// --profile doesn't name one (phase 4's R11.1, D64): the owner's, where
// setup writes it, if it's there, or "" for the app's own [profile], its
// example. A file that's there but can't be read is still the one to run,
// so its load says what's wrong rather than the example running unasked.
// An app whose name can't name a profile has none: its load says why.
func profileToRun(app string) string {
	p, err := defaultProfile(app)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return p
}

// profileLine is serve's first line, naming the profile it runs (R11.2,
// R11.3, D64): the file's path, never its contents, or the app's example,
// with how to make the owner's own.
func profileLine(app, profile string) string {
	if profile != "" {
		return "llm-bar serve: profile " + profile
	}
	return "llm-bar serve: profile: the app's example ([profile] in " + app + "); run llm-bar setup to make your own"
}

// The owner's profile, where setup writes it: moved here from setup.go,
// unchanged, by phase 4's task 1.7 (its D64), so that lane host can make
// serve and check find it without touching setup.go, a shared file.

// defaultProfile is the profile of the app at path, where the user guide
// keeps it (design D9): ~/.config/llm-bar/<the app's [app] name>.toml.
func defaultProfile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var a struct {
		App struct {
			Name string `toml:"name"`
		} `toml:"app"`
	}
	if err := toml.Unmarshal(b, &a); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if err := config.ProfileName(a.App.Name); err != nil { // the code review's C15
		return "", fmt.Errorf("%s: [app] name %w", path, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "llm-bar", a.App.Name+".toml"), nil
}
