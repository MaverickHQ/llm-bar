package repocheck

import (
	"regexp"
	"strings"
)

var (
	sudoWord = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])sudo\s`)
	etcPath  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./~-])/etc/`)
)

// RootInstalls is the phase 4 security review's S1 rule: no public doc
// (Markdown outside privatePaths) and no file under contrib/ has a command
// that runs sudo and names /etc/. macOS's root jobs act on what /etc
// configures, and one aimed at a folder the user owns (newsyslog rotating
// serve's log) lets a process running as the user become root. A command
// continued with a backslash is read whole, at its first line.
func RootInstalls(root string) ([]Violation, error) {
	var vs []Violation
	err := walk(root, func(rel string, data []byte) error {
		if private(rel) || !text(rel, data) || !(strings.HasSuffix(rel, ".md") || strings.HasPrefix(rel, "contrib/")) {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		for i := 0; i < len(lines); i++ {
			first, cmd := i, lines[i]
			for strings.HasSuffix(strings.TrimRight(cmd, " \t"), `\`) && i+1 < len(lines) {
				i++
				cmd += "\n" + lines[i]
			}
			if sudoWord.MatchString(cmd) && etcPath.MatchString(cmd) {
				vs = append(vs, Violation{rel, first + 1, "runs sudo to put something in /etc: root acting on a path the user owns can make the user root; do it as the user (the phase 4 security review's S1)"})
			}
		}
		return nil
	})
	return vs, err
}
