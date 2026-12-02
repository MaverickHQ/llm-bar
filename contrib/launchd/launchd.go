// Package launchd holds the launchd agent that runs llm-bar serve at login,
// dev.llm-bar.serve.plist, embedded so that the setup page can write the
// agent from the binary alone (phase 3's D48): an archive ships no contrib/.
// docs/llm-bar.md's install fills the same file with sed.
package launchd

import _ "embed"

// Template is dev.llm-bar.serve.plist, with its placeholders: __REPO__ (a
// checkout's absolute path, whose build/llm-bar it runs with its
// apps/travel-bar/llm-bar.toml) and __HOME__.
//
//go:embed dev.llm-bar.serve.plist
var Template string
