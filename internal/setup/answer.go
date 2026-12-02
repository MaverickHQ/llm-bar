package setup

import (
	"encoding/json"
	"net/http"
)

// The API's answers: JSON, with the status, as each handler gives them.

// writeJSON answers with v as JSON, and status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "the answer isn't JSON", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(b, '\n'))
}

// writeError answers with err's text, as {"error": …}, and status.
func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{err.Error()})
}

// writeProblems answers a draft check refuses, as a save and a preview do:
// 422, with check's problems, as {"problems": […]}.
func writeProblems(w http.ResponseWriter, problems []string) {
	writeJSON(w, http.StatusUnprocessableEntity, struct {
		Problems []string `json:"problems"`
	}{problems})
}
