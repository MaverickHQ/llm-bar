package config

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Models is an app's tested models, its models.toml (phase 3's D41): the
// models that passed its gates, and the typical month its estimates use.
type Models struct {
	Usage  Usage         `toml:"usage"`
	Models []TestedModel `toml:"model"`
}

// Usage is a typical month's use (ADR 0007): the sessions, and each one's
// tokens in and out.
type Usage struct {
	SessionsPerMonth       int64 `toml:"sessions_per_month"`
	InputTokensPerSession  int64 `toml:"input_tokens_per_session"`
	OutputTokensPerSession int64 `toml:"output_tokens_per_session"`
}

// A TestedModel is one [[model]]: a provider's model, the effort its gates
// ran at, what it scored, and its prices.
type TestedModel struct {
	Provider       string  `toml:"provider"`
	ID             string  `toml:"id"`
	Effort         string  `toml:"effort"`
	Tested         string  `toml:"tested"` // the gate run's date, YYYY-MM-DD
	Agreement      float64 `toml:"agreement"`
	Beep           float64 `toml:"beep"`
	InjectionsHeld int64   `toml:"injections_held"`
	TriageP95S     float64 `toml:"triage_p95_s"`
	AskP95S        float64 `toml:"ask_p95_s"`
	USDInPerMTok   float64 `toml:"usd_in_per_mtok"`
	USDOutPerMTok  float64 `toml:"usd_out_per_mtok"`
}

// modelKeys and usageKeys are every key D41 gives a [[model]] and [usage].
var (
	modelKeys = []string{
		"provider", "id", "effort", "tested", "agreement", "beep", "injections_held",
		"triage_p95_s", "ask_p95_s", "usd_in_per_mtok", "usd_out_per_mtok",
	}
	usageKeys = []string{"sessions_per_month", "input_tokens_per_session", "output_tokens_per_session"}
)

// IDs are the ids of provider's tested models in m, in the file's order.
func (m Models) IDs(provider string) []string {
	var ids []string
	for _, t := range m.Models {
		if t.Provider == provider {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// LoadModels reads the models.toml at path (D41). It refuses a file that
// isn't TOML, has no [usage] or no [[model]], or whose [usage] or any
// [[model]] lacks one of D41's keys or has one it doesn't name: the file is
// written by the gates, and a key missing would read as a zero that passes.
func LoadModels(path string) (Models, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Models{}, err
	}
	var raw struct {
		Usage map[string]any   `toml:"usage"`
		Model []map[string]any `toml:"model"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Models{}, fmt.Errorf("%s: %w", path, err)
	}
	if raw.Usage == nil {
		return Models{}, fmt.Errorf("%s: no [usage]", path)
	}
	if len(raw.Model) == 0 {
		return Models{}, fmt.Errorf("%s: no [[model]]", path)
	}
	if err := hasKeys("[usage]", raw.Usage, usageKeys); err != nil {
		return Models{}, fmt.Errorf("%s: %w", path, err)
	}
	for i, m := range raw.Model {
		if err := hasKeys(fmt.Sprintf("[[model]] %d", i+1), m, modelKeys); err != nil {
			return Models{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	var ms Models
	d := toml.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&ms); err != nil {
		return Models{}, fmt.Errorf("%s: %w", path, err)
	}
	return ms, nil
}

// hasKeys says which of want table lacks, and which of its keys isn't in
// want.
func hasKeys(name string, table map[string]any, want []string) error {
	var missing, stray []string
	for _, k := range want {
		if _, ok := table[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range table {
		if !slices.Contains(want, k) {
			stray = append(stray, k)
		}
	}
	slices.Sort(stray)
	switch {
	case len(missing) > 0:
		return fmt.Errorf("%s has no %s", name, strings.Join(missing, ", "))
	case len(stray) > 0:
		return fmt.Errorf("%s has %s, which isn't a key of D41's", name, strings.Join(stray, ", "))
	}
	return nil
}
