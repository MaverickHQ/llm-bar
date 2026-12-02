// Package config loads an app: its TOML file, the owner's profile overlay
// and the secrets file, with ${…} references resolved, and every problem
// named by file, line and field (design §Architecture, seam S1-12; R2.1).
package config

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
)

// An App is a loaded app config.
type App struct {
	// Sources are the [sources.<name>] tables, by name.
	Sources []Source
	// Processors are the [[processors]] entries, in the file's order.
	Processors []Processor
	// Ops are the [ops.<name>] tables, by name.
	Ops     []Op
	Profile Profile
	// DailyUSD is budget.daily_usd: past it in a day, no API call until
	// local midnight (R8.4). It's always more than 0.
	DailyUSD float64
	// Ceilings are each source's ceiling (R4.2): the lower of its pack's and
	// the app's policy.ceilings, by the app's name for the source. A source
	// whose pack has none and the app sets none has none.
	Ceilings map[string]kit.Class
	// Policy is [policy]'s CEL expressions, by class (R4.1). Expire is
	// policy.expire, by source and "default". MaxTonesPerHour is
	// policy.tones.max_per_hour, 0 if unset (R4.4).
	Policy          map[kit.Class][]string
	Expire          map[string]time.Duration
	MaxTonesPerHour int
	// Prices are [prices], by model (D10).
	Prices map[string]Price
	// Listen is server.listen, "" if unset (D11).
	Listen string
	// Surface is [surface] (R9.2).
	Surface Surface
	// Name is [app] name, "" if unset: the off card names the app (phase
	// 2's R3.1).
	Name string
	// Credit and Disclaimer are [app] credit and disclaimer, "" if unset: the
	// credits screen's first line, the app's own, and its last, around the
	// packs' credits (phase 2's R14.2, checkpoint 11.2's F11).
	Credit, Disclaimer string
	// Providers are [llm.providers], by name, with "claude" always there
	// (R8.8).
	Providers map[string]Provider
	// ChosenProvider is the provider the profile file names itself, its
	// [llm] provider, or "" if it names none and the app's default stands.
	// Its terms are the owner's to accept (phase 3's R7.5): NeedsOwner.
	ChosenProvider string
	// Secrets are the secrets file's tables, by pack (D14).
	Secrets Secrets
	// Session is the app's [session], with the profile's [[sessions]] as
	// its schedule, or nil for an app without one, which is always on
	// (phase 2's R1.8). Its Location is left for the runtime to set.
	Session *session.Config
}

// A Price is one model's [prices] entry, USD per million tokens.
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
}

// Surface is the app's [surface]: the device to show cards on, and what its
// setup gives it.
type Surface struct {
	Device  string
	Screens []string
	// Buttons map each button and press, such as "BOOT.short", to a verb.
	Buttons map[string]string
	// Offline is surface.offline, nil if unset (R9.6).
	Offline *Offline
	// Display is surface.display, the look (phase 2's R6.4–R6.6): its theme,
	// bright and dim, nil if unset.
	Display *Display
}

// Offline is what the device fetches itself when the link is down.
type Offline struct {
	URL, Format string
	EveryS      int
}

// Secrets are the secrets file's tables, by pack: each pack's settings by
// name, such as its app_key. Nothing may print or log them; fmt prints them
// as [redacted].
type Secrets map[string]map[string]string

func (Secrets) String() string   { return "[redacted]" }
func (Secrets) GoString() string { return "[redacted]" }

// A Source is one [sources.<name>] table.
type Source struct {
	// Name is the app's name for it, the table's.
	Name string
	// Pack is the registered source it runs, "<pack>.<name>".
	Pack string
	// Sensitivity is the table's sensitivity, or else the pack's, or else
	// public.
	Sensitivity kit.Sensitivity
	// LLM is whether the source's text may go to the LLM API: the table's
	// llm, or else the pack's, or else allow for a public source and deny for
	// a private one (R2.8, R10.3).
	LLM kit.LLMAccess
	// Params are the table's settings.
	Params kit.Params
}

// A Processor is one [[processors]] entry.
type Processor struct {
	// Use is the registered processor it runs: "<pack>.<name>", or a core
	// processor's bare name.
	Use string
	// Params are the entry's settings.
	Params kit.Params
}

// An Op is one [ops.<name>] table.
type Op struct {
	// Name is the op's, the table's: triage, brief or ask.
	Name string
	// Provider is the provider it calls, a key of App.Providers: the
	// table's provider, or else "claude" (R8.8). NoAI is none: it makes no
	// call (phase 3's D43).
	Provider string
	// Params are the table's settings.
	Params kit.Params
}

// A Provider is one [llm.providers.<name>] table: an endpoint that speaks
// the Anthropic Messages API (R8.8, ADR 0007).
type Provider struct {
	// BaseURL is the endpoint, "" for the SDK's own (Claude's).
	BaseURL string
	// Key is the API key, resolved from secrets.toml or the environment; ""
	// leaves it to the SDK (ANTHROPIC_API_KEY, or ant auth's profile).
	Key Secret
	// KeyFrom is where the key comes from, as the app writes it, such as
	// "secret:minimax_api_key" or "env:ANTHROPIC_API_KEY"; "" for the SDK's.
	KeyFrom string
	// Structured is how the provider gives structured output: output_config,
	// or tool, a forced tool carrying the op's schema.
	Structured string
	// Effort is whether it takes output_config.effort.
	Effort bool
}

// A Secret is a key: it prints as [redacted], never as itself.
type Secret string

func (Secret) String() string   { return "[redacted]" }
func (Secret) GoString() string { return "[redacted]" }

// DefaultProvider is "claude" when the app doesn't define it: the SDK's
// endpoint and key, structured output through output_config, and effort.
var DefaultProvider = Provider{Structured: "output_config", Effort: true}

// A Profile is the app's [profile], with the owner's overlay applied (D9),
// parsed and checked (F20).
type Profile struct {
	Lines []string
	// Timezone is profile.timezone as written, "" if unset; Location is it
	// loaded, UTC if unset.
	Timezone string
	Location *time.Location
	// Windows are profile.windows, parsed, by name, and WindowText each as
	// written, "<days> <at>", for the ops' prompt.
	Windows    map[string]router.Window
	WindowText map[string]string
	// QuietHours is profile.quiet_hours, parsed; the zero Window if unset.
	QuietHours router.Window
	// TubeLines are the owner's tube lines, by their line ids, such as
	// "victoria", and TubeStation their station: a fact for triage, never a
	// query (phase 2's R4.1, R4.2).
	TubeLines   []string
	TubeStation string
	// Places are the profile's [places.<name>], in order (Load's placesOf).
	Places  []Place
	Display Display
	Session ProfileSession
	LLM     ProfileLLM
}

// Display is the profile's [display] (phase 2's R6.5, R6.6): the theme, the
// backlight's bright and dim levels (0–100), the tones an hour, and whether
// the board shows the tube row.
type Display struct {
	Theme        string
	Bright, Dim  int
	TonesPerHour int
	TubeOnBoard  bool
}

// ProfileSession is the profile's [session] (phase 2's R12.5): the owner's
// session length, and whether the board warns before a session ends (R1.5),
// which it does unless the profile says warn = false.
type ProfileSession struct {
	Default time.Duration
	Warn    bool
}

// NoAI is the provider of No AI (phase 3's R7.6, design D43): the profile's
// [llm] provider = "none". An op on it calls no provider, and uses its
// template, as at the daily cap. It's never one of App.Providers.
const NoAI = "none"

// ProfileLLM is the profile's [llm] (phase 2's R12.7): the provider the ops
// call, or NoAI; the day's budget in USD; and the brief's local time. Phase
// 3 adds (design D42) the providers whose terms the owner has accepted, each
// as written, "<provider> <YYYY-MM-DD>" (R7.5). Its models, by op, are read
// by the app's ops as ${profile.llm.models.<op>}, so each op's Params hold
// its own.
type ProfileLLM struct {
	Provider string
	DailyUSD float64
	BriefAt  string
	Accepted []string
}

// A Problem is one thing wrong with the config, where it is: the file, the
// line (0 when there's no line, such as a file that can't be read) and the
// field.
type Problem struct {
	File  string
	Line  int
	Field string
	What  string
	// Missing is the problem's kind (phase 3's D52): something the profile
	// file hasn't set yet, which the app's defaults may fill for serve; or,
	// false, something wrong, a value that can't be right. Load gives
	// missing problems only WithMissing.
	Missing bool
}

// String is check's form of the problem: file:line: field: problem. A
// problem with the whole file, such as its mode, is file: problem. A
// missing one says so: file:line: field: missing: problem (D52).
func (p Problem) String() string {
	s := p.File
	if p.Line > 0 {
		s += ":" + strconv.Itoa(p.Line)
	}
	if p.Field != "" {
		s += ": " + p.Field
	}
	if p.Missing {
		s += ": missing"
	}
	return s + ": " + p.What
}

// An Option changes how Load loads.
type Option func(*options)

type options struct {
	reg     *kit.Registry
	missing bool
}

// WithRegistry checks the app's sources and processors against what the
// packs registered in r.
func WithRegistry(r *kit.Registry) Option { return func(o *options) { o.reg = r } }

// WithMissing also gives, as missing problems (phase 3's D52), each part of
// the profile that the profile file hasn't set itself.
func WithMissing() Option { return func(o *options) { o.missing = true } }

// Load loads the app at path app, overlaid by the profile file at profile
// and with the secrets file at secrets; profile and secrets may be "".
func Load(app, profile, secrets string, opts ...Option) (App, []Problem) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	raw, ls, p := readTOML(app)
	if p != nil {
		return App{}, []Problem{*p}
	}
	c := checker{file: app, ls: ls, reg: o.reg, providerNames: providers(raw), opNames: slices.Sorted(maps.Keys(table(raw, "ops")))}
	// The profile's own keys are checked where they're written: the app's
	// [profile] before the overlay, and the profile file's top level.
	c.profile("profile", table(raw, "profile"))
	pc := &c // the profile file's checker: the app's, without one
	var over map[string]any
	if profile != "" {
		var pls lines
		var p *Problem
		if over, pls, p = readTOML(profile); p != nil {
			return App{}, []Problem{*p}
		}
		pc = &checker{file: profile, ls: pls, reg: o.reg, providerNames: c.providerNames, opNames: c.opNames}
		pc.profile("", over)
		prof := table(raw, "profile")
		if prof == nil {
			prof = map[string]any{}
			raw["profile"] = prof
		}
		pc.profileKeys(over, prof)
		PhaseOneRoutes(over)
		if o.missing {
			pc.missing(over, prof)
		}
		appModels := maps.Clone(table(table(prof, "llm"), "models")) // before the overlay merges into it
		overlay(prof, over)
		provider, _ := kit.Params(table(prof, "llm")).String("provider")
		pc.testedModels(table(over, "llm"), appModels, provider, filepath.Join(filepath.Dir(app), ModelsFile))
	}
	var a App
	a.ChosenProvider, _ = kit.Params(table(over, "llm")).String("provider")
	// Before the references resolve, so ${profile.lines} sees its default.
	a.Profile.Places = placesOf(&c, pc, table(raw, "profile"), table(over, "places"))
	resolve(raw, "", raw, func(field, ref string) { c.add(field, "unknown reference "+ref) })
	c.check(raw)
	sources := table(raw, "sources")
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		a.Sources = append(a.Sources, newSource(name, table(sources, name), o.reg))
	}
	c.briefUses(table(table(raw, "ops"), "brief"), a.Sources)
	problems := c.problems
	if pc != &c {
		problems = append(problems, pc.problems...)
	}
	procs, _ := raw["processors"].([]any)
	for _, e := range procs {
		t, _ := e.(map[string]any)
		use, _ := t["use"].(string)
		a.Processors = append(a.Processors, Processor{Use: use, Params: t})
	}
	ops := table(raw, "ops")
	for _, name := range slices.Sorted(maps.Keys(ops)) {
		a.Ops = append(a.Ops, Op{Name: name, Params: table(ops, name)})
	}
	prof := kit.Params(table(raw, "profile"))
	a.Profile.Lines, _ = prof.Strings("lines")
	a.Profile.TubeLines, _ = prof.Strings("tube_lines")
	a.Profile.TubeStation, _ = prof.String("tube_station")
	a.Profile.Display, a.Profile.Session, a.Profile.LLM = profileTables(prof)
	// The terms are the owner's to accept: the profile file's accepted alone,
	// never an app's (R7.5; the review's finding 7).
	a.Profile.LLM.Accepted, _ = kit.Params(table(over, "llm")).Strings("accepted")
	a.Session = appSession(raw)
	a.DailyUSD = dailyUSD(nil, table(raw, "budget"))
	if secrets != "" {
		var p *Problem
		if a.Secrets, p = readSecrets(secrets); p != nil {
			problems = append(problems, *p)
		}
	}
	// What check couldn't see before (F20): the profile parsed, each source
	// and processor made from its resolved settings without fetching, and
	// the windows the policy names.
	c.problems = nil
	pcSaid := len(pc.problems) // the profile file's, in problems already
	c.parseProfile(pc, over, &a.Profile, table(raw, "profile"))
	c.build(a, raw)
	c.inWindow(table(raw, "policy"), a.Profile.Windows)
	c.briefWindow(table(table(raw, "ops"), "brief"), a.Profile.Windows)
	a.Ceilings = c.ceilings(table(table(raw, "policy"), "ceilings"), a.Sources)
	c.typed(&a, raw)
	c.creditCount(a)
	c.providers(&a, raw)
	problems = append(problems, c.problems...)
	if pc != &c {
		problems = append(problems, pc.problems[pcSaid:]...)
	}
	slices.SortStableFunc(problems, func(x, y Problem) int {
		return cmp.Or(cmp.Compare(x.File, y.File), cmp.Compare(x.Line, y.Line), cmp.Compare(x.Field, y.Field))
	})
	return a, problems
}

// newSource is the source the app names name, from its table t. Its pack's
// definition in reg, if there's a reg, gives the defaults the table doesn't
// set (R2.8, R10.3):
//   - Sensitivity is the table's, or else the pack's, or else public;
//   - LLM is the table's, or else the pack's, or else allow for a public
//     source and deny for a private one.
func newSource(name string, t map[string]any, reg *kit.Registry) Source {
	pack, _ := t["pack"].(string)
	var def kit.SourceDef
	if reg != nil {
		def, _ = reg.Source(pack)
	}
	s := Source{Name: name, Pack: pack, Sensitivity: def.Sensitivity, LLM: def.LLM, Params: t}
	if v, ok := t["sensitivity"].(string); ok {
		s.Sensitivity = kit.Sensitivity(v)
	}
	if s.Sensitivity == "" {
		s.Sensitivity = kit.Public
	}
	if v, ok := t["llm"].(string); ok {
		s.LLM = kit.LLMAccess(v)
	}
	if s.LLM == "" {
		s.LLM = kit.LLMDeny
		if s.Sensitivity == kit.Public {
			s.LLM = kit.LLMAllow
		}
	}
	return s
}

// profileTables are the profile's [display], [session] and [llm], with
// what's unset or doesn't parse left zero: the checker has reported it.
func profileTables(prof kit.Params) (Display, ProfileSession, ProfileLLM) {
	disp := kit.Params(table(prof, "display"))
	var d Display
	d.Theme, _ = disp.String("theme")
	bright, _ := disp.Int("bright")
	dim, _ := disp.Int("dim")
	tones, _ := disp.Int("tones_per_hour")
	d.Bright, d.Dim, d.TonesPerHour = int(bright), int(dim), int(tones)
	d.TubeOnBoard, _ = disp.Bool("tube_on_board")
	sess := kit.Params(table(prof, "session"))
	s := ProfileSession{Warn: true}
	s.Default, _ = sess.Duration("default")
	if sess.Has("warn") {
		s.Warn, _ = sess.Bool("warn")
	}
	l := kit.Params(table(prof, "llm"))
	var m ProfileLLM
	m.Provider, _ = l.String("provider")
	m.DailyUSD, _ = l.Float("daily_usd")
	m.BriefAt, _ = l.String("brief_at")
	return d, s, m
}

// providers are the LLM providers the app configures, its
// [llm.providers.<name>] tables (ADR 0007), sorted; or claude, phase 1's one
// client, if it has none.
func providers(raw map[string]any) []string {
	ps := table(table(raw, "llm"), "providers")
	if len(ps) == 0 {
		return []string{"claude"}
	}
	return slices.Sorted(maps.Keys(ps))
}

// appSession is the app's [session] with the profile's [[sessions]] as its
// schedule, or nil if it has none. What doesn't parse is left out: the
// checker has reported it.
func appSession(raw map[string]any) *session.Config {
	t := table(raw, "session")
	if t == nil {
		return nil
	}
	cfg, err := session.ParseConfig(t)
	if err != nil {
		return nil
	}
	entries, _ := table(raw, "profile")["sessions"].([]any)
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if slot, err := session.ParseSlot(m); err == nil {
			cfg.Schedule = append(cfg.Schedule, slot)
		}
	}
	return &cfg
}

// readTOML reads and decodes the TOML file at path, and indexes its lines.
func readTOML(path string) (map[string]any, lines, *Problem) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, &Problem{File: path, What: err.Error()}
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, nil, &Problem{File: path, What: err.Error()}
	}
	return doc, lineIndex(data), nil
}

// PhaseOneRoutes gives each place the profile file over writes without
// routes the file's own lines as its routes, if it sets lines: phase 1's
// form, the lines at the top and the places without routes. So overlay
// doesn't keep the app's routes for it, the example's, which never call at
// the owner's stop (checkpoint 11.2's F1). A file that sets no lines keeps
// the app's routes, as D9's overlay does. The setup page's draft applies
// the same rule (F12). Phase 1's lines held the tube lines too, and a tube
// line's id, such as "hammersmith-city", is no route: the places take only
// the lines a route can be, and the lines keep every line, the disruptions'.
func PhaseOneRoutes(over map[string]any) {
	lines, err := kit.Params(over).Strings("lines")
	if err != nil || len(lines) == 0 {
		return
	}
	var routes []any
	for _, l := range lines {
		if routeNameShape.MatchString(l) {
			routes = append(routes, l)
		}
	}
	for _, v := range table(over, "places") {
		if t, ok := v.(map[string]any); ok && !kit.Params(t).Has("routes") {
			t["routes"] = slices.Clone(routes)
		}
	}
}

// overlay sets over's values in base, in place: a table merges into base's
// table of the same name, key by key, and anything else replaces base's
// value. So a profile file that sets only [places.home] walk keeps the app's
// stop and direction (D9).
func overlay(base, over map[string]any) {
	for k, v := range over {
		bt, bok := base[k].(map[string]any)
		ot, ook := v.(map[string]any)
		if bok && ook {
			overlay(bt, ot)
			continue
		}
		base[k] = v
	}
}
