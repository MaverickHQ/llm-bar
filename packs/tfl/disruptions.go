package tfl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A disruption is one entry of /Line/{ids}/Disruption: the fields the pack
// uses. TfL's affectedRoutes and affectedStops are left out: they were empty
// in every bus disruption recorded (R3.4).
type disruption struct {
	Category    string `json:"category"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Created     string `json:"created"`
	LastUpdate  string `json:"lastUpdate"`
}

// disruptions is the tfl.disruptions poll source: the disruptions on the
// profile's lines, in one request (R3.4). With tube_lines, the profile's
// (phase 2's R4.2), it asks for those too, after its lines, so the app's
// policy for disruptions holds for both; with tube_station, the owner's
// station is a fact of each disruption, for triage.
type disruptions struct {
	base, key string
	// lines are every line asked for: the lines, then the tube lines.
	lines       []string
	tube        []string
	tubeStation string
}

func newDisruptions(p kit.Params, secrets map[string]string) (kit.Poll, error) {
	lines, err := lineIDs(p)
	if err != nil {
		return nil, err
	}
	base, err := baseURL(p)
	if err != nil {
		return nil, err
	}
	d := &disruptions{base: base, key: appKey(secrets), lines: lines}
	if p.Has("tube_lines") {
		if d.tube, err = p.Strings("tube_lines"); err != nil {
			return nil, err
		}
		for _, l := range d.tube {
			if l == "" || strings.Contains(l, ",") {
				return nil, &kit.FieldError{Field: "tube_lines", Err: fmt.Errorf("want line ids such as \"victoria\": %q", l)}
			}
		}
		d.lines = append(slices.Clone(lines), d.tube...)
	}
	if p.Has("tube_station") {
		if d.tubeStation, err = p.String("tube_station"); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// lineIDs is a source's lines: at least one line id, such as "88".
func lineIDs(p kit.Params) ([]string, error) {
	lines, err := p.Strings("lines")
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, &kit.FieldError{Field: "lines", Err: fmt.Errorf("want at least one line")}
	}
	for _, l := range lines {
		if l == "" || strings.Contains(l, ",") {
			return nil, &kit.FieldError{Field: "lines", Err: fmt.Errorf("want line ids such as \"88\": %q", l)}
		}
	}
	return lines, nil
}

// linePath is the path segment for lines, each escaped, joined by commas as
// TfL's /Line/{ids}/… takes them.
func linePath(lines []string) string {
	ids := make([]string, len(lines))
	for i, l := range lines {
		ids[i] = url.PathEscape(l)
	}
	return strings.Join(ids, ",")
}

func (d *disruptions) Request(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, keyed(d.base+"/Line/"+linePath(d.lines)+"/Disruption", d.key), nil)
}

// Decode gives a signal for each disruption. Its text is the description,
// untrusted, and its key is the description's content key, so that a
// disruption TfL only touched (a new lastUpdate) keeps its key, and one whose
// wording changed gets a new one (R5.2).
func (d *disruptions) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var ds []disruption
	if err := json.Unmarshal(body, &ds); err != nil {
		return nil, fmt.Errorf("tfl.disruptions: %w", err)
	}
	sigs := make([]kit.Signal, 0, len(ds))
	for _, x := range ds {
		facts := map[string]any{
			"category":   x.Category,
			"type":       x.Type,
			"created":    x.Created,
			"lastUpdate": x.LastUpdate,
			"queried":    append([]string(nil), d.lines...),
		}
		if len(d.tube) > 0 {
			facts["tube_lines"] = slices.Clone(d.tube)
		}
		if d.tubeStation != "" {
			facts["tube_station"] = d.tubeStation
		}
		sigs = append(sigs, kit.Signal{
			Kind:        "tfl.disruptions",
			Key:         "tfl:dis:" + contentKey(x.Description),
			At:          at,
			Sensitivity: kit.Public,
			Facts:       facts,
			Text:        x.Description,
		})
	}
	return sigs, nil
}

// contentKey is the first 16 hex digits of text's sha256.
func contentKey(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}
