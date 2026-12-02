// Package doctor is this Mac's checks for llm-bar (phase 3's R2, design
// §llm-bar doctor --json): llm-bar's folder and the Mac's key, the app, the
// profile, the secrets file and the keys, port 2278, the firewall, run at
// login, serve, and each paired bar and its firmware. `llm-bar doctor`, the
// setup page's This Mac station and Manage's checks all ask it, so the
// terminal and the page give the same answer (R2.4).
//
// Adapted from herdr-pager's bridge/internal/doctor at 199a40f (read only;
// design §What comes from herdr-pager): its shape (a Report of Checks, each
// with a fix in plain words when it fails), and its parsing of the firewall's
// and the launchd agent's answers. The checks are llm-bar's own.
//
// It only reads, but for two things serve would do anyway: it makes llm-bar's
// folder, mode 0700, and the Mac's key in it, when they're missing (R2.1).
// Without --live it makes no network call (R2.3), and answers within 2 s
// (N2): the Mac's probes and serve's answer share one deadline. With
// --live, each key that's set is tested with one call (R2.2). It runs no launchctl: run
// at login reads the launchd agent's plist, and counts it loaded when serve
// answers; when Homebrew's service file is there too, a warning says two
// things start serve (phase 4's R8.7). Its one launch with a word that isn't
// a constant asks the firewall about this binary, by ownPath (ADR 0023).
//
// `llm-bar doctor --json` prints a Report: {"ok", "checks": [{"id", "name",
// "ok", "detail", "fix"}]}. The ids are the Check constants. A check that
// passes with a fix is a warning: it doesn't fail the report, and the text
// marks it warn.
package doctor
