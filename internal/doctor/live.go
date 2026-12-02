package doctor

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/llm/client"
)

// --live's calls (R2.2): one with each key that's set, as the setup page
// makes them. TfL's key makes one stop search through the tfl pack, the
// page's Test (R6.4). A provider's key makes one content-free call to the
// model the provider's first op calls, check --live's (R7.4). Without
// --live none is made (R2.3).

// liveTimeout bounds each of --live's calls, as check --live's.
const liveTimeout = 10 * time.Second

// tflTestQuery is the stop search TfL's key is tested with: the setup
// page's (internal/setup's TfLTestQuery, R6.4), the example stop's 5-digit
// code, which TfL answers with one stop.
const tflTestQuery = "71995"

// A tested is what one of --live's calls found: works, refused, or neither,
// in llm-bar's own words. The service's own text is never passed on, since
// it might echo the key.
type tested struct {
	works, refused bool
	detail         string
}

// statusRE finds the HTTP status in a failed call's error: the tfl pack's
// "tfl: GET <path>: 401 Unauthorized", and the Messages API client's
// `POST "<url>": 401 Unauthorized {…}`.
var statusRE = regexp.MustCompile(`: ([1-5][0-9][0-9])(?: |$)`)

// answered is what a call that failed with err found, from who it asked:
// refused on a 401 or a 403, else no answer, or the status it got.
func answered(err error, who string) tested {
	m := statusRE.FindStringSubmatch(err.Error())
	if m == nil {
		return tested{detail: who + " didn't answer"}
	}
	status, _ := strconv.Atoi(m[1])
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return tested{refused: true, detail: who + " refused it: " + m[1] + " " + http.StatusText(status)}
	case http.StatusNotFound:
		if who != "TfL" {
			return tested{detail: who + " answered 404: the key can't reach this model"}
		}
	}
	return tested{detail: who + " answered " + m[1] + " " + http.StatusText(status)}
}

// testTfL makes the stop search with TfL's key, in a, through the tfl
// pack's stop_search tool. Making the app's TfL sources, without running
// them, gives the pack's tools the API and the key, as serve does.
func testTfL(reg *kit.Registry, a config.App) tested {
	for _, s := range a.Sources {
		pack, _, _ := strings.Cut(s.Pack, ".")
		if def, ok := reg.Source(s.Pack); pack == "tfl" && ok && def.Kind == kit.KindPoll && def.Poll != nil {
			def.Poll(s.Params, a.Secrets[pack]) // nothing is fetched
		}
	}
	tool, ok := reg.Tool("tfl.stop_search")
	if !ok {
		return tested{detail: "this llm-bar has no TfL stop search"}
	}
	in, _ := json.Marshal(map[string]string{"query": tflTestQuery})
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	if _, err := tool.Call(ctx, in); err != nil {
		return answered(err, "TfL")
	}
	return tested{works: true, detail: "TfL answered a stop search with it"}
}

// testProvider makes one content-free call to model, by provider p, named
// name, with its key: check --live's call, with nothing of the app in it,
// by the client serve makes (cmd/llm-bar's providerClient).
func testProvider(name string, p config.Provider, model string) tested {
	c := client.New(client.Config{BaseURL: p.BaseURL, APIKey: string(p.Key), Structured: p.Structured, NoEffort: !p.Effort})
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	_, err := c.Do(ctx, llm.Request{
		Op: "probe", Model: model, MaxTokens: 16,
		Messages: []llm.Message{{Role: llm.User, Text: "Reply with the word ok."}},
	})
	if err != nil {
		return answered(err, name)
	}
	return tested{works: true, detail: name + " answered a call to " + model + " with it"}
}

// liveCheck is c, a key's check that passed as set, with what --live's call
// found, t, added: it passes only if the key works.
func liveCheck(c Check, t tested, fix string) Check {
	switch {
	case t.works:
		return pass(c, c.Detail+"; works: "+t.detail)
	case t.refused:
		return fail(c, c.Detail+"; refused: "+t.detail, fix)
	}
	return fail(c, c.Detail+"; couldn't test it: "+t.detail,
		"Check that this Mac is online, then run llm-bar doctor --live again.")
}
