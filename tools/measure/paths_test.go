package measure

import "testing"

// TestBoardChecksNeedTheirPaths (phase 4's D72, task 1.8): the board's checks
// have no default for the fixed binary or their output folder, since any
// default would name one Mac's own folders. With LLMBAR_BOARD=1, Require
// fails a check, naming each of LLMBAR_SERVE_BIN and LLMBAR_MEASURE_OUT that
// isn't set; this is the list it names.
func TestBoardChecksNeedTheirPaths(t *testing.T) {
	const bin, out = "/tmp/llm-bar-test/bin/llm-bar", "/tmp/llm-bar-test/out"
	for _, c := range []struct {
		serve, out, want string
	}{
		{"", "", "LLMBAR_SERVE_BIN and LLMBAR_MEASURE_OUT"},
		{bin, "", "LLMBAR_MEASURE_OUT"},
		{"", out, "LLMBAR_SERVE_BIN"},
		{bin, out, ""},
	} {
		t.Setenv("LLMBAR_SERVE_BIN", c.serve)
		t.Setenv("LLMBAR_MEASURE_OUT", c.out)
		if got := unsetPaths(); got != c.want {
			t.Errorf("with LLMBAR_SERVE_BIN %q and LLMBAR_MEASURE_OUT %q, the unset ones are %q; want %q", c.serve, c.out, got, c.want)
		}
	}
}
