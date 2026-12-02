package client_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/llm/client"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
)

// TestBaseURLProviderGetsNoBearer (S1-6, httptest, a temp HOME, a fake
// token; ADR 0021's decision 17, the security review's S3): serve runs with
// ANTHROPIC_AUTH_TOKEN set. A provider with its own base_url, such as
// MiniMax's, is called with its own key, X-Api-Key, and no Authorization
// header: the owner's Anthropic token never reaches another host. The
// default provider, whose endpoint comes from the SDK's environment
// (ANTHROPIC_BASE_URL, here the fake), still sends the token as before.
func TestBaseURLProviderGetsNoBearer(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2, and no ant auth profile
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "fake-token-not-real")
	reply := fixture(t, "triage")
	var mu sync.Mutex
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		headers = append(headers, req.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply.Body)
	}))
	t.Cleanup(srv.Close)
	call := func(c *client.Client) http.Header {
		t.Helper()
		mu.Lock()
		n := len(headers)
		mu.Unlock()
		triage.New(triage.Config{
			Client: c, Model: "claude-opus-5-5", Effort: "low",
			Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}, Stop: "Oxford Circus Stn / Regent St"},
		}).Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice.", Now: at})
		mu.Lock()
		defer mu.Unlock()
		if len(headers) != n+1 {
			t.Fatalf("the fake API saw %d requests; want 1", len(headers)-n)
		}
		return headers[n]
	}

	h := call(client.New(client.Config{BaseURL: srv.URL, APIKey: "provider-key-not-real"}))
	if got := h.Get("X-Api-Key"); got != "provider-key-not-real" {
		t.Errorf("a base_url provider's X-Api-Key is %q; want its own key", got)
	}
	if got := h.Get("Authorization"); got != "" {
		t.Errorf("a base_url provider got Authorization %q; want none", got)
	}

	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	h = call(client.New(client.Config{}))
	if got := h.Get("Authorization"); got != "Bearer fake-token-not-real" {
		t.Errorf("the default provider's Authorization is %q; want the token, as before", got)
	}
}
