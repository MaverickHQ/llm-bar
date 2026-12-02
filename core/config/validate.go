package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"cel.dev/cel-go/cel"

	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// policyEnv is kit.PolicyEnv, made once.
var policyEnv = sync.OnceValues(kit.PolicyEnv)

// A checker validates a decoded app, and collects its problems.
type checker struct {
	file string
	ls   lines
	reg  *kit.Registry
	// providerNames are the LLM providers the app configures, which the
	// profile's llm.provider must name.
	providerNames []string
	// opNames are the app's [ops], which the profile's llm.models name.
	opNames  []string
	problems []Problem
}

func (c *checker) add(field, what string) {
	c.problems = append(c.problems, Problem{File: c.file, Line: c.ls.line(field), Field: field, What: what})
}

// addErr adds err as field's problem. A *kit.FieldError names a field of the
// table at path.
func (c *checker) addErr(path string, err error) {
	var fe *kit.FieldError
	if errors.As(err, &fe) {
		c.add(join(path, fe.Field), fe.Err.Error())
		return
	}
	c.add(path, err.Error())
}

// table is the table at key in t, or nil.
func table(t map[string]any, key string) map[string]any {
	m, _ := t[key].(map[string]any)
	return m
}

func (c *checker) check(raw map[string]any) {
	sources := table(raw, "sources")
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		c.source(join("sources", name), kit.Params(table(sources, name)))
	}
	procs, _ := raw["processors"].([]any)
	for i, e := range procs {
		p, _ := e.(map[string]any)
		c.processor(index("processors", i), kit.Params(p))
	}
	c.policy(table(raw, "policy"))
	ops, prices := table(raw, "ops"), table(raw, "prices")
	for _, name := range slices.Sorted(maps.Keys(ops)) {
		c.op(join("ops", name), kit.Params(table(ops, name)), prices)
	}
	dailyUSD(c, table(raw, "budget"))
	c.session(table(raw, "session"))
	c.appText(table(raw, "app"))
}

// maxCreditBytes is the most bytes of a credit in a setup, kit/protocol's
// Setup.check (it has no constant for it).
const maxCreditBytes = 64

// appText checks [app]'s credit and disclaimer, which serve sends in setup as
// credits: each must be a string of 1 to maxCreditBytes bytes, or serve fails
// at its first setup (12.1's M2).
func (c *checker) appText(app map[string]any) {
	if v, ok := app["name"]; ok {
		if s, isStr := v.(string); !isStr {
			c.add("app.name", "want a string")
		} else if err := ProfileName(s); err != nil {
			c.add("app.name", err.Error())
		}
	}
	for _, key := range []string{"credit", "disclaimer"} {
		v, ok := app[key]
		if !ok {
			continue
		}
		path := join("app", key)
		s, isStr := v.(string)
		switch {
		case !isStr:
			c.add(path, "want a string")
		case len(s) < 1 || len(s) > maxCreditBytes:
			c.add(path, fmt.Sprintf("isn't 1 to %d bytes: it is %d", maxCreditBytes, len(s)))
		}
	}
}

// kept are the files llm-bar keeps beside the owner's profiles in
// ~/.config/llm-bar, by their names less ".toml": the secrets, the paired
// devices, and phase 5's approval.
var kept = []string{"secrets", "devices", "tiny-approval"}

// ProfileName is nil if an app's [app] name can name its profile,
// ~/.config/llm-bar/<name>.toml, where setup writes it (design D9): a file's
// name that doesn't start with ".", and not one of the files llm-bar keeps
// there (the code review's C15), which setup, serve and check would
// otherwise take for the profile. A kept name is refused in any case: the
// Mac's disk ignores case, so Secrets.toml is secrets.toml (the code
// review's C35).
func ProfileName(name string) error {
	for _, k := range kept {
		if strings.EqualFold(name, k) {
			return fmt.Errorf("%q would make its profile ~/.config/llm-bar/%s.toml, which llm-bar keeps for itself as %s.toml", name, name, k)
		}
	}
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("%q can't name a profile, ~/.config/llm-bar/<name>.toml", name)
	}
	return nil
}

// parseProfile parses the overlaid [profile], prof, into p: its timezone,
// its windows and its quiet hours, each a problem where it's wrong (F20).
// Its places are placesOf's (phase 2's R10.1).
//
// A problem is the profile file's, at its line, when the file (over, its
// top level, read by pc) sets the value, and the app's [profile]'s
// otherwise, as placesOf has it (the code review's C26).
func (c *checker) parseProfile(pc *checker, over map[string]any, p *Profile, prof map[string]any) {
	// whose is the checker and path of the table holding the value at keys,
	// below the profile.
	whose := func(keys ...string) (*checker, string) {
		t, inFile, appPath := over, "", "profile"
		for _, k := range keys[:len(keys)-1] {
			t, inFile, appPath = table(t, k), join(inFile, k), join(appPath, k)
		}
		if _, ok := t[keys[len(keys)-1]]; ok {
			return pc, inFile
		}
		return c, appPath
	}
	pp := kit.Params(prof)
	p.Location = time.UTC
	p.Windows, p.WindowText = map[string]router.Window{}, map[string]string{}
	if pp.Has("timezone") {
		ch, path := whose("timezone")
		tz, err := pp.String("timezone")
		if err != nil {
			ch.addErr(path, err)
		} else if loc, err := time.LoadLocation(tz); err != nil {
			ch.add(join(path, "timezone"), err.Error())
		} else {
			p.Timezone, p.Location = tz, loc
		}
	}
	windows := table(prof, "windows")
	for _, name := range slices.Sorted(maps.Keys(windows)) {
		w := kit.Params(table(windows, name))
		days, _ := w.String("days")
		at, err := w.String("at")
		if err != nil {
			ch, path := whose("windows", name, "at")
			ch.addErr(path, err)
			continue
		}
		win, err := router.ParseWindow(days, at)
		if err != nil {
			field := "at"
			if strings.HasPrefix(err.Error(), "days") {
				field = "days"
			}
			ch, path := whose("windows", name, field)
			ch.add(join(path, field), err.Error())
			continue
		}
		p.Windows[name] = win
		p.WindowText[name] = strings.TrimSpace(days + " " + at)
	}
	if pp.Has("quiet_hours") {
		ch, path := whose("quiet_hours")
		qh, err := pp.String("quiet_hours")
		if err != nil {
			ch.addErr(path, err)
		} else if p.QuietHours, err = router.ParseWindow("", qh); err != nil {
			ch.add(join(path, "quiet_hours"), err.Error())
		}
	}
}

// build makes each of a's poll sources and processors as serve will, from
// their resolved settings, without fetching (F20), and gives each one that
// its pack refuses as a problem. Without a registry, there's nothing to make.
func (c *checker) build(a App, raw map[string]any) {
	if c.reg == nil {
		return
	}
	for _, s := range a.Sources {
		def, ok := c.reg.Source(s.Pack)
		if !ok || def.Poll == nil {
			continue
		}
		if _, err := def.Poll(s.Params, a.Secrets[packOf(s.Pack)]); err != nil {
			c.addErr(join("sources", s.Name), err)
		}
	}
	for i, p := range a.Processors {
		f, ok := c.reg.Processor(p.Use)
		if !ok {
			continue
		}
		if _, err := f(p.Params); err != nil {
			c.addErr(index("processors", i), err)
		}
	}
}

// creditCount is a problem if the setup serve sends would carry more credits
// than the protocol allows: the app's credit, each source pack's, and the
// disclaimer, as cmd/llm-bar's setup has them (12.1's M2).
//
// It runs once typed has read [app], so a's credit and disclaimer are in the
// count (the code review's C28). Without a registry, no pack's credit is
// known, so it says nothing.
func (c *checker) creditCount(a App) {
	if c.reg == nil {
		return
	}
	packs := map[string]bool{}
	for _, s := range a.Sources {
		if _, ok := c.reg.Credit(packOf(s.Pack)); ok {
			packs[packOf(s.Pack)] = true
		}
	}
	n := len(packs)
	if a.Credit != "" {
		n++
	}
	if a.Disclaimer != "" {
		n++
	}
	if n > protocol.MaxCredits {
		c.add("app.credit", fmt.Sprintf("the setup would carry %d credits; at most %d", n, protocol.MaxCredits))
	}
}

// packOf is a source's pack: "demo" of "demo.feed".
func packOf(source string) string {
	pack, _, _ := strings.Cut(source, ".")
	return pack
}

// ceilings are each source's ceiling: its pack's, lowered by the app's
// policy.ceilings, never raised (F21, R10.3). An app's ceiling above its
// pack's is a problem, and the pack's holds. A source whose pack isn't
// known takes the app's.
func (c *checker) ceilings(app map[string]any, sources []Source) map[string]kit.Class {
	out := map[string]kit.Class{}
	pack := map[string]bool{}
	for _, s := range sources {
		if c.reg == nil {
			continue
		}
		if def, ok := c.reg.Source(s.Pack); ok {
			out[s.Name], pack[s.Name] = def.Ceiling, true
		}
	}
	for _, src := range slices.Sorted(maps.Keys(app)) {
		name, err := kit.Params(app).String(src)
		if err != nil {
			continue // checker.policy has said so
		}
		class, err := kit.ParseClass(name)
		if err != nil {
			continue // checker.policy has said so
		}
		if pack[src] && class > out[src] {
			c.add(join("policy.ceilings", src), fmt.Sprintf("%q is above the pack's ceiling, %q: an app can lower a ceiling, never raise it", class, out[src]))
			continue
		}
		out[src] = class
	}
	return out
}

// ExpireDefault is policy.expire.default when the app gives none: design
// §App config's 15 min.
const ExpireDefault = 15 * time.Minute

// typed gives a the rest of the app as serve runs it: its policy, expiry
// and tone cap, its prices, its listener and its surface. What check has
// already called a problem is left out here, not said twice; a price that
// isn't a number is said here.
func (c *checker) typed(a *App, raw map[string]any) {
	pol := table(raw, "policy")
	a.Policy, a.Expire = map[kit.Class][]string{}, map[string]time.Duration{}
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		if class, err := kit.ParseClass(k); err == nil {
			a.Policy[class], _ = kit.Params(pol).Strings(k)
		}
	}
	exp := kit.Params(table(pol, "expire"))
	for _, src := range slices.Sorted(maps.Keys(exp)) {
		if d, err := exp.Duration(src); err == nil {
			a.Expire[src] = d
		}
	}
	if _, ok := a.Expire["default"]; !ok {
		// Every card expires, as the protocol wants (18.1's review, C3).
		a.Expire["default"] = ExpireDefault
	}
	if n, err := kit.Params(table(pol, "tones")).Int("max_per_hour"); err == nil {
		a.MaxTonesPerHour = int(n)
	}
	a.Prices = map[string]Price{}
	prices := table(raw, "prices")
	for _, model := range slices.Sorted(maps.Keys(prices)) {
		path := join("prices", model)
		p := kit.Params(table(prices, model))
		var price Price
		for field, v := range map[string]*float64{"input": &price.Input, "output": &price.Output, "cache_read": &price.CacheRead, "cache_write": &price.CacheWrite} {
			if !p.Has(field) {
				continue
			}
			var err error
			if *v, err = p.Float(field); err != nil {
				c.addErr(path, err)
			} else if *v < 0 { // spend would go down, and the cap never pause (the code review's C12)
				c.add(join(path, field), fmt.Sprintf("want 0 or more, got %v", *v))
			}
		}
		a.Prices[model] = price
	}
	a.Listen, _ = kit.Params(table(raw, "server")).String("listen")
	s := kit.Params(table(raw, "surface"))
	a.Surface.Device, _ = s.String("device")
	a.Surface.Screens, _ = s.Strings("screens")
	a.Surface.Buttons = map[string]string{}
	buttons := kit.Params(table(s, "buttons"))
	for k := range buttons {
		a.Surface.Buttons[k], _ = buttons.String(k)
	}
	if disp := kit.Params(table(s, "display")); len(disp) > 0 {
		a.Surface.Display = &Display{}
		a.Surface.Display.Theme, _ = disp.String("theme")
		bright, _ := disp.Int("bright")
		dim, _ := disp.Int("dim")
		a.Surface.Display.Bright, a.Surface.Display.Dim = int(bright), int(dim)
	}
	app := kit.Params(table(raw, "app"))
	a.Name, _ = app.String("name")
	a.Credit, _ = app.String("credit")
	a.Disclaimer, _ = app.String("disclaimer")
	if off := kit.Params(table(s, "offline")); len(off) > 0 {
		a.Surface.Offline = &Offline{}
		a.Surface.Offline.URL, _ = off.String("url")
		a.Surface.Offline.Format, _ = off.String("format")
		every, _ := off.Int("every_s")
		a.Surface.Offline.EveryS = int(every)
	}
}

// providers reads [llm.providers] into a.Providers, with "claude" there
// whatever the app says, and gives each op its provider (R8.8, ADR 0007).
// A key is resolved from secrets.toml's [llm] (secret:<name>) or the
// environment (env:<VAR>); a key written as itself is a problem, which
// never quotes it. An unknown structured, or an op naming an unknown
// provider, is a problem too. A key that resolves to nothing isn't one
// here: check --live and serve say so for the providers that are used.
//
// An op may name NoAI (phase 3's D43): it uses no provider, so it needs no
// key. No provider may be named NoAI.
func (c *checker) providers(a *App, raw map[string]any) {
	a.Providers = map[string]Provider{"claude": DefaultProvider}
	provs := table(table(raw, "llm"), "providers")
	for _, name := range slices.Sorted(maps.Keys(provs)) {
		path := join("llm.providers", name)
		if name == NoAI {
			c.add(path, fmt.Sprintf("%q is No AI, not a provider: name the provider otherwise", NoAI))
			continue
		}
		p := kit.Params(table(provs, name))
		pr := DefaultProvider
		pr.BaseURL, _ = p.String("base_url")
		if p.Has("structured") {
			pr.Structured, _ = p.String("structured")
			if pr.Structured != "output_config" && pr.Structured != "tool" {
				c.add(join(path, "structured"), fmt.Sprintf("want output_config or tool, got %q", pr.Structured))
			}
		}
		if p.Has("effort") {
			if b, ok := p["effort"].(bool); ok {
				pr.Effort = b
			} else {
				c.add(join(path, "effort"), "want true or false")
			}
		}
		if p.Has("key") {
			from, _ := p.String("key")
			switch kind, ref, _ := strings.Cut(from, ":"); {
			case kind == "secret" && ref != "":
				pr.KeyFrom, pr.Key = from, Secret(a.Secrets["llm"][ref])
			case kind == "env" && ref != "":
				pr.KeyFrom, pr.Key = from, Secret(os.Getenv(ref))
			default:
				c.add(join(path, "key"), "a key goes in secrets.toml (secret:<name>) or the environment (env:<VAR>), never in the app's file")
			}
		}
		a.Providers[name] = pr
	}
	ops := table(raw, "ops")
	for i := range a.Ops {
		p := kit.Params(table(ops, a.Ops[i].Name))
		a.Ops[i].Provider = "claude"
		if p.Has("provider") {
			name, _ := p.String("provider")
			if _, ok := a.Providers[name]; !ok && name != NoAI {
				c.add(join(join("ops", a.Ops[i].Name), "provider"), fmt.Sprintf("unknown provider %q", name))
				continue
			}
			a.Ops[i].Provider = name
		}
	}
	// A provider an op uses must have its key, wherever the app says it is.
	// One on the SDK's own endpoint (no base_url, Claude's) whose secret
	// isn't there leaves it to the SDK, ANTHROPIC_API_KEY or ant auth's
	// profile, as an app that names no key does (task 17.3). An op on NoAI
	// uses none.
	used := map[string]bool{}
	for _, op := range a.Ops {
		if op.Provider != NoAI {
			used[op.Provider] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(used)) {
		pr := a.Providers[name]
		if pr.KeyFrom == "" && pr.BaseURL != "" {
			// Given no key, the SDK takes ANTHROPIC_API_KEY or ant auth's, and
			// would send it to this provider's host (18.1's review, L2).
			c.add(join(join("llm.providers", name), "key"), `no key: a provider with its own base_url needs one, as key = "secret:<name>" or "env:<NAME>", or the SDK would send it ANTHROPIC_API_KEY`)
			continue
		}
		if pr.KeyFrom == "" || pr.Key != "" {
			continue
		}
		kind, ref, _ := strings.Cut(pr.KeyFrom, ":")
		if kind == "secret" && pr.BaseURL == "" {
			continue
		}
		where := fmt.Sprintf("want %s in the [llm] table of the secrets file", ref)
		if kind == "env" {
			where = fmt.Sprintf("the environment has no %s", ref)
		}
		c.add(join(join("llm.providers", name), "key"), "no key: "+where)
	}
}

// inWindowName is a policy expression's in_window("<name>").
var inWindowName = regexp.MustCompile(`in_window\(\s*["']([^"']*)["']\s*\)`)

// inWindow checks that every window a policy expression names is one of
// the profile's windows (F20): CEL type-checks the call, not the name.
func (c *checker) inWindow(pol map[string]any, windows map[string]router.Window) {
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		if _, err := kit.ParseClass(k); err != nil {
			continue
		}
		exprs, _ := kit.Params(pol).Strings(k)
		for i, e := range exprs {
			for _, m := range inWindowName.FindAllStringSubmatch(e, -1) {
				if _, ok := windows[m[1]]; !ok {
					c.add(index(join("policy", k), i), fmt.Sprintf("no window %q in the profile's windows", m[1]))
				}
			}
		}
	}
}

// profileKeys checks a profile file, over, against the profile's keys
// (schema.go's [profile]), before it's laid over the app's, app (F19, D9):
// its top level is the profile's, so a [profile] header is a problem; so is
// any key the profile doesn't have, which would otherwise be laid over
// nothing while the app's example stands. A window has days and at; a
// place's keys are phase 2's (placeKeys) and those the app's places have;
// [display], [session] and [llm] have phase 2's keys (R6.5, R12.5, R12.7).
func (c *checker) profileKeys(over, app map[string]any) {
	known := map[string]map[string]bool{
		"windows": {"days": true, "at": true},
		"places":  {},
		"display": {}, "session": {}, "llm": {},
	}
	for _, k := range placeKeys {
		known["places"][k] = true
	}
	for _, p := range table(app, "places") {
		if m, ok := p.(map[string]any); ok {
			for k := range m {
				known["places"][k] = true
			}
		}
	}
	for table, keys := range profileTableKeys {
		for _, k := range keys {
			known[table][k] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(over)) {
		switch k {
		case "profile":
			c.add(k, "the profile file is the profile itself: no [profile] header; write its keys at the top level")
		case "timezone", "quiet_hours", "lines", "tube_lines", "tube_station", "sessions":
		case "windows", "places":
			for _, name := range slices.Sorted(maps.Keys(table(over, k))) {
				path := join(k, name)
				for _, key := range slices.Sorted(maps.Keys(table(table(over, k), name))) {
					if !known[k][key] {
						c.add(join(path, key), "unknown key: the profile has no such setting")
					}
				}
			}
		case "display", "session", "llm":
			for _, key := range slices.Sorted(maps.Keys(table(over, k))) {
				if !known[k][key] {
					c.add(join(k, key), "unknown key: the profile has no such setting")
				}
			}
		default:
			c.add(k, "unknown key: the profile has no such setting")
		}
	}
}

// missing adds, as missing problems (phase 3's D52), each station's part of
// the profile (D39) that the app's own [profile], app, has and the profile
// file, over, doesn't set itself: a place with its stop and routes; the tube
// lines, where [] is a choice ("None, thanks"); [session]; [display]; and
// the AI's provider, where "none" is a choice. The app's defaults fill them
// for serve, but they're the example's, not the owner's, so a station still
// reads them as to do (D39).
func (c *checker) missing(over, app map[string]any) {
	add := func(field, what string) {
		c.problems = append(c.problems, Problem{File: c.file, Line: c.ls.line(field), Field: field, What: what, Missing: true})
	}
	if _, ok := app["places"]; ok && !hasWholePlace(table(over, "places")) {
		add("places", "no place with its stop and its routes yet: the Stops station")
	}
	if _, ok := app["tube_lines"]; ok {
		if _, set := over["tube_lines"]; !set {
			add("tube_lines", `no tube lines yet: the Tube lines station, where none is "None, thanks"`)
		}
	}
	for _, t := range []string{"session", "display"} {
		if _, ok := app[t]; ok && table(over, t) == nil {
			add(t, fmt.Sprintf("no [%s] yet: the Sessions and look station, where \"Keep the defaults\" writes it", t))
		}
	}
	if _, ok := app["llm"]; ok && !kit.Params(table(over, "llm")).Has("provider") {
		add("llm.provider", fmt.Sprintf("no AI chosen yet: the AI station, a provider or No AI (%q)", NoAI))
	}
}

// hasWholePlace is whether places, a profile's [places], has one place with
// both its stop and its routes.
func hasWholePlace(places map[string]any) bool {
	for _, v := range places {
		p := kit.Params(asTable(v))
		stop, _ := p.String("tfl_stop")
		routes, _ := p.Strings("routes")
		if stop != "" && len(routes) > 0 {
			return true
		}
	}
	return false
}

// asTable is v as a table, or nil.
func asTable(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// placeKeys are the keys a place takes (phase 2's R10.1), beside those the
// app's own places have, such as a forecast's lat and lon (ADR 0019).
var placeKeys = []string{"tfl_stop", "walk", "direction", "routes"}

// profileTableKeys are the keys of the profile's [display], [session] and
// [llm] (phase 2's R6.5, R6.6, R12.5, R12.7).
var profileTableKeys = map[string][]string{
	"display": {"theme", "bright", "dim", "tones_per_hour", "tube_on_board"},
	"session": {"default", "warn"},
	"llm":     {"provider", "daily_usd", "brief_at", "models", "accepted"}, // models and accepted: phase 3's D42
}

// briefWindow checks that ops.brief.until_window, if set, names one of the
// profile's windows (R6.5, ADR 0020's decision 7).
func (c *checker) briefWindow(brief map[string]any, windows map[string]router.Window) {
	name, err := kit.Params(brief).String("until_window")
	if err != nil || name == "" {
		return
	}
	if _, ok := windows[name]; !ok {
		c.add("ops.brief.until_window", fmt.Sprintf("no window %q in the profile's windows", name))
	}
}

// briefUses checks that every source ops.brief.uses names may send its text
// to the LLM API (F17, R2.8): the brief sends each used source's text, so a
// source with llm = "deny", the app's or its pack's, is a problem, not
// something to leave out quietly.
func (c *checker) briefUses(brief map[string]any, sources []Source) {
	uses, err := kit.Params(brief).Strings("uses")
	if err != nil {
		return
	}
	for _, u := range uses {
		for _, s := range sources {
			if s.Name == u && s.LLM == kit.LLMDeny {
				c.add("ops.brief.uses", fmt.Sprintf("%q has llm = %q: its text can't go to the LLM API, so the brief can't use it", u, kit.LLMDeny))
			}
		}
	}
}

// DefaultDailyUSD is budget.daily_usd when the app sets none (schema.go).
const DefaultDailyUSD = 1.00

// dailyUSD is budget.daily_usd: the documented default when it's not set,
// so a missing one never means no cap (F8). Through c, if it's given, a
// value that isn't a number above 0 is a problem; the result is then the
// default.
func dailyUSD(c *checker, budget map[string]any) float64 {
	p := kit.Params(budget)
	if !p.Has("daily_usd") {
		return DefaultDailyUSD
	}
	v, err := p.Float("daily_usd")
	switch {
	case err != nil:
		if c != nil {
			c.addErr("budget", err)
		}
	case v <= 0:
		if c != nil {
			c.add("budget.daily_usd", fmt.Sprintf("want more than 0, got %v", v))
		}
	default:
		return v
	}
	return DefaultDailyUSD
}

// themes are the themes the firmware draws in (phase 2's R6.1).
var themes = []string{"platform", "tracker", "map"}

// either is "a, b or c".
func either(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// number checks that field of p at path is a number of at least lo and,
// unless hi is below lo, at most hi.
func (c *checker) number(path string, p kit.Params, field string, lo, hi float64) {
	v, err := p.Float(field)
	switch {
	case err != nil:
		c.addErr(path, err)
	case hi >= lo && (v < lo || v > hi):
		c.add(join(path, field), fmt.Sprintf("want %v to %v, got %v", lo, hi, v))
	case v < lo:
		c.add(join(path, field), fmt.Sprintf("want at least %v, got %v", lo, v))
	}
}

// integer checks that field of p at path is an integer from lo to hi.
func (c *checker) integer(path string, p kit.Params, field string, lo, hi int64) {
	if v, err := p.Int(field); err != nil {
		c.addErr(path, err)
	} else if v < lo || v > hi {
		c.add(join(path, field), fmt.Sprintf("want %d to %d, got %d", lo, hi, v))
	}
}

// display checks the profile's [display] at path (phase 2's R6.5, R6.6).
func (c *checker) display(path string, p kit.Params) {
	if p.Has("theme") {
		if v, err := p.String("theme"); err != nil {
			c.addErr(path, err)
		} else if !slices.Contains(themes, v) {
			c.add(join(path, "theme"), fmt.Sprintf("want %s, got %q", either(themes), v))
		}
	}
	for _, f := range []string{"bright", "dim"} {
		if p.Has(f) {
			c.integer(path, p, f, 0, 100)
		}
	}
	if p.Has("tones_per_hour") {
		c.integer(path, p, "tones_per_hour", 0, 3600)
	}
	if p.Has("tube_on_board") {
		if _, err := p.Bool("tube_on_board"); err != nil {
			c.addErr(path, err)
		}
	}
}

// profileSession checks the profile's [session] at path: the owner's
// default length and whether to warn (phase 2's R12.5).
func (c *checker) profileSession(path string, p kit.Params) {
	if p.Has("default") {
		if _, err := p.Duration("default"); err != nil {
			c.addErr(path, err)
		}
	}
	if p.Has("warn") {
		if _, err := p.Bool("warn"); err != nil {
			c.addErr(path, err)
		}
	}
}

// llm checks the profile's [llm] at path (phase 2's R12.7): a provider the
// app configures, or NoAI (phase 3's R7.6); a budget of at least 0; and the
// brief's time. Phase 3 adds (design D42) models, a model's id for each of
// the app's ops; and accepted, each "<provider> <YYYY-MM-DD>" of a provider
// the app configures (R7.5). Whether the models are tested is
// testedModels'.
func (c *checker) llm(path string, p kit.Params) {
	if v, ok := p["models"]; ok {
		c.models(join(path, "models"), v)
	}
	if p.Has("accepted") {
		if entries, err := p.Strings("accepted"); err != nil {
			c.addErr(path, err)
		} else {
			for i, e := range entries {
				at := index(join(path, "accepted"), i)
				if provider, _, err := parseAccepted(e); err != nil {
					c.add(at, err.Error())
				} else if !slices.Contains(c.providerNames, provider) {
					c.add(at, fmt.Sprintf("%q isn't a provider the app configures: want %s", provider, either(c.providerNames)))
				}
			}
		}
	}
	if p.Has("provider") {
		if v, err := p.String("provider"); err != nil {
			c.addErr(path, err)
		} else if v != NoAI && !slices.Contains(c.providerNames, v) {
			c.add(join(path, "provider"), fmt.Sprintf("want %s, the providers the app configures, or %q for No AI; got %q", either(c.providerNames), NoAI, v))
		}
	}
	if p.Has("daily_usd") {
		c.number(path, p, "daily_usd", 0, -1)
	}
	if p.Has("brief_at") {
		if v, err := p.String("brief_at"); err != nil {
			c.addErr(path, err)
		} else if _, err := time.Parse("15:04", v); err != nil {
			c.add(join(path, "brief_at"), fmt.Sprintf("want a local time such as \"07:35\", got %q", v))
		}
	}
}

// models checks the profile's [llm] models at path (design D42): a table of
// a model's id for each op, by the op's name, which the app must have.
func (c *checker) models(path string, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		c.add(path, `want a table of each op's model, such as { triage = "claude-opus-5-5" }`)
		return
	}
	for _, op := range slices.Sorted(maps.Keys(m)) {
		at := join(path, op)
		if _, ok := m[op].(string); !ok {
			c.add(at, "want a model's id, a string")
		} else if !slices.Contains(c.opNames, op) {
			c.add(at, fmt.Sprintf("the app has no op %q: want %s", op, either(c.opNames)))
		}
	}
}

// ModelsFile is an app's tested models, models.toml, beside its file (phase
// 3's D41).
const ModelsFile = "models.toml"

// testedModels checks the profile file's own [llm] models, own, for the
// profile's provider, the overlaid one (design D42): with No AI, any is a
// problem, since none is called; with a provider, each must be one of its
// tested models in the app's models.toml at path (D41), which, if it can't
// be read, has none.
//
// The app's own [profile.llm] models, defaults, are its developer's choice,
// like its [ops.*] models (D41), and under No AI they're ignored (D42). So a
// profile's model that's the default's for its op is no model of its own: it
// changes nothing. The setup page saves the defaults it shows into the
// profile (phase 2's draft), as such. But when the profile file chooses a
// provider itself, the defaults it leaves are called through that provider,
// so each must be one of its tested models too, if the app has a
// models.toml (the review's finding 3): a profile that chooses MiniMax and
// no models would call it with Claude's ids.
func (c *checker) testedModels(own, defaults map[string]any, provider, path string) {
	if provider != NoAI && !slices.Contains(c.providerNames, provider) {
		return // llm has said what's wrong
	}
	all, _ := own["models"].(map[string]any)
	models := map[string]string{}
	for op, v := range all {
		if id, ok := v.(string); ok && v != defaults[op] { // one that isn't a string, llm has said so
			models[op] = id
		}
	}
	if chosen, _ := own["provider"].(string); chosen != "" && chosen != NoAI {
		c.defaultModels(models, defaults, chosen, path)
	}
	if len(models) == 0 {
		return
	}
	if provider == NoAI {
		c.add("llm.models", fmt.Sprintf(`No AI (provider = %q) calls no model: take models out, or name a provider`, NoAI))
		return
	}
	tested, err := LoadModels(path)
	ids := tested.IDs(provider)
	for _, op := range slices.Sorted(maps.Keys(models)) {
		id, at := models[op], join("llm.models", op)
		switch {
		case err != nil:
			c.add(at, fmt.Sprintf("%q isn't a tested model: the app's tested models can't be read: %v", id, err))
		case len(ids) == 0:
			c.add(at, fmt.Sprintf("%q isn't a tested model: %s has none in %s", id, provider, path))
		case !slices.Contains(ids, id):
			c.add(at, fmt.Sprintf("%q isn't a tested model of %s: want %s, from %s", id, provider, either(ids), path))
		}
	}
}

// defaultModels checks the app's default models, defaults, that the
// profile's own, own, leave to the ops, for the provider the profile file
// chooses: each must be one of its tested models in the models.toml at path.
// Without a models.toml that reads, there's nothing to check them against:
// they're the developer's, as before.
func (c *checker) defaultModels(own map[string]string, defaults map[string]any, provider, path string) {
	tested, err := LoadModels(path)
	if err != nil {
		return
	}
	ids := tested.IDs(provider)
	for _, op := range slices.Sorted(maps.Keys(defaults)) {
		id, ok := defaults[op].(string)
		if _, mine := own[op]; mine || !ok || slices.Contains(ids, id) {
			continue
		}
		if len(ids) == 0 {
			c.add("llm.provider", fmt.Sprintf("%s has no tested model in %s yet: choose another provider, or No AI (%q)", provider, path, NoAI))
			return
		}
		c.add("llm.provider", fmt.Sprintf("%s has no tested model %q, the app's default for ops.%s: name one of %s in [llm] models", provider, id, op, either(ids)))
	}
}

// sessionKeys are the keys [session] takes.
var sessionKeys = []string{"default", "max", "choices", "step"}

// session checks the app's [session], if it has one (phase 2's R1.2,
// R1.8): only its keys, default, max and step durations, and neither the
// default nor a choice longer than max.
func (c *checker) session(t map[string]any) {
	if t == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(t)) {
		if !slices.Contains(sessionKeys, k) {
			c.add(join("session", k), "unknown key: [session] takes "+strings.Join(sessionKeys, ", "))
		}
	}
	cfg, err := session.ParseConfig(kit.Params(t))
	if err != nil {
		c.addErr("session", err)
		return
	}
	if cfg.Default > cfg.Max {
		c.add("session.default", fmt.Sprintf("%v is longer than session.max, %v", cfg.Default, cfg.Max))
	} else if !slices.Contains(cfg.Choices, cfg.Default) {
		names := make([]string, len(cfg.Choices))
		for i, d := range cfg.Choices {
			names[i] = d.String()
		}
		c.add("session.default", fmt.Sprintf("%v isn't one of session.choices: %s", cfg.Default, strings.Join(names, ", ")))
	}
	if _, explicit := t["choices"]; explicit {
		// The off card offers each choice as an action, and a card carries
		// at most protocol.MaxActions (R3.1, R8.6).
		if len(cfg.Choices) > protocol.MaxActions {
			c.add("session.choices", fmt.Sprintf("%d lengths; the off card offers at most %d", len(cfg.Choices), protocol.MaxActions))
		}
		for i, d := range cfg.Choices {
			if d > cfg.Max {
				c.add(index("session.choices", i), fmt.Sprintf("%v is longer than session.max, %v", d, cfg.Max))
			}
		}
	}
}

// MaxTubeLines is how many tube lines a profile may hold: the board's tube
// row shows three (the owner's choice for the pre-board review's P2,
// 2026-11-16, which settles O-7), so a fourth would never be shown.
const MaxTubeLines = 3

// profile checks the keys of the profile table t at path that the loader
// knows, where t sets them: tube_lines, a list of at most MaxTubeLines line
// ids; tube_station, a string; and [[sessions]].
func (c *checker) profile(path string, t map[string]any) {
	p := kit.Params(t)
	if p.Has("tube_lines") {
		if lines, err := p.Strings("tube_lines"); err != nil {
			c.addErr(path, err)
		} else if len(lines) > MaxTubeLines {
			c.add(join(path, "tube_lines"), fmt.Sprintf("%d lines: the board's tube row shows at most three", len(lines)))
		}
	}
	if p.Has("tube_station") {
		if _, err := p.String("tube_station"); err != nil {
			c.addErr(path, err)
		}
	}
	if v, ok := t["sessions"]; ok {
		c.sessions(join(path, "sessions"), v)
	}
	for name, check := range map[string]func(string, kit.Params){"display": c.display, "session": c.profileSession, "llm": c.llm} {
		if sub, ok := t[name]; ok {
			m, ok := sub.(map[string]any)
			if !ok {
				c.add(join(path, name), "want a table")
				continue
			}
			check(join(path, name), m)
		}
	}
}

// sessions checks the profile's [[sessions]] at path, if it has any (phase
// 2's R1.7): each entry's days, start time and length.
func (c *checker) sessions(path string, v any) {
	if v == nil {
		return
	}
	entries, ok := v.([]any)
	if !ok {
		c.add(path, "want [[sessions]] tables, each with days, at and for")
		return
	}
	for i, e := range entries {
		m, ok := e.(map[string]any)
		if !ok {
			c.add(index(path, i), "want a table with days, at and for")
			continue
		}
		if _, err := session.ParseSlot(kit.Params(m)); err != nil {
			c.addErr(index(path, i), err)
		}
	}
}

func (c *checker) source(path string, p kit.Params) {
	pack, err := p.String("pack")
	if err != nil {
		c.addErr(path, err)
	} else if c.reg != nil {
		if _, ok := c.reg.Source(pack); !ok {
			c.add(join(path, "pack"), fmt.Sprintf("unknown pack %q", pack))
		}
	}
	if p.Has("every") {
		if d, err := p.Duration("every"); err != nil {
			c.addErr(path, err)
		} else if d <= 0 { // a poll every 0 s would fetch without a pause (18.1's review, C8)
			s, _ := p.String("every")
			c.add(join(path, "every"), fmt.Sprintf("%q isn't above 0", s))
		}
	}
	c.oneOf(path, p, "sensitivity", string(kit.Public), string(kit.Private))
	c.oneOf(path, p, "llm", string(kit.LLMAllow), string(kit.LLMDeny))
}

// oneOf checks that field, if it's set, is one of the strings want.
func (c *checker) oneOf(path string, p kit.Params, field string, want ...string) {
	if !p.Has(field) {
		return
	}
	v, err := p.String(field)
	if err != nil {
		c.addErr(path, err)
	} else if !slices.Contains(want, v) {
		c.add(join(path, field), fmt.Sprintf("want %s, got %q", strings.Join(want, " or "), v))
	}
}

func (c *checker) processor(path string, p kit.Params) {
	use, err := p.String("use")
	if err != nil {
		c.addErr(path, err)
	} else if c.reg != nil {
		if _, ok := c.reg.Processor(use); !ok {
			c.add(join(path, "use"), fmt.Sprintf("unknown pack %q", use))
		}
	}
}

// policy checks [policy]: a list of CEL expressions for each class, the
// expiry durations, and each source's ceiling class.
func (c *checker) policy(pol map[string]any) {
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		path := join("policy", k)
		switch k {
		case "expire":
			exp := kit.Params(table(pol, k))
			for _, src := range slices.Sorted(maps.Keys(exp)) {
				if d, err := exp.Duration(src); err != nil {
					c.addErr(path, err)
				} else if d <= 0 { // its cards would carry no expiry the bar takes (the code review's C25)
					s, _ := exp.String(src)
					c.add(join(path, src), fmt.Sprintf("%q isn't above 0", s))
				}
			}
		case "ceilings":
			ceil := kit.Params(table(pol, k))
			for _, src := range slices.Sorted(maps.Keys(ceil)) {
				s, err := ceil.String(src)
				if err != nil {
					c.addErr(path, err)
				} else if _, err := kit.ParseClass(s); err != nil {
					c.add(join(path, src), err.Error())
				}
			}
		default:
			if _, err := kit.ParseClass(k); err != nil {
				continue
			}
			exprs, err := kit.Params(pol).Strings(k)
			if err != nil {
				c.addErr("policy", err)
				continue
			}
			for i, e := range exprs {
				c.expr(index(path, i), e)
			}
		}
	}
}

// expr checks that a policy expression type-checks in kit.PolicyEnv and is a
// bool (design D3).
func (c *checker) expr(path, e string) {
	env, err := policyEnv()
	if err != nil {
		c.add(path, err.Error())
		return
	}
	ast, iss := env.Compile(e)
	if iss.Err() != nil {
		c.add(path, "doesn't type-check: "+iss.Errors()[0].Message)
		return
	}
	if !ast.OutputType().IsExactType(cel.BoolType) {
		c.add(path, fmt.Sprintf("is a %s; want a bool", ast.OutputType()))
	}
}

// op checks an [ops.<name>] table: its model has a price (D10), and its
// per_hour cap is at least 1 (R8.5).
func (c *checker) op(path string, p kit.Params, prices map[string]any) {
	if p.Has("model") {
		model, err := p.String("model")
		if err != nil {
			c.addErr(path, err)
		} else if _, ok := prices[model]; !ok {
			c.add(join(path, "model"), fmt.Sprintf("no price for %q in [prices]", model))
		}
	}
	if p.Has("per_hour") {
		n, err := p.Int("per_hour")
		if err != nil {
			c.addErr(path, err)
		} else if n < 1 {
			c.add(join(path, "per_hour"), fmt.Sprintf("want at least 1, got %d", n))
		}
	}
}
