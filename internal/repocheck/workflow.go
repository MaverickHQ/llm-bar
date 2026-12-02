package repocheck

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The workflows' lines, read as text: the checks are line-shaped, so the
// module needs no YAML parser (phase 4's 0.2).
var (
	// usesLine is a step's or a job's uses:, with what follows it.
	usesLine = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*(.*)$`)
	// pinned is owner/repo, or a path in it, at a full commit SHA.
	pinned = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(?:/[^@\s]+)?@[0-9a-f]{40}$`)
	// versionComment is the release the SHA is, as a comment: # v7.0.1.
	versionComment = regexp.MustCompile(`^\s+#\s*v?[0-9]+(?:\.[0-9]+)*\b`)
	// topKey is a key at the top of a workflow, with its inline value.
	topKey = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):\s*(.*)$`)
	// entry is a permission and its level.
	entry = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)\s*:\s*([A-Za-z-]+)$`)
)

// WorkflowPins is R6.4's rule (phase 4's D70, seam S4-4), over
// .github/workflows/*.yml (and *.yaml): every `uses:` names owner/repo@<40
// hex> with its version in a comment, and every workflow sets `permissions:
// contents: read` at the top, granting nothing more there. A job may ask for
// more in its own permissions.
func WorkflowPins(root string) ([]Violation, error) {
	var files []string
	for _, ext := range []string{"*.yml", "*.yaml"} {
		found, err := filepath.Glob(filepath.Join(root, ".github", "workflows", ext))
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
	}
	slices.Sort(files)
	var vs []Violation
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		vs = append(vs, workflowViolations(filepath.ToSlash(rel), string(data))...)
	}
	return vs, nil
}

// workflowViolations is what breaks the rule in one workflow, named rel.
func workflowViolations(rel, text string) []Violation {
	var vs []Violation
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		m := usesLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ref, rest := splitRef(m[1])
		switch {
		case !pinned.MatchString(ref):
			vs = append(vs, Violation{rel, i + 1, fmt.Sprintf("uses %q: pin owner/repo@<40-hex commit SHA>", ref)})
		case !versionComment.MatchString(rest):
			vs = append(vs, Violation{rel, i + 1, fmt.Sprintf("uses %q: name its version in a comment, as # v1.2.3", ref)})
		}
	}
	return append(vs, topPermissions(rel, lines)...)
}

// splitRef parses a uses: value into the action's reference, unquoted, and
// what follows it on the line.
func splitRef(value string) (ref, rest string) {
	if value != "" && (value[0] == '"' || value[0] == '\'') {
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			return value[1 : end+1], value[end+2:]
		}
	}
	end := strings.IndexAny(value, " \t")
	if end < 0 {
		return value, ""
	}
	return value[:end], value[end:]
}

// topPermissions checks the workflow's own permissions: key, at the top.
func topPermissions(rel string, lines []string) []Violation {
	for i, line := range lines {
		m := topKey.FindStringSubmatch(line)
		if m == nil || m[1] != "permissions" {
			continue
		}
		at := i + 1
		inline := stripComment(m[2])
		var entries []permission
		switch {
		case strings.HasPrefix(inline, "{") && strings.HasSuffix(inline, "}"):
			for part := range strings.SplitSeq(strings.Trim(inline, "{}"), ",") {
				if part = strings.TrimSpace(part); part != "" {
					entries = append(entries, permission{part, at})
				}
			}
		case inline != "":
			return []Violation{{rel, at, fmt.Sprintf("permissions: %s at the top; want contents: read", inline)}}
		default:
			for j := i + 1; j < len(lines); j++ {
				body := strings.TrimSpace(lines[j])
				if body == "" || strings.HasPrefix(body, "#") {
					continue
				}
				if lines[j][0] != ' ' && lines[j][0] != '\t' {
					break
				}
				entries = append(entries, permission{stripComment(body), j + 1})
			}
		}
		return permissionViolations(rel, at, entries)
	}
	return []Violation{{rel, 1, "no permissions: at the top; set contents: read"}}
}

// A permission is one line of a permissions: block, and where it is.
type permission struct {
	text string
	line int
}

// permissionViolations checks the top's permissions, the block at line at:
// contents is read, and nothing else is more than read.
func permissionViolations(rel string, at int, entries []permission) []Violation {
	var vs []Violation
	contents := false
	for _, p := range entries {
		m := entry.FindStringSubmatch(p.text)
		switch {
		case m == nil:
			vs = append(vs, Violation{rel, p.line, fmt.Sprintf("permission %q isn't scope: level", p.text)})
		case m[1] == "contents":
			contents = true
			if m[2] != "read" {
				vs = append(vs, Violation{rel, p.line, fmt.Sprintf("contents: %s at the top; want read, and more only in the job that needs it", m[2])})
			}
		case m[2] != "read" && m[2] != "none":
			vs = append(vs, Violation{rel, p.line, fmt.Sprintf("%s: %s at the top; grant it only in the job that needs it", m[1], m[2])})
		}
	}
	if !contents {
		vs = append(vs, Violation{rel, at, "permissions: at the top lacks contents: read"})
	}
	return vs
}

// dependabotFile is Dependabot's configuration, from the tree's root.
const dependabotFile = ".github/dependabot.yml"

// The updates Dependabot must make (R6.6): each ecosystem at its directory.
var wantUpdates = [][2]string{{"gomod", "/"}, {"github-actions", "/"}}

// DependabotUpdates is R6.6's rule (phase 4's D70, seam S4-4), over
// .github/dependabot.yml: an update for gomod at / and one for
// github-actions at /, and every update weekly, grouped, with a cooldown of
// 7 days. With no file, it names the file at line 0.
func DependabotUpdates(root string) ([]Violation, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dependabotFile)))
	if errors.Is(err, fs.ErrNotExist) {
		return []Violation{{dependabotFile, 0, "no Dependabot configuration"}}, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	at, updates := dependabotEntries(lines)
	if at == 0 {
		return []Violation{{dependabotFile, 1, "no updates: at the top"}}, nil
	}
	var vs []Violation
	for _, want := range wantUpdates {
		if !slices.ContainsFunc(updates, func(u update) bool {
			return u.keys["package-ecosystem"].value == want[0] && u.keys["directory"].value == want[1]
		}) {
			vs = append(vs, Violation{dependabotFile, at, fmt.Sprintf("no %s update at %s", want[0], want[1])})
		}
	}
	for _, u := range updates {
		name := u.keys["package-ecosystem"].value
		if k, ok := u.keys["schedule.interval"]; !ok {
			vs = append(vs, Violation{dependabotFile, u.line, name + " has no schedule; want weekly"})
		} else if k.value != "weekly" {
			vs = append(vs, Violation{dependabotFile, k.line, fmt.Sprintf("%s is checked %s; want weekly", name, k.value)})
		}
		if k, ok := u.keys["cooldown.default-days"]; !ok {
			vs = append(vs, Violation{dependabotFile, u.line, name + " has no cooldown; want default-days: 7"})
		} else if k.value != "7" {
			vs = append(vs, Violation{dependabotFile, k.line, fmt.Sprintf("%s's cooldown is %s days; want 7", name, k.value)})
		}
		if !u.grouped() {
			vs = append(vs, Violation{dependabotFile, u.line, name + " has no groups; want its updates grouped"})
		}
	}
	return vs, nil
}

// An update is one entry of dependabot.yml's updates: list, at its line,
// with its keys by dotted path ("schedule.interval").
type update struct {
	line int
	keys map[string]valueAt
}

// A valueAt is a key's value, unquoted, and its line.
type valueAt struct {
	value string
	line  int
}

// grouped is whether the update has a group with patterns.
func (u update) grouped() bool {
	for path := range u.keys {
		if strings.HasPrefix(path, "groups.") && strings.HasSuffix(path, ".patterns") {
			return true
		}
	}
	return false
}

var (
	// listItem is an entry of a list, with what follows its dash.
	listItem = regexp.MustCompile(`^(\s*)-\s+(.*)$`)
	// mapKey is a key of a block mapping, with its inline value.
	mapKey = regexp.MustCompile(`^(\s*)([A-Za-z0-9_-]+):(?:\s+(.*))?$`)
)

// dependabotEntries reads the top-level updates: list as text: its line
// (0 if there's none) and its entries.
func dependabotEntries(lines []string) (int, []update) {
	at := slices.IndexFunc(lines, func(l string) bool {
		m := topKey.FindStringSubmatch(l)
		return m != nil && m[1] == "updates" && stripComment(m[2]) == ""
	})
	if at < 0 {
		return 0, nil
	}
	var (
		updates []update
		indent  = -1  // the entries' dashes
		stack   []key // the keys the line is under, outermost first
	)
	for i := at + 1; i < len(lines); i++ {
		line := lines[i]
		body := strings.TrimSpace(line)
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			break
		}
		if m := listItem.FindStringSubmatch(line); m != nil && (indent < 0 || len(m[1]) == indent) {
			indent = len(m[1])
			updates = append(updates, update{line: i + 1, keys: map[string]valueAt{}})
			stack = stack[:0]
			line = strings.Repeat(" ", indent+2) + m[2]
		}
		m := mapKey.FindStringSubmatch(line)
		if m == nil || len(updates) == 0 {
			continue
		}
		depth := len(m[1])
		for len(stack) > 0 && stack[len(stack)-1].indent >= depth {
			stack = stack[:len(stack)-1]
		}
		path := m[2]
		for j := len(stack) - 1; j >= 0; j-- {
			path = stack[j].name + "." + path
		}
		value := strings.Trim(stripComment(m[3]), `"'`)
		updates[len(updates)-1].keys[path] = valueAt{value, i + 1}
		stack = append(stack, key{depth, m[2]})
	}
	return at + 1, updates
}

// A key is a mapping's key and how far it's indented.
type key struct {
	indent int
	name   string
}

// stripComment is s without a trailing YAML comment, trimmed.
func stripComment(s string) string {
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	if strings.HasPrefix(s, "#") {
		return ""
	}
	return strings.TrimSpace(s)
}
