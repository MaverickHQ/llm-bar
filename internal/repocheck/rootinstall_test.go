package repocheck_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// TestNothingInstallsIntoEtc is the phase 4 security review's S1 rule: no
// public doc (Markdown outside D56's private paths) and no contrib/ file
// tells the user to put anything in /etc with sudo. Root acting there on a
// path the user owns, as newsyslog did with the log's folder, lets a
// process running as the user become root. A command continued over lines
// with a backslash is one command, at its first line. sudo without /etc,
// and /etc without sudo, pass; code and private notes aren't read.
func TestNothingInstallsIntoEtc(t *testing.T) {
	check(t, repocheck.RootInstalls, map[string]string{
		"docs/rotate.md":           "Install it:\n\n```\nsed -e x contrib/a/a.conf \\\n    | sudo tee /etc/newsyslog.d/a.conf\n```\n",
		"contrib/a/install.sh":     "#!/bin/sh\nsudo cp a.conf /etc/a.d/\n",
		"plugin/skills/a/SKILL.md": "Run `sudo install -m 644 a.plist /etc/a/`.\n",
		"README.md":                "sudo pmset repeat wake MTWRF 06:55:00\nmacOS reads /etc/hosts first.\n",
		"docs/product/notes.md":    "sudo tee /etc/x\n",
		"cmd/a/a.go":               "package main\n\n// sudo tee /etc/x\n",
	}, []string{"contrib/a/install.sh:2", "docs/rotate.md:4", "plugin/skills/a/SKILL.md:1"})
}
