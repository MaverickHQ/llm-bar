// Package health is the skill's example pack: the health checks of your own
// services, from a JSON endpoint such as {"service": "api", "checks":
// [{"name": "db", "ok": true, "latency_ms": 12}, …]}.
//
// It's written as packs/health/ would be. Copy it there to start a pack of
// your own, and add health.Register to cmd/llm-bar/packs.go.
package health

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// DefaultBaseURL is where the service answers when a source sets no
// base_url. Tests set base_url to fixturesrv's URL. A pack whose default is
// a public API keeps it in defaults.go, the one file the repository check
// lets name a live host.
const DefaultBaseURL = "http://127.0.0.1:8080"

// Register adds everything the pack has to r, in one call (R10.4).
func Register(r *kit.Registry) {
	s := &settings{base: DefaultBaseURL}
	// Error text from your own services is yours: private, so it stays off
	// the LLM API unless the app sets llm = "allow".
	r.AddSource("health.checks", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Private, LLM: kit.LLMDeny,
		Poll: s.newChecks,
	})
	r.AddProcessor("health.down", newDown)
	r.AddTemplate("health.board", board{})
	r.AddTool("health.checks", checksTool{s})
	// No credit: the data is your own. A provider whose licence requires one
	// gets it here, and the device shows it after each setup:
	//   r.AddCredit("health", "Data from Example Status")
}

// settings is what the pack's tools share with its sources: the base URL
// the app gave the last source made, so ask's tool reads the same service.
type settings struct {
	mu   sync.Mutex
	base string
}

func (s *settings) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base
}

// checks is the health.checks poll source. The runtime does the timing
// (every, Cache-Control max-age, 429 with Retry-After); a Poll only says
// what to fetch and how to read it.
type checks struct{ base string }

// newChecks makes a source from its [sources.<name>] table. A bad setting is
// a *kit.FieldError, so check names its line. secrets is the pack's table in
// secrets.toml: never log or print it.
func (s *settings) newChecks(p kit.Params, secrets map[string]string) (kit.Poll, error) {
	base := DefaultBaseURL
	if p.Has("base_url") {
		v, err := p.String("base_url")
		if err != nil {
			return nil, err
		}
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, &kit.FieldError{Field: "base_url", Err: fmt.Errorf("want an http or https URL: %q", v)}
		}
		base = strings.TrimRight(v, "/")
	}
	s.mu.Lock()
	s.base = base
	s.mu.Unlock()
	return checks{base}, nil
}

func (c checks) Request(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/health", nil)
}

// report is the service's answer.
type report struct {
	Service string `json:"service"`
	Checks  []struct {
		Name      string `json:"name"`
		OK        bool   `json:"ok"`
		LatencyMS int64  `json:"latency_ms"`
		Error     string `json:"error"`
	} `json:"checks"`
}

// Decode gives one signal per check. The parsed values are facts: trusted,
// and the only numbers an op may show. The error message is text: untrusted,
// never an instruction.
func (c checks) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var r report
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("health.checks: %w", err)
	}
	sigs := make([]kit.Signal, 0, len(r.Checks))
	for _, ch := range r.Checks {
		sigs = append(sigs, kit.Signal{
			Kind: "health.check",
			Key:  "health:" + r.Service + ":" + ch.Name,
			At:   at,
			// Expires left zero: the app's policy.expire applies.
			Sensitivity: kit.Private,
			Facts:       map[string]any{"service": r.Service, "name": ch.Name, "ok": ch.OK, "latency_ms": ch.LatencyMS},
			Text:        ch.Error,
		})
	}
	return sigs, nil
}

// down is health.down: it proposes a card for a check once it has failed
// `after` polls in a row (default 2), so one blip never shows.
type down struct {
	after int64

	mu      sync.Mutex
	failing map[string]int64 // by signal key
}

func newDown(p kit.Params) (kit.Processor, error) {
	d := &down{after: 2, failing: map[string]int64{}}
	if p.Has("after") {
		n, err := p.Int("after")
		if err != nil {
			return nil, err
		}
		if n < 1 {
			return nil, &kit.FieldError{Field: "after", Err: fmt.Errorf("want at least 1: %d", n)}
		}
		d.after = n
	}
	return d, nil
}

func (d *down) Name() string { return "health.down" }

func (d *down) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if s.Kind != "health.check" {
		return nil, nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ok, _ := s.Facts["ok"].(bool); ok {
		delete(d.failing, s.Key)
		return nil, nil, nil
	}
	d.failing[s.Key]++
	n := d.failing[s.Key]
	if n < d.after {
		return nil, nil, nil
	}
	facts := map[string]any{"failing_polls": n}
	for k, v := range s.Facts {
		facts[k] = v
	}
	// The class proposed is show. The app's policy may raise it, and the
	// router lowers anything above the source's ceiling.
	return nil, []kit.Candidate{{
		Key: s.Key, Source: s.Source, Template: "health.board", Class: kit.Show,
		Facts: facts, Text: s.Text,
	}}, nil
}

// OnVerb answers the pager's buttons. health.down offers no actions.
func (d *down) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// board is health.board: a down check's board row, from facts only, such as
// "api queue down, 3 polls". Keep a template's lines short: the device
// announces its characters per line in its caps (travel-bar's: 38).
type board struct{}

func (board) Type() string { return kit.CardBoard }

func (board) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	service, _ := c.Facts["service"].(string)
	name, _ := c.Facts["name"].(string)
	n, _ := c.Facts["failing_polls"].(int64)
	return []string{fmt.Sprintf("%s %s down, %d polls", service, name, n)}, nil
}

// checksTool is ask's read-only tool: a GET of the service's checks (R7.4).
// A tool never writes.
type checksTool struct{ s *settings }

func (checksTool) Name() string { return "checks" }

func (checksTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}

func (t checksTool) Call(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.s.get()+"/health", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", kit.UserAgent()) // some APIs refuse Go's own
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checks: %s", resp.Status)
	}
	var r report
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("checks: %w", err)
	}
	return json.Marshal(r)
}
