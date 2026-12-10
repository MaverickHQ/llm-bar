package doctor_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
)

// Homebrew's service by either of its names (S6-3; phase 6's R2.6 to R2.8,
// D79): today's Homebrew writes sh.brew.llm-bar.plist, an older one
// homebrew.mxcl.llm-bar.plist.

// brewNames are Homebrew's two names for llm-bar's service file.
var brewNames = []string{"sh.brew.llm-bar.plist", "homebrew.mxcl.llm-bar.plist"}

// brewServiceNamed is Homebrew's service file for llm-bar, as brew services
// start writes it into env's HOME, under name, running program serve.
func brewServiceNamed(t *testing.T, env doctor.Env, name, program string) {
	t.Helper()
	write(t, filepath.Join(env.Home, "Library", "LaunchAgents", name), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>`+strings.TrimSuffix(name, ".plist")+`</string>
	<key>ProgramArguments</key>
	<array>
		<string>`+program+`</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, 0o644)
}

// TestLoginPassesWithEitherBrewName (S6-3; R2.6): on a Homebrew install
// with serve answering, Run at login passes with Homebrew's service file by
// either name, naming that file; with neither file and no agent, it fails.
func TestLoginPassesWithEitherBrewName(t *testing.T) {
	for _, name := range brewNames {
		t.Run(name, func(t *testing.T) {
			env := newEnv(t)
			brewServiceNamed(t, env, name, brewInstall(t, &env))
			env.Ctl = fakeServe(t, ctl.Status{})
			if c := find(t, run(env, nil), doctor.CheckLogin); !c.OK || !strings.Contains(c.Detail, name) {
				t.Errorf("login with %s, serve answering: %+v; want it to pass, naming %s", name, c, name)
			}
		})
	}
	t.Run("neither", func(t *testing.T) {
		env := newEnv(t)
		brewInstall(t, &env)
		env.Ctl = fakeServe(t, ctl.Status{})
		if c := find(t, run(env, nil), doctor.CheckLogin); c.OK {
			t.Errorf("login with no service file and no agent: %+v; want it to fail", c)
		}
	})
}

// TestStartersSeesSHBrew (S6-3; R2.7, phase 4's R8.7): the setup page's
// agent and Homebrew's service file, by either name, together give the
// two-starters warning, naming both files.
func TestStartersSeesSHBrew(t *testing.T) {
	for _, name := range brewNames {
		t.Run(name, func(t *testing.T) {
			env := newEnv(t)
			agent(t, env, "/tmp/llm-bar-test/llm-bar")
			brewServiceNamed(t, env, name, "/tmp/llm-bar-test/homebrew/opt/llm-bar/bin/llm-bar")
			c := find(t, run(env, nil), doctor.CheckStarters)
			if !c.OK || !strings.Contains(c.Detail, "~/Library/LaunchAgents/dev.llm-bar.serve.plist") || !strings.Contains(c.Detail, "~/Library/LaunchAgents/"+name) {
				t.Errorf("starters with the agent and %s: %+v; want the warning, naming both files", name, c)
			}
		})
	}
}

// TestBrewInstallFixNamesBrewServices (S6-3; R2.8): a Homebrew llm-bar,
// with no service file and no agent, fails Run at login with a fix that
// names brew services start llm-bar, not the setup page's agent.
func TestBrewInstallFixNamesBrewServices(t *testing.T) {
	env := newEnv(t)
	brewInstall(t, &env)
	c := find(t, run(env, nil), doctor.CheckLogin)
	if c.OK || !strings.Contains(c.Fix, "brew services start llm-bar") || strings.Contains(c.Fix, "Turn on Run at login on the setup page") {
		t.Errorf("login on a Homebrew install with no service file: %+v; want it to fail, its fix naming brew services start llm-bar and not the page's agent", c)
	}
}
