package ctl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHungUpWhenTheClientGivesUp (phase 3's 6a.4): a handler's HungUp is
// closed once its client gives up on the reply (Call's ctx ends), and not
// while the client waits; a ctx that isn't a handler's has none.
func TestHungUpWhenTheClientGivesUp(t *testing.T) {
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ctl.sock")
	waited := make(chan bool, 1) // whether the handler saw its client hang up
	s, err := Listen(path, map[string]Handler{
		"wait": func(ctx context.Context, _ Request) Reply {
			select {
			case <-HungUp(ctx):
				waited <- true
			case <-time.After(5 * time.Second):
				waited <- false
			}
			return Reply{OK: true}
		},
		"now": func(ctx context.Context, _ Request) Reply {
			return Reply{OK: !closedNow(HungUp(ctx))}
		},
		// past the request's read deadline, as a demo's start can be while
		// serve's loop is busy
		"slow": func(ctx context.Context, _ Request) Reply {
			select {
			case <-HungUp(ctx):
				return Reply{Error: "hung up"}
			case <-time.After(readTimeout + time.Second):
				return Reply{OK: true}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-served })

	if reply, err := Call(context.Background(), path, Request{T: "now"}); err != nil || !reply.OK {
		t.Errorf("a client waiting for its reply: %+v, %v; want HungUp not closed", reply, err)
	}
	if reply, err := Call(context.Background(), path, Request{T: "slow"}); err != nil || !reply.OK {
		t.Errorf("a client waiting %v for its reply: %+v, %v; want HungUp not closed", readTimeout+time.Second, reply, err)
	}
	callCtx, give := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer give()
	if _, err := Call(callCtx, path, Request{T: "wait"}); err == nil {
		t.Fatal("a client that gave up after 200 ms got a reply")
	}
	if !<-waited {
		t.Error("the handler's HungUp wasn't closed within 5 s of its client giving up")
	}
	if HungUp(context.Background()) != nil {
		t.Error("HungUp of a ctx that isn't a handler's isn't nil")
	}
}

func closedNow(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
