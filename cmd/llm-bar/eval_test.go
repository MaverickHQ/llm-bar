package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// llmBarAt runs the CLI as a process in dir, with a temp HOME and stdin
// closed, and returns its stdout, stderr and exit code.
func llmBarAt(t *testing.T, dir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), runMainEnv+"=1", "HOME="+t.TempDir()) // R13.2
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// writeTree writes files, by their path under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, data := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestEvalCLIPrintsTheReport runs `llm-bar eval triage --pack tfl` as a
// process (S1-1, R11.2) in a tree laid out as the repository is: the
// example app, the pack's eval set, and the fake LLM's recorded answers.
//
// The set is hand-written: four cases, three of them on route 468 and one
// on 276; three expect affects_me true, and the second (stop "Elsewhere
// Road") expects false. The one recorded answer says affects_me true, with
// the line "Route 468 diverted", using 2,000 input and 100 output tokens.
// Worked by hand:
//   - the 276 case's line names 468, which isn't in its facts or its notice:
//     a grounding failure, 1 of 4, 25%. Its judgement still counts (ADR
//     0017's decision 4);
//   - the line, 18 characters, fits the board's 38: no fit failures;
//   - affects_me true agrees with the first, third and fourth, and not the
//     second: agreement 3 of 4, 75%;
//   - major beeps, as the first, third and fourth's major do, and the
//     second's minor doesn't: the beep decision agreed 3 of 4, 75%;
//   - tokens: 4 calls of 2,000 in and 100 out, 8000 in and 400 out;
//   - cost, at the example app's Opus 5.5 prices of $4 and $20 a million
//     (D10): each call $0.008 + $0.002 = $0.010, so $0.0400.
func TestEvalCLIPrintsTheReport(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	app, err := os.ReadFile("../../apps/travel-bar/llm-bar.toml")
	if err != nil {
		t.Fatal(err)
	}
	const notice468 = "NOTTINGHAM ROAD, SOUTH CROYDON: Route 468 is not serving stop 'Swan & Sugar Loaf (G)' due to emergency works."
	const notice276 = "ORDNANCE ROAD: Until 23:00 Thursday 31 December 2026, route 276 towards Newham Hospital is on diversion via Manor Road and Barking Road due to signal works at Ordnance Road. Buses are not serving the stops 'Star Lane Station/Star Primary School,' 'Exning Road' and 'Malmesbury Terrace.'"
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"apps/travel-bar/llm-bar.toml": string(app),
		"eval/sets/tfl/cases.jsonl": strings.Join([]string{
			`{"id":"001a","text":"` + notice468 + `","route":"468","profile":{"lines":["468"],"stop":"Swan & Sugar Loaf (G)","direction":""},"expect":{"affects_me":true,"severity":"major"},"reviewed":false}`,
			`{"id":"001b","text":"` + notice468 + `","route":"468","profile":{"lines":["468"],"stop":"Elsewhere Road","direction":""},"expect":{"affects_me":false,"severity":"minor"},"reviewed":false}`,
			`{"id":"002a","text":"` + notice276 + `","route":"276","profile":{"lines":["276"],"stop":"Star Lane Station/Star Primary School","direction":""},"expect":{"affects_me":true,"severity":"major"},"reviewed":false}`,
			`{"id":"003a","text":"` + notice468 + `","route":"468","profile":{"lines":["468"],"stop":"Swan & Sugar Loaf (G)","direction":"towards West Croydon"},"expect":{"affects_me":true,"severity":"major"},"reviewed":false}`,
		}, "\n") + "\n",
		"eval/sets/tfl/triage.fakellm.jsonl": `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"major","line":"Route 468 diverted"},"usage":{"input_tokens":2000,"output_tokens":100}}` + "\n",
	})

	stdout, stderr, code := llmBarAt(t, root, "eval", "triage", "--pack", "tfl")

	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q; want exit 0 and no stderr", code, stderr)
	}
	t.Logf("the report:\n%s", stdout)
	for _, want := range []string{
		"agreement 75% (3 of 4)",
		"beep decision agreed 75% (3 of 4)",
		"grounding failures 25% (1 of 4)",
		"fit failures 0% (0 of 4)",
		"tokens 8000 in, 400 out",
		"cost $0.0400",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the report doesn't say %q:\n%s", want, stdout)
		}
	}
	m := regexp.MustCompile(`p50 (\S+), p95 (\S+)`).FindStringSubmatch(stdout)
	if m == nil {
		t.Fatalf("the report has no p50 and p95 latency:\n%s", stdout)
	}
	for i, p := range []string{"p50", "p95"} {
		if _, err := time.ParseDuration(m[i+1]); err != nil {
			t.Errorf("%s %q isn't a duration: %v", p, m[i+1], err)
		}
	}
}

// TestEvalCLIExitCodes runs eval as a process (S1-1) where it can't give a
// report, and once with --answers. It exits 2 for a usage error, including
// an op with no eval, and 1 when the set or the recorded answers won't
// load, saying which on stderr. No case uses --live, which would call the
// API (R13.1).
func TestEvalCLIExitCodes(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	app, err := os.ReadFile("../../apps/travel-bar/llm-bar.toml")
	if err != nil {
		t.Fatal(err)
	}
	const answer = `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"major","line":"Route 468 diverted"}}` + "\n"
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"apps/travel-bar/llm-bar.toml": string(app),
		"eval/sets/tfl/cases.jsonl":    `{"id":"001a","text":"NOTTINGHAM ROAD, SOUTH CROYDON: Route 468 is not serving stop 'Swan & Sugar Loaf (G)' due to emergency works.","route":"468","profile":{"lines":["468"],"stop":"Swan & Sugar Loaf (G)","direction":""},"expect":{"affects_me":true,"severity":"major"},"reviewed":false}` + "\n",
		"recorded.jsonl":               answer,
	})

	for _, c := range []struct {
		args   []string
		code   int
		stderr string // a part of it; "" is none at all
		stdout string // a part of it
	}{
		{[]string{"eval"}, 2, "usage: llm-bar eval <op>", ""},
		{[]string{"eval", "--pack", "tfl", "triage"}, 2, "usage: llm-bar eval <op>", ""},
		{[]string{"eval", "triage"}, 2, "usage: llm-bar eval <op>", ""},
		{[]string{"eval", "triage", "--pack", "tfl", "extra"}, 2, "usage: llm-bar eval <op>", ""},
		{[]string{"eval", "brief", "--pack", "tfl"}, 2, `no eval for op "brief"`, ""},
		{[]string{"eval", "triage", "--pack", "nope"}, 1, "eval/sets/nope/cases.jsonl", ""},
		{[]string{"eval", "triage", "--pack", "tfl"}, 1, "the recorded answers: open eval/sets/tfl/triage.fakellm.jsonl", ""},
		{[]string{"eval", "triage", "--pack", "tfl", "--answers", "recorded.jsonl"}, 0, "", "agreement 100% (1 of 1)"},
	} {
		stdout, stderr, code := llmBarAt(t, root, c.args...)
		if code != c.code || !strings.Contains(stderr, c.stderr) || (c.stderr == "") != (stderr == "") || !strings.Contains(stdout, c.stdout) {
			t.Errorf("llm-bar %s: exit %d, stderr %q, stdout %q; want exit %d, stderr with %q, stdout with %q",
				strings.Join(c.args, " "), code, stderr, stdout, c.code, c.stderr, c.stdout)
		}
	}
}
