package repocheck_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// TestWorkflowsPinTheirActions is R6.4's rule (phase 4's D70, seam S4-4):
// over .github/workflows/*.yml, every `uses:` is owner/repo@<40 hex> with its
// version in a comment, and every workflow sets `permissions: contents: read`
// at the top. A job may ask for more in its own permissions. A tag
// (actions/checkout@v4), a short SHA, a pin with no version comment, a local
// action and a docker image are each refused, and so are a workflow with no
// permissions at the top, one whose permissions there leave out contents:
// read, and one that grants a write there, in a block or in flow form. Text
// in a run step that only mentions uses: isn't a uses:, and files that aren't
// workflows aren't read. The repository's own workflows pass, and ci.yml is
// among them.
func TestWorkflowsPinTheirActions(t *testing.T) {
	const (
		checkout = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1"
		setupGo  = "actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e"
	)
	check(t, repocheck.WorkflowPins, map[string]string{
		".github/workflows/good.yml": `name: good
on:
  push:
# The top grants reading only.
permissions:
  # the checkout
  contents: read # nothing more
jobs:
  build:
    runs-on: ubuntu-24.04
    permissions:
      contents: write # a job may need more
    steps:
      - uses: ` + checkout + `
      - name: Go
        uses: "` + setupGo + `" # v7.0.0
      - run: echo "uses: actions/checkout@v4"
  reuse:
    uses: owner/repo/.github/workflows/w.yml@0123456789abcdef0123456789abcdef01234567 # 1.2.3
`,
		".github/workflows/flow.yml": `name: flow
on: push
permissions: { contents: read }
jobs: {}
`,
		".github/workflows/tags.yml": `name: tags
on: push
permissions:
  contents: read
jobs:
  build:
    runs-on: macos-15
    steps:
      - uses: actions/checkout@v4
      - uses: ` + setupGo + `
      - uses: actions/cache@b7ad1dad # v4.0.0
      - uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # pinned
      - uses: ./.github/actions/local
      - uses: docker://alpine:3.20
`,
		".github/workflows/noperms.yml": `name: noperms
on: push
jobs:
  build:
    runs-on: ubuntu-24.04
    permissions:
      contents: read
    steps:
      - uses: ` + checkout + `
`,
		".github/workflows/writes.yml": `name: writes
on: push
permissions:
  contents: write
  id-token: write
  actions: read
jobs: {}
`,
		".github/workflows/readall.yml": `name: readall
on: push
permissions: read-all
jobs: {}
`,
		".github/workflows/nocontents.yml": `name: nocontents
on: push
# Reading only, but not the contents.
permissions:
  actions: read
jobs: {}
`,
		".github/workflows/flowwrite.yml": `name: flowwrite
on: push
permissions: { contents: read, packages: write }
jobs: {}
`,
		".github/workflows/other.yaml": `name: other
on: push
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-24.04
    steps:
      - uses: actions/checkout@main
`,
		// Not workflows: not read.
		".github/dependabot.yml":          "uses: actions/checkout@v4\n",
		".github/workflows/README.md":     "uses: actions/checkout@v4\n",
		".github/workflows/old/ci.yml":    "uses: actions/checkout@v4\n",
		".github/actions/x/action.yml":    "runs:\n  steps:\n    - uses: actions/checkout@v4\n",
		"docs/example-workflow.yml":       "uses: actions/checkout@v4\n",
		"reference/.github/workflows.yml": "uses: actions/checkout@v4\n",
	}, []string{
		".github/workflows/tags.yml:9",
		".github/workflows/tags.yml:10",
		".github/workflows/tags.yml:11",
		".github/workflows/tags.yml:12",
		".github/workflows/tags.yml:13",
		".github/workflows/tags.yml:14",
		".github/workflows/noperms.yml:1",
		".github/workflows/writes.yml:4",
		".github/workflows/writes.yml:5",
		".github/workflows/readall.yml:3",
		".github/workflows/nocontents.yml:4",
		".github/workflows/flowwrite.yml:3",
		".github/workflows/other.yaml:9",
	})
	if _, err := os.Stat(filepath.Join(repo, ".github", "workflows", "ci.yml")); err != nil {
		t.Errorf("the repository has no CI workflow: %v", err)
	}
}

// TestDependabotChecksWeekly is R6.6's rule (phase 4's D70, seam S4-4):
// .github/dependabot.yml has an update for gomod at / and one for
// github-actions at /, and every update is weekly, grouped, with a cooldown
// of 7 days. On the planted file: a daily schedule, a 3-day cooldown and no
// groups on the actions' update, no cooldown on npm's, no schedule on
// docker's, and gomod only at /bridge, so none at /. Its gomod update at
// /bridge is fine, quoted values and comments included. With no file at all,
// the rule says so, and a file whose updates list is empty is refused.
func TestDependabotChecksWeekly(t *testing.T) {
	check(t, repocheck.DependabotUpdates, map[string]string{
		".github/dependabot.yml": `# Notices only.
version: 2
updates:
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: daily
    cooldown:
      default-days: 3
  - package-ecosystem: "gomod" # the bridge's
    directory: "/bridge"
    schedule:
      interval: weekly
    # A week for a bad release to be found.
    cooldown:
      default-days: 7
    groups:
      golang-x:
        patterns:
          - "golang.org/x/*"
  - package-ecosystem: npm
    directory: /internal/setup/web
    schedule:
      interval: weekly
    groups:
      all:
        patterns: ["*"]
  - package-ecosystem: docker
    directory: /
    cooldown:
      default-days: 7
    groups:
      images:
        patterns: ["*"]
`,
		// Not Dependabot's file: not read.
		".github/workflows/dependabot.yml": "updates: []\n",
	}, []string{
		".github/dependabot.yml:3",
		".github/dependabot.yml:4",
		".github/dependabot.yml:7",
		".github/dependabot.yml:9",
		".github/dependabot.yml:21",
		".github/dependabot.yml:28",
	})
	vs, err := repocheck.DependabotUpdates(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := where(vs); !slices.Equal(got, []string{".github/dependabot.yml:0"}) {
		t.Errorf("with no dependabot.yml, the rule found %q; want it named", got)
	}
	vs, err = repocheck.DependabotUpdates(plant(t, map[string]string{
		".github/dependabot.yml": "version: 2\nupdates: []\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) == 0 {
		t.Error("a dependabot.yml with no updates passed; want it refused")
	}
}
