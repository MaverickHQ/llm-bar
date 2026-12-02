package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// eventEvery is how often the event stream says what serve says (design
// §The setup page's API).
const eventEvery = 2 * time.Second

// stopAfter is how long setup serves once its last page has closed
// (R12.1).
const stopAfter = 5 * time.Minute

// statusTimeout bounds serve's answer to status, as llm-bar status's.
const statusTimeout = 2 * time.Second

// An event is one message of the event stream: whether serve answers, and
// what it says, its session, its devices (the bar's link), its sources and
// its spend (R12.8); or why it doesn't.
type event struct {
	Serve  bool        `json:"serve"`
	Error  string      `json:"error,omitempty"`
	Status *ctl.Status `json:"status,omitempty"`
}

// events answers GET /api/events: a server-sent event stream, an event
// every 2 s until the page goes. The last stream's close starts the stop
// timer (R12.1).
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming here", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	s.streamOpened()
	defer s.streamClosed()
	tick := time.NewTicker(eventEvery)
	defer tick.Stop()
	for {
		b, err := json.Marshal(s.serveStatus(r.Context()))
		if err != nil {
			return
		}
		if _, err := w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
			return
		}
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

// serveStatus is serve's status now, from the control socket.
func (s *Server) serveStatus(ctx context.Context) event {
	if s.cfg.Ctl == "" {
		return event{Error: "no control socket to reach serve"}
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, s.cfg.Ctl, ctl.Request{T: ctl.TypeStatus})
	switch {
	case err != nil:
		return event{Error: err.Error()}
	case !reply.OK:
		return event{Serve: true, Error: reply.Error}
	}
	return event{Serve: true, Status: reply.Status}
}

// streamOpened counts a page's stream in; while one is open, no stop timer
// counts.
func (s *Server) streamOpened() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streams++
	s.gen++
}

// streamClosed counts a stream out. When it was the last, setup stops
// after stopAfter, unless a page opens before then.
func (s *Server) streamClosed() {
	s.mu.Lock()
	s.streams--
	s.gen++
	gen, open := s.gen, s.streams
	s.mu.Unlock()
	if open > 0 {
		return
	}
	var clock Clock = realClock{}
	if s.cfg.Clock != nil {
		clock = s.cfg.Clock
	}
	fired := clock.After(stopAfter)
	go func() {
		select {
		case <-fired:
		case <-s.serving.Done():
			return
		}
		s.mu.Lock()
		still := s.streams == 0 && s.gen == gen
		s.mu.Unlock()
		if still {
			s.stop()
		}
	}()
}

// realClock is the stop timer's clock outside tests.
type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
