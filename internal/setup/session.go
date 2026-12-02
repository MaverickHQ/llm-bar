package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// sessionTimeout bounds serve's answer to on and off, as llm-bar on's and
// off's: serve answers from memory.
const sessionTimeout = 5 * time.Second

// maxSessionMinutes bounds the length the page may ask for: a week. It only
// keeps nonsense from the socket; serve refuses anything over the app's
// session.max (phase 2's R1.2).
const maxSessionMinutes = 7 * 24 * 60

// A sessionReq is /api/session's body: {"on": <minutes>} or {"off": true}.
type sessionReq struct {
	On  *int  `json:"on"`
	Off *bool `json:"off"`
}

// A sessionResult is serve's answer to on or off.
type sessionResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// session answers POST /api/session (R12.10, D32): {"on": 60} starts a
// session of 60 minutes and {"off": true} ends it, through serve's control
// socket, as llm-bar on --for 1h and llm-bar off do.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	var body sessionReq
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf(`the body isn't {"on": <minutes>} or {"off": true}: %w`, err))
		return
	}
	var req ctl.Request
	switch {
	case body.On != nil && body.Off == nil:
		if *body.On <= 0 || *body.On > maxSessionMinutes {
			writeError(w, http.StatusBadRequest, fmt.Errorf("on: want whole minutes from 1 to %d, got %d", maxSessionMinutes, *body.On))
			return
		}
		req = ctl.Request{T: ctl.TypeOn, For: minutes(*body.On)}
	case body.Off != nil && body.On == nil && *body.Off:
		req = ctl.Request{T: ctl.TypeOff}
	default:
		writeError(w, http.StatusBadRequest, errors.New(`want {"on": <minutes>} or {"off": true}`))
		return
	}
	writeJSON(w, http.StatusOK, s.call(r.Context(), req))
}

// call sends req to serve and gives its answer.
func (s *Server) call(ctx context.Context, req ctl.Request) sessionResult {
	ctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, s.cfg.Ctl, req)
	if err != nil {
		return sessionResult{Error: err.Error()}
	}
	return sessionResult{OK: reply.OK, Error: reply.Error}
}

// minutes is a length of m minutes as [session] writes one: "1h" for 60,
// "90m" for 90.
func minutes(m int) string {
	if m%60 == 0 {
		return fmt.Sprintf("%dh", m/60)
	}
	return fmt.Sprintf("%dm", m)
}
