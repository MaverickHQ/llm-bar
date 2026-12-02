package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestPreviewKeepsEachCardsOrder (S2-2, 12.1's M3): the preview's JSON keeps
// each board card's order, for the page's painter to sort the tube screen's
// three rows by it, as the cards serve sends do. The cards are in the order
// 3, 1, 2, and so are the preview's.
func TestPreviewKeepsEachCardsOrder(t *testing.T) {
	cards := previewCards{
		{ID: "tube:c", Type: kit.CardBoard, Screen: "tube", Order: 3},
		{ID: "tube:a", Type: kit.CardBoard, Screen: "tube", Order: 1},
		{ID: "tube:b", Type: kit.CardBoard, Screen: "tube", Order: 2},
	}
	b, err := json.Marshal(setup.Preview{Cards: cards.wire()})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cards []struct {
			ID    string `json:"id"`
			Order int    `json:"order"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	var orders []int
	for _, c := range got.Cards {
		orders = append(orders, c.Order)
	}
	if want := []int{3, 1, 2}; !slices.Equal(orders, want) {
		t.Errorf("the preview's cards have orders %v; want %v: %s", orders, want, b)
	}
}

// exampleApp is the example app, from this package's directory.
var exampleApp = filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml")

// A pageAuth is what the browser holds for the page: the cookie the token
// bought, and the key from the address's fragment (phase 3's D53).
type pageAuth struct {
	cookie *http.Cookie
	key    string
}

// openSetup runs llm-bar setup --no-open with args, spends its token as
// the browser does, and gives the page's root, http://127.0.0.1:<port>/,
// with the cookie the token bought and the address's key.
func openSetup(t *testing.T, args ...string) (string, pageAuth) {
	t.Helper()
	line := startSetup(t, append(args, "--no-open")...)
	m := pageURL.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("setup printed %q; want http://127.0.0.1:<port>/?t=<token>#k=<key>", line)
	}
	resp := get(t, line, nil)
	for _, c := range resp.Cookies() {
		if c.Value != "" {
			return "http://127.0.0.1:" + m[1] + "/", pageAuth{cookie: c, key: m[3]}
		}
	}
	t.Fatalf("spending the token: %s, cookies %q; want the cookie", resp.Status, resp.Header.Values("Set-Cookie"))
	return "", pageAuth{}
}

// getText sends a GET for url with the cookie, and the key as the page's
// script sends it, and gives the response and its body.
func getText(t *testing.T, url string, auth pageAuth) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(auth.cookie)
	req.Header.Set(setup.KeyHeader, auth.key)
	resp, err := noRedirects().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

// busRed is the buses' colour, testdata/line-colours.tsv's bus.
const busRed = "#DC241F"

// TestPreviewCardsFromDraft checks the preview's cards (S2-2, through the
// CLI, phase 2's R12.2, D33): for a draft whose one place has routes 453
// and 13, and theme tracker, /api/preview?screen=board gives board cards
// with those routes' badges, in bus red as the tfl pack builds them, and no
// other badge; and the setup serve would send, with display.theme tracker.
// The profile has no file yet, so the rest is the app's defaults.
func TestPreviewCardsFromDraft(t *testing.T) {
	root, auth := openSetup(t, "-c", exampleApp, "--profile", filepath.Join(t.TempDir(), "travel-bar.toml"))
	draft, err := json.Marshal(map[string]any{
		"places": []any{map[string]any{
			"name": "home", "tfl_stop": "490000173RC", "walk": "4m",
			"direction": "towards Marylebone", "routes": []any{"453", "13"},
		}},
		"display": map[string]any{"theme": "tracker"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := getText(t, root+"api/preview?screen=board&draft="+url.QueryEscape(string(draft)), auth)
	var preview struct {
		Setup protocol.Setup  `json:"setup"`
		Cards []protocol.Card `json:"cards"`
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/preview?screen=board with the draft: %s %q (%v); want 200 and the preview", resp.Status, body, err)
	}
	if d := preview.Setup.Display; d == nil || d.Theme != "tracker" {
		t.Errorf("the preview's setup has display %+v; want theme tracker", d)
	}
	var badges []string
	for _, c := range preview.Cards {
		if c.Type != "board" || (c.Screen != "" && c.Screen != "board") {
			t.Errorf("the board's preview has a %s card for screen %q: %q", c.Type, c.Screen, c.Lines)
		}
		for _, row := range c.Rows {
			for _, cell := range row.Cells {
				if cell.Style != "badge" {
					continue
				}
				if cell.Color != busRed {
					t.Errorf("the badge %q is %q; want bus red, %s", cell.Text, cell.Color, busRed)
				}
				if !slices.Contains(badges, cell.Text) {
					badges = append(badges, cell.Text)
				}
			}
		}
	}
	slices.Sort(badges)
	if !slices.Equal(badges, []string{"13", "453"}) {
		t.Errorf("the board's preview has badges %q; want 13 and 453, the draft's routes. Its cards: %s", badges, body)
	}
}

// TestPreviewHoldsNoSecret checks the real preview's success path for keys
// (S2-2, through the CLI; R13.3, the pre-board review's W4): with a secrets
// file holding TfL's key and an LLM's, and Claude's key in the environment,
// the board's preview, which the packs built with those keys' settings, is
// 200 and holds none of them.
func TestPreviewHoldsNoSecret(t *testing.T) {
	// Each is spelt in short parts, so that no secret scanner reads one as a
	// key (phase 4's D72); the values are the same.
	const (
		tflKey    = "tfl-" + "9b2e6d1f" + "4a7c3058" + "e1d2"
		llmKey    = "mm-" + "5c8a0e3b" + "7d1f4962" + "a8c4"
		claudeKey = "sk-" + "ant-" + "api03-" + "2d6b9f1e" + "5a8c4073"
	)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "llm-bar"), 0o700); err != nil {
		t.Fatal(err)
	}
	secrets := "[tfl]\napp_key = \"" + tflKey + "\"\n\n[minimax]\napi_key = \"" + llmKey + "\"\n"
	if err := os.WriteFile(filepath.Join(home, ".config", "llm-bar", "secrets.toml"), []byte(secrets), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("ANTHROPIC_API_KEY", claudeKey)
	root, auth := openSetup(t, "-c", exampleApp, "--profile", filepath.Join(t.TempDir(), "travel-bar.toml"))
	for _, path := range []string{"api/preview?screen=board", "api/state"} {
		resp, body := getText(t, root+path, auth)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET /%s: %s %.200q; want 200", path, resp.Status, body)
		}
		for _, key := range []string{tflKey, llmKey, claudeKey, secrets} {
			if strings.Contains(body, key) {
				t.Errorf("GET /%s holds a secret, %q", path, key)
			}
		}
	}
}
