package main

import (
	"strings"
	"testing"
)

// deniedHeader heads check's note of the processors that take a denied
// source's text (the security review's S2).
const deniedHeader = "Processors on a source with llm = \"deny\": no op is given its text, so their templates word their cards:"

// TestCheckWarnsOfOpsOnADeniedSource is the security review's S2, at check
// (seam S1-1; R2.8): a pack's processor may propose an op, so one taking a
// source with llm = "deny" is noted, as serve words its cards by their
// templates. A core processor proposes none, so digest on a private source,
// as the example app's agents, isn't. The note isn't a problem: check still
// exits 0.
func TestCheckWarnsOfOpsOnADeniedSource(t *testing.T) {
	app := writeApp(t, `[app]
name = "demo"

[sources.notes]
pack = "demo.notes"

[sources.feed]
pack  = "demo.feed"
every = "5m"

[[processors]]
use  = "demo.step"
from = "feed"

[[processors]]
use  = "demo.step"
from = "notes"

[[processors]]
use      = "digest"
from     = "notes"
window   = "2m"
template = "demo.entry"

[ops.triage]
model = "claude-haiku-5-5"

[prices.claude-haiku-5-5]
input  = 1.0
output = 5.0
`)
	stdout, stderr, code := llmBar(t, "check", "-c", app)
	if code != 0 || stderr != "" {
		t.Fatalf("check: exit %d, stdout %q, stderr %q; want exit 0", code, stdout, stderr)
	}
	noted := section(t, stdout, deniedHeader)
	if rest, ok := noted["processors[1]"]; !ok || !strings.Contains(rest, "demo.step") || !strings.Contains(rest, `"notes"`) {
		t.Errorf("the second processor, demo.step on notes (llm = \"deny\"), isn't noted as processors[1]:\n%s", stdout)
	}
	for _, p := range []string{"processors[0]", "processors[2]"} {
		if _, ok := noted[p]; ok {
			t.Errorf("%s is noted: it takes an allowed source, or is a core processor:\n%s", p, stdout)
		}
	}
}

// TestCheckNotesNothingOnTheShippedApp: travel-bar's only denied source,
// agents, is taken by digest alone, so check notes nothing.
func TestCheckNotesNothingOnTheShippedApp(t *testing.T) {
	app := writeApp(t, `[app]
name = "demo"

[sources.notes]
pack = "demo.notes"

[[processors]]
use      = "digest"
from     = "notes"
window   = "2m"
template = "demo.entry"
`)
	stdout, _, code := llmBar(t, "check", "-c", app)
	if code != 0 || strings.Contains(stdout, deniedHeader) {
		t.Errorf("check: exit %d, stdout %q; want exit 0 and no note of denied sources", code, stdout)
	}
}
