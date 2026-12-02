package repocheck

import (
	"bytes"
	"path"
	"regexp"
	"strings"
)

// privatePaths are D56's: the files and folders that never go public, so no
// public rule reads them. A folder ends with a slash.
var privatePaths = []string{
	".kiro/", "CLAUDE.md", "spikes/",
	"docs/adr/", "docs/product/", "docs/reviews/", "docs/research/", "docs/archive/",
}

// private is whether rel, a slash path from the tree's root, is under one of
// privatePaths.
func private(rel string) bool {
	for _, p := range privatePaths {
		if rel == strings.TrimSuffix(p, "/") || strings.HasSuffix(p, "/") && strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// imageExts are the images a public rule doesn't read: a picture's bytes
// aren't text, even when they happen to hold some.
var imageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".tif", ".tiff"}

// text is whether a file is text a public rule reads: not an image, and no
// NUL byte in its first 8 KB.
func text(rel string, data []byte) bool {
	for _, ext := range imageExts {
		if strings.EqualFold(path.Ext(rel), ext) {
			return false
		}
	}
	return bytes.IndexByte(data[:min(len(data), 8<<10)], 0) < 0
}

// homePath is a path under a home folder: "~/" and at least one character of
// a name, not part of a longer word or path. A "~/" with nothing after it,
// such as code that builds one, isn't a path.
var homePath = regexp.MustCompile("(?:^|[^A-Za-z0-9_./~-])(~/[A-Za-z0-9._-][^\\s\"'`<>()\\[\\]{},;|*]*)")

// homeAllowed are the user folders the docs rightly name (D57): llm-bar's
// own, launchd's, the Claude Code hook's, ESP-IDF's install, the public kit's
// board lock, and herdr's and herdr-pager's documented folders.
var homeAllowed = []string{
	"~/.config/llm-bar", "~/.local/state/llm-bar", "~/Library/LaunchAgents", "~/Library/Logs",
	"~/.claude/", "~/esp/", "~/.espressif", "~/.lcd349-board.lock",
	"~/.config/herdr/", "~/.config/herdr-pager/",
}

// LocalPaths is D57's rule (phase 4's R1.4; tasks 1.8 and 9.5): no file the
// allowlist names holds a path under a home folder but homeAllowed's, so
// nothing public points into the owner's own folders, as the runner's, a
// sibling project's or a checkout's would. Files the allowlist doesn't name
// never go public, so they aren't read, and nor are images and binary
// files. The kit's export catches a home folder's absolute paths, macOS's
// and Linux's; this catches the ones written from the home folder. Without
// a publish.allowlist, it's ErrNoAllowlist.
func LocalPaths(root string) ([]Violation, error) {
	lines, err := readAllowlist(root)
	if err != nil {
		return nil, err
	}
	var vs []Violation
	err = walk(root, func(rel string, data []byte) error {
		if !allowlisted(lines, rel) || !text(rel, data) {
			return nil
		}
		for _, m := range homePath.FindAllSubmatchIndex(data, -1) {
			p := strings.TrimRight(string(data[m[2]:m[3]]), ".:") // a sentence's end isn't the path's
			if p != "~/" && !homeOK(p) {
				vs = append(vs, Violation{rel, lineOf(data, m[2]), "names a local path, " + p + ": use a path the docs name (D57), or one under /tmp/ or a test's temp folder"})
			}
		}
		return nil
	})
	return vs, err
}

// homeOK is whether p, a ~/ path, is one of homeAllowed's or under it. A
// folder named with its slash may be named without it.
func homeOK(p string) bool {
	for _, a := range homeAllowed {
		if strings.HasPrefix(p, a) || p == strings.TrimSuffix(a, "/") {
			return true
		}
	}
	return false
}
