package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/llm/client"
)

// Tested models (D41): lane ai's (phase 3, design §Lanes; task 5.4).

// models answers GET /api/models, as a ModelsAnswer (D41; R7.1, R7.2): each
// provider the app configures, by name, with whether the profile has
// accepted its terms (R7.5), and its tested models in models.toml beside
// the app, in the file's order, each with its gates, its prices and a
// month's estimate. A provider with none has an empty list, so the page can
// say so; without a models.toml, none has any.
func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	a, _ := s.appNow()
	tested, err := s.tested()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var ans ModelsAnswer
	for _, name := range slices.Sorted(maps.Keys(a.Providers)) {
		pm := ProviderModels{Provider: name, Accepted: config.TermsAccepted(a, name), Models: []TestedModel{}}
		for _, m := range tested.Models {
			if m.Provider == name {
				pm.Models = append(pm.Models, TestedModel{
					ID: m.ID, Effort: m.Effort, Tested: m.Tested,
					Agreement: m.Agreement, Beep: m.Beep, InjectionsHeld: int(m.InjectionsHeld),
					TriageP95S: m.TriageP95S, AskP95S: m.AskP95S,
					USDInPerMTok: m.USDInPerMTok, USDOutPerMTok: m.USDOutPerMTok,
					MonthUSD: monthUSD(m, tested.Usage),
				})
			}
		}
		ans.Providers = append(ans.Providers, pm)
	}
	writeJSON(w, http.StatusOK, ans)
}

// tested is the app's tested models, models.toml beside it (D41); none if
// it has no such file.
func (s *Server) tested() (config.Models, error) {
	ms, err := config.LoadModels(filepath.Join(filepath.Dir(s.cfg.App), config.ModelsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return config.Models{}, nil
	}
	return ms, err
}

// monthUSD is D41's estimate of a typical month, u, at m's prices, to the
// cent: sessions × (in × usd_in + out × usd_out) / 1e6.
func monthUSD(m config.TestedModel, u config.Usage) float64 {
	usd := float64(u.SessionsPerMonth) * (float64(u.InputTokensPerSession)*m.USDInPerMTok + float64(u.OutputTokensPerSession)*m.USDOutPerMTok) / 1e6
	return math.Round(usd*100) / 100
}

// modelTestTimeout bounds a model's test: one call, with no retry.
const modelTestTimeout = 15 * time.Second

// modelTest answers POST /api/models/test, a ModelTestRequest, with a
// ModelTestAnswer (R7.4): one content-free call to the model through its
// provider, with the saved key, as check --live makes, and no retry. The
// call holds nothing of the app: no system prompt, no profile, no source's
// text. A provider whose terms the profile hasn't accepted gets none (R7.5):
// the answer is terms. Otherwise:
//   - works, with its latency;
//   - refused: the key was refused (401);
//   - no_access: the key can't use this model (403, 404);
//   - unreachable: no answer, or another status, which it gives.
//
// No answer holds the key, or any of the provider's words.
func (s *Server) modelTest(w http.ResponseWriter, r *http.Request) {
	// The refusals quote nothing they were sent: a key pasted into the wrong
	// field never comes back (N7; 11.1's review).
	var req ModelTestRequest
	if err := readPairBody(w, r, &req, "{provider, model}"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	a, _ := s.appNow()
	p, ok := a.Providers[req.Provider]
	if !ok || req.Model == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("want a model of a provider the app configures: %s",
			strings.Join(slices.Sorted(maps.Keys(a.Providers)), ", ")))
		return
	}
	if !config.TermsAccepted(a, req.Provider) { // R7.5: no call before the terms
		writeJSON(w, http.StatusOK, ModelTestAnswer{Result: "terms",
			Detail: fmt.Sprintf("accept the terms first: %s gets no call until its data terms are accepted", req.Provider)})
		return
	}
	if p.KeyFrom != "" && p.Key == "" {
		// No call: the client would fall back to the environment's key, one
		// serve won't use (11.1's review, finding 5).
		writeJSON(w, http.StatusOK, ModelTestAnswer{Result: "no_key",
			Detail: fmt.Sprintf("%s's key is not set: save it first", req.Provider)})
		return
	}
	c := client.New(client.Config{BaseURL: p.BaseURL, APIKey: string(p.Key), Structured: p.Structured, NoEffort: !p.Effort, MaxRetries: -1})
	ctx, cancel := context.WithTimeout(r.Context(), modelTestTimeout)
	defer cancel()
	start := time.Now()
	_, err := c.Do(ctx, llm.Request{
		Op: "probe", Model: req.Model, MaxTokens: 16,
		Messages: []llm.Message{{Role: llm.User, Text: "Reply with the word ok."}},
	})
	if err == nil {
		writeJSON(w, http.StatusOK, ModelTestAnswer{Result: "works", LatencyMS: time.Since(start).Milliseconds()})
		return
	}
	// The answer's words are the page's own, never the provider's: an error's
	// text can quote what it was sent, the key or part of it (D40; the
	// review's finding 2).
	ans := ModelTestAnswer{Status: client.Status(err)}
	switch ans.Status {
	case http.StatusUnauthorized:
		ans.Result, ans.Detail = "refused", "the provider refused the key"
	case http.StatusForbidden, http.StatusNotFound:
		ans.Result, ans.Detail = "no_access", "the key can't use this model"
	case 0:
		ans.Result, ans.Detail = "unreachable", "no answer from the provider"
	default:
		ans.Result, ans.Detail = "unreachable", fmt.Sprintf("the provider answered %d", ans.Status)
	}
	writeJSON(w, http.StatusOK, ans)
}
