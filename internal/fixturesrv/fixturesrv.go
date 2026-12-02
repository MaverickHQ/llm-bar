// Package fixturesrv is the fake of the HTTP APIs that sources and tools
// call (design D8, R13.1): a server on 127.0.0.1:0 that serves testdata/ by
// path, gives scripted replies (500s, 429s with Retry-After, delays, extra
// headers), and records every request. Point a source's base_url at its URL.
//
// A request whose path has a script gets the script's next reply; the last
// reply repeats. Any other request gets the file at its path under the root,
// or 404. Nothing outside the root is ever served. What the live TfL refuses,
// it refuses too, scripted or not (tflRefuses).
package fixturesrv

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A Server serves fixtures until Close.
type Server struct {
	// URL is where it listens, http://127.0.0.1:<port>, with no slash at
	// the end.
	URL string

	root *os.Root
	srv  *http.Server

	mu       sync.Mutex
	scripts  map[string]*script
	requests []Request
}

// A Reply is one scripted answer. With File, it's that file under the root,
// with Status if it's set and 200 if not; otherwise it's Status with an empty
// body.
type Reply struct {
	File   string // a path under the root, such as "tfl/arrivals_1.json"
	Status int
	// RetryAfter is the Retry-After header, such as "120" with Status 429.
	RetryAfter string
	// Header holds more headers, such as Cache-Control: max-age=60.
	Header http.Header
	// Delay is how long it waits before answering.
	Delay time.Duration
}

// A Request is one request the server received.
type Request struct {
	Method string
	Path   string // as the client sent it, such as /Line/453,88/Disruption
	Query  string // the raw query, such as app_key=k
	Header http.Header
}

type script struct {
	replies []Reply
	next    int
}

// Start serves root on 127.0.0.1 at a free port. Root "" is the module's
// testdata/, found from the working directory up to go.mod.
func Start(root string) (*Server, error) {
	if root == "" {
		var err error
		if root, err = testdata(); err != nil {
			return nil, err
		}
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("fixturesrv: %w", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("fixturesrv: %w", err)
	}
	s := &Server{URL: "http://" + l.Addr().String(), root: r, scripts: map[string]*script{}}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(l)
	return s, nil
}

// testdata finds the module's testdata/.
func testdata() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "testdata"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("fixturesrv: no go.mod above the working directory")
		}
		dir = parent
	}
}

// Script gives path's replies, in order; the last repeats. A path with a
// "?" matches the path and the raw query exactly, and wins over the path
// alone. Scripting a path again starts it afresh.
func (s *Server) Script(path string, replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts[path] = &script{replies: replies}
}

// Requests are the requests so far, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Close stops the server, ending any request still waiting.
func (s *Server) Close() {
	s.srv.Close()
	s.root.Close()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply, scripted := s.take(r)
	if status := tflRefuses(r.URL.Path); status != 0 {
		w.WriteHeader(status)
		return
	}
	if scripted && reply.Delay > 0 {
		t := time.NewTimer(reply.Delay)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return
		}
	}
	file := strings.TrimPrefix(r.URL.Path, "/")
	if scripted {
		for k, vs := range reply.Header {
			w.Header()[k] = vs
		}
		if reply.RetryAfter != "" {
			w.Header().Set("Retry-After", reply.RetryAfter)
		}
		if reply.File == "" {
			w.WriteHeader(reply.Status)
			return
		}
		file = reply.File
	}
	s.serveFile(w, file, reply.Status)
}

// maxStopIDs is the most stops TfL's /StopPoint/{ids} takes: 21 is 400
// (checkpoint 11.2's F7).
const maxStopIDs = 20

// tflRefuses is the status the live TfL answers path with whatever it is, or
// 0 (checkpoint 11.2, 2026-11-23): a list of stops' arrivals,
// /StopPoint/{a},{b}/Arrivals, is 404 (F9); /StopPoint/{ids} with more than
// maxStopIDs ids is 400 (F7). Scripts and files don't change it.
func tflRefuses(path string) int {
	rest, ok := strings.CutPrefix(path, "/StopPoint/")
	if !ok || strings.HasPrefix(rest, "Search/") {
		return 0
	}
	ids, sub, _ := strings.Cut(rest, "/")
	n := strings.Count(ids, ",") + 1
	switch {
	case sub == "Arrivals" && n > 1:
		return http.StatusNotFound
	case sub == "" && n > maxStopIDs:
		return http.StatusBadRequest
	}
	return 0
}

// take records r, and gives its scripted reply, if its path has a script.
func (s *Server) take(r *http.Request) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()})
	sc, ok := s.scripts[r.URL.Path+"?"+r.URL.RawQuery]
	if !ok {
		sc, ok = s.scripts[r.URL.Path]
	}
	if !ok || len(sc.replies) == 0 {
		return Reply{}, false
	}
	reply := sc.replies[min(sc.next, len(sc.replies)-1)]
	sc.next++
	return reply, true
}

// serveFile writes the file at name under the root with status (0 is 200),
// or 404 if it isn't a file there.
func (s *Server) serveFile(w http.ResponseWriter, name string, status int) {
	f, err := s.root.Open(name)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, nil)
		return
	}
	if path.Ext(name) == ".json" {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	io.Copy(w, f)
}
