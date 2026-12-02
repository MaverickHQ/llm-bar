// Package agents is the agents pack: notices from local processes, such as a
// coding agent finishing, pushed with llm-bar notify (R10.2, R10.3).
package agents

import (
	"fmt"

	"github.com/MaverickHQ/llm-bar/kit"
)

// Register registers the pack's sources and templates (R10.4).
//
// Its one source, agents.notify, is a push source. Any process running as
// the owner can post to it, so its cards never interrupt (ceiling show), and
// its text stays on the Mac unless the app opts in with llm = "allow"
// (R10.3, design §Threat notes).
func Register(r *kit.Registry) {
	r.AddSource("agents.notify", kit.SourceDef{
		Kind:        kit.KindPush,
		Ceiling:     kit.Show,
		Sensitivity: kit.Private,
		LLM:         kit.LLMDeny,
	})
	r.AddTemplate("agents.notice", notice{})
}

// notice words a notice card: one notice shows its text, and the core's
// digest of N notices, a candidate with the fact n, reads "N agents done"
// (R3.6). A digest of one notice is that notice.
type notice struct{}

func (notice) Type() string { return kit.CardNotice }

func (notice) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	if n, ok := count(c.Facts["n"]); ok && n > 1 {
		return []string{fmt.Sprintf("%d agents done", n)}, nil
	}
	return []string{c.Text}, nil
}

// count reads the digest's n as an integer, however it was decoded.
func count(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	}
	return 0, false
}
