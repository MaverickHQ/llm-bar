package setup

import (
	"net/http"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// A lineState is one of the lines the page offers (R12.4): the tube lines,
// the Elizabeth line and the DLR, each with its colour, and TfL's status
// now, which the page shows as text only (R13.6).
type lineState struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	Colour string `json:"colour"`
	// Status is TfL's words for it now, such as "Good Service"; "" when
	// TfL didn't say. Good is whether that's all it says.
	Status string `json:"status"`
	Good   bool   `json:"good"`
}

// goodService is TfL's words for a line with nothing wrong.
const goodService = "Good Service"

// lines answers GET /api/lines: the 13 lines, with their colours, and
// their status now through the tfl pack's status tool, which holds the key
// (D34). If TfL doesn't answer, the lines still come, without a status, and
// error says why.
func (s *Server) lines(w http.ResponseWriter, r *http.Request) {
	all := tfl.Lines()
	ids := make([]string, len(all))
	for i, l := range all {
		ids[i] = l.ID
	}
	// The status tool gives each of a line's statuses as one entry, with
	// only what ask needs (phase 1's F16): the line and TfL's words.
	var statuses []struct {
		Line   string `json:"line"`
		Status string `json:"status"`
	}
	errText := ""
	if err := s.callTool(r.Context(), "tfl.status", map[string]any{"lines": ids}, &statuses); err != nil {
		errText = err.Error()
	}
	out := struct {
		Lines []lineState `json:"lines"`
		Error string      `json:"error,omitempty"`
	}{Error: errText}
	for _, l := range all {
		st := lineState{ID: l.ID, Name: l.Name, Short: l.Short, Colour: l.Colour}
		var words []string
		for _, ts := range statuses {
			if ts.Line != l.ID {
				continue
			}
			if !slices.Contains(words, ts.Status) {
				words = append(words, ts.Status)
			}
		}
		st.Status = strings.Join(words, ", ")
		st.Good = len(words) == 1 && words[0] == goodService
		out.Lines = append(out.Lines, st)
	}
	writeJSON(w, http.StatusOK, out)
}
