package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
)

// pluginRoot is the repository's root, from this package's folder.
var pluginRoot = filepath.Join("..", "..")

// TestPluginNamesRealCommands checks the Claude Code plugin (S4-5, R9.1,
// R9.3, R9.4; design D68):
//   - .claude-plugin/marketplace.json is named llm-bar, so
//     /plugin install llm-bar@llm-bar works, and lists one plugin, llm-bar,
//     at ./plugin;
//   - plugin/.claude-plugin/plugin.json describes it, at the version the
//     binary and firmware ship (device.Version, PROJECT_VER);
//   - neither file, nor the plugin's folder, gives a hook or an MCP server,
//     so installing the plugin runs nothing;
//   - each skill is plugin/skills/<name>/SKILL.md, named as its folder;
//   - every llm-bar command a skill's code names (an inline code span or a
//     line of a fenced block) is one llm-bar help lists, with its
//     subcommand and flags. Prose such as "llm-bar is a dev kit" isn't a
//     command, and nor is a log line's prefix, "llm-bar serve: profile …".
func TestPluginNamesRealCommands(t *testing.T) {
	stdout, stderr, code := llmBar(t, "help")
	if code != 0 || stderr != "" {
		t.Fatalf("help: exit %d, stderr %q", code, stderr)
	}
	help := helpSynopses(stdout)
	if len(help) == 0 {
		t.Fatalf("help lists no command:\n%s", stdout)
	}

	t.Run("the checker", func(t *testing.T) {
		for _, c := range []struct {
			md   string
			seen int // how many invocations it finds
			bad  int // how many of those it refuses
		}{
			{"Run `llm-bar doctor --json`, then `llm-bar setup`.", 2, 0},
			{"llm-bar is a dev kit, and llm-bar setup in prose isn't code.", 0, 0},
			{"`apps/travel-bar/llm-bar.toml`, `cmd/llm-bar/packs.go`, `brew install maverickhq/tap/llm-bar`", 0, 0},
			{"`llm-bar frobnicate`", 1, 1},
			{"`llm-bar doctor --fix`", 1, 1},
			{"`llm-bar key show tfl`", 1, 1},
			{"`printf '%s\\n' \"$KEY\" | llm-bar key set tfl`", 1, 0},
			{"```sh\nllm-bar check -c <app.toml> [--profile <file>]   # one line each\nbin/llm-bar setup\n```", 2, 0},
			{"```sh\nbrew services start llm-bar\nllm-bar sertup\n```", 1, 1},
			{"`llm-bar --version`", 1, 0},
			{"Its log says `llm-bar serve: profile <path>`.", 0, 0},
		} {
			seen, bad := skillCommands(help, c.md)
			if len(seen) != c.seen || len(bad) != c.bad {
				t.Errorf("%q: found %q and refused %q; want %d found and %d refused", c.md, seen, bad, c.seen, c.bad)
			}
		}
	})

	var market struct {
		Name    string           `json:"name"`
		Plugins []map[string]any `json:"plugins"`
	}
	pluginReadJSON(t, filepath.Join(pluginRoot, ".claude-plugin", "marketplace.json"), &market)
	if market.Name != "llm-bar" {
		t.Errorf("marketplace.json: name %q; want %q, for /plugin install llm-bar@llm-bar", market.Name, "llm-bar")
	}
	if len(market.Plugins) != 1 {
		t.Fatalf("marketplace.json: %d plugins; want one, llm-bar", len(market.Plugins))
	}
	entry := market.Plugins[0]
	if entry["name"] != "llm-bar" || entry["source"] != "./plugin" {
		t.Errorf("marketplace.json: plugin %v at %v; want llm-bar at ./plugin", entry["name"], entry["source"])
	}

	var manifest map[string]any
	pluginReadJSON(t, filepath.Join(pluginRoot, "plugin", ".claude-plugin", "plugin.json"), &manifest)
	if manifest["name"] != "llm-bar" {
		t.Errorf("plugin.json: name %v; want llm-bar", manifest["name"])
	}
	if manifest["version"] != device.Version() {
		t.Errorf("plugin.json: version %v; want %s, the version it ships with", manifest["version"], device.Version())
	}
	if d, _ := manifest["description"].(string); d == "" {
		t.Error("plugin.json: no description")
	}

	for where, m := range map[string]map[string]any{"marketplace.json's plugin": entry, "plugin.json": manifest} {
		for _, key := range []string{"hooks", "mcpServers"} {
			if _, ok := m[key]; ok {
				t.Errorf("%s gives %s: the plugin installs no hook and no MCP server (R9.3)", where, key)
			}
		}
	}
	for _, p := range []string{"hooks", ".mcp.json"} {
		if _, err := os.Stat(filepath.Join(pluginRoot, "plugin", p)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("plugin/%s exists: the plugin installs no hook and no MCP server (R9.3)", p)
		}
	}

	skills, err := filepath.Glob(filepath.Join(pluginRoot, "plugin", "skills", "*", "SKILL.md"))
	if err != nil || len(skills) == 0 {
		t.Fatalf("no plugin/skills/*/SKILL.md (%v)", err)
	}
	for _, path := range skills {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(pluginRoot, path)
		name, desc := skillFrontmatter(string(b))
		if folder := filepath.Base(filepath.Dir(path)); name != folder || desc == "" {
			t.Errorf("%s: name %q and description %q; want the folder's name, %q, and a description", rel, name, desc, folder)
		}
		seen, bad := skillCommands(help, string(b))
		t.Logf("%s names %d llm-bar invocations", rel, len(seen))
		if len(seen) == 0 {
			t.Errorf("%s names no llm-bar command in its code, so this test checks nothing there", rel)
		}
		for _, problem := range bad {
			t.Errorf("%s: %s", rel, problem)
		}
	}
}

// pluginReadJSON reads path's JSON into v, or fails the test.
func pluginReadJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// skillFrontmatter returns a SKILL.md's name and description.
func skillFrontmatter(md string) (name, desc string) {
	head, ok := strings.CutPrefix(md, "---\n")
	if !ok {
		return "", ""
	}
	head, _, _ = strings.Cut(head, "\n---\n")
	for _, line := range strings.Split(head, "\n") {
		if v, ok := strings.CutPrefix(line, "name:"); ok {
			name = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "description:"); ok {
			desc = strings.TrimSpace(v)
		}
	}
	return name, desc
}

// helpSynopses gives each command help lists, with the words of each of its
// synopses: "key" has [key set [-c <app.toml>] <name>], [key list …] and
// [key rm …]; "--version" has [--version].
func helpSynopses(help string) map[string][][]string {
	out := map[string][][]string{}
	for _, m := range regexp.MustCompile(`(?m)^  llm-bar (.+)$`).FindAllStringSubmatch(help, -1) {
		words := strings.Fields(m[1])
		out[words[0]] = append(out[words[0]], words)
	}
	return out
}

var (
	skillInlineCode = regexp.MustCompile("`([^`\n]+)`")
	skillShellOps   = regexp.MustCompile(`\|\||&&|[|;]`)
	// An invocation: llm-bar as a word or a path's last part, then words.
	skillInvocation = regexp.MustCompile(`(?:^|[ \t/])llm-bar[ \t]+(\S.*)$`)
	skillSubcommand = regexp.MustCompile(`^[a-z]+$`)
	skillFlag       = regexp.MustCompile(`^--?[A-Za-z][\w-]*`)
)

// skillCommands finds each llm-bar invocation in md's code, and returns
// them, and a line for each that help doesn't list: an unknown command, an
// unknown subcommand of one that has them (key, devices), or a flag that
// none of the command's synopses gives.
func skillCommands(help map[string][][]string, md string) (seen, bad []string) {
	for _, c := range skillCode(md) {
		c, _, _ = strings.Cut(c, " #") // a shell comment
		for _, part := range skillShellOps.Split(c, -1) {
			m := skillInvocation.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				continue
			}
			words := strings.Fields(m[1])
			if strings.HasSuffix(words[0], ":") {
				continue // a log or error line's prefix, "llm-bar serve: profile …"
			}
			seen = append(seen, "llm-bar "+strings.Join(words, " "))
			if problem := skillInvocationProblem(help, words); problem != "" {
				bad = append(bad, "llm-bar "+strings.Join(words, " ")+": "+problem)
			}
		}
	}
	return seen, bad
}

// skillCode is md's code: each line of a fenced block, and each inline code
// span outside one.
func skillCode(md string) []string {
	var code []string
	fenced := false
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			code = append(code, line)
			continue
		}
		for _, m := range skillInlineCode.FindAllStringSubmatch(line, -1) {
			code = append(code, m[1])
		}
	}
	return code
}

// helpSubcommands is the second word of each of a command's synopses when
// every one has a literal subcommand there, as key's and devices' do; nil
// when any hasn't, as eval's <op> or status's [--json].
func helpSubcommands(synopses [][]string) []string {
	var subs []string
	for _, s := range synopses {
		if len(s) < 2 || !skillSubcommand.MatchString(s[1]) {
			return nil
		}
		subs = append(subs, s[1])
	}
	return subs
}

// skillInvocationProblem says what help doesn't list in one invocation's words,
// or "" when it lists them all.
func skillInvocationProblem(help map[string][][]string, words []string) string {
	synopses, ok := help[words[0]]
	if !ok {
		return "llm-bar help lists no command " + words[0]
	}
	if subs := helpSubcommands(synopses); subs != nil {
		if len(words) < 2 || !slices.Contains(subs, words[1]) {
			return words[0] + "'s subcommands are " + strings.Join(subs, ", ")
		}
		synopses = slices.DeleteFunc(slices.Clone(synopses), func(s []string) bool { return s[1] != words[1] })
	}
	given := map[string]bool{}
	for _, s := range synopses {
		for _, w := range s {
			if f := skillFlag.FindString(strings.TrimLeft(w, "[")); f != "" {
				given[f] = true
			}
		}
	}
	for _, w := range words[1:] {
		if f := skillFlag.FindString(strings.TrimLeft(w, "[")); f != "" && !given[f] {
			return "its help gives no flag " + f
		}
	}
	return ""
}
