package config_test

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
)

// demoRegistry is a registry with a test pack, demo, whose one source is
// demo.feed: the apps in testdata/ use it, so that only bad_unknown_pack's
// pack is unknown.
func demoRegistry() *kit.Registry {
	r := &kit.Registry{}
	r.AddSource("demo.feed", kit.SourceDef{Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Public, LLM: kit.LLMAllow,
		// The test pack's source refuses lines that aren't a list of strings.
		Poll: func(p kit.Params, _ map[string]string) (kit.Poll, error) {
			if p.Has("lines") {
				if _, err := p.Strings("lines"); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}})
	// Its private push source's cards may reach show at most.
	r.AddSource("demo.notes", kit.SourceDef{Kind: kit.KindPush, Ceiling: kit.Show, Sensitivity: kit.Private, LLM: kit.LLMDeny})
	// Its processor refuses a walk that isn't a duration.
	r.AddProcessor("demo.step", func(p kit.Params) (kit.Processor, error) {
		if p.Has("walk") {
			if _, err := p.Duration("walk"); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return r
}

// wantLine is a bad file's first line, the problem it should give, written
// by hand: "# want <line>: <field>: <text the problem contains>".
var wantLine = regexp.MustCompile(`^# want (\d+): (\S+): (.+)\n`)

// TestEachBadFileGivesItsProblem checks that each bad file in testdata/
// gives the one problem its first line names, at that line and field (seam
// S1-12; R2.1, D3, D10).
func TestEachBadFileGivesItsProblem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	files, err := filepath.Glob("testdata/bad_*.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"unknown_pack", "duration", "cel", "ceiling", "price", "per_hour"} {
		if _, err := os.Stat("testdata/bad_" + name + ".toml"); err != nil {
			t.Errorf("no bad file for %s: %v", name, err)
		}
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := wantLine.FindSubmatch(data)
		if m == nil {
			t.Errorf("%s has no # want line", file)
			continue
		}
		line, _ := strconv.Atoi(string(m[1]))
		field, what := string(m[2]), string(m[3])
		_, problems := config.Load(file, "", "", config.WithRegistry(demoRegistry()))
		if len(problems) != 1 {
			t.Errorf("%s: problems %q; want one, %d: %s: …%s…", file, problems, line, field, what)
			continue
		}
		p := problems[0]
		if p.File != file || p.Line != line || p.Field != field || !strings.Contains(p.What, what) {
			t.Errorf("%s: problem %s; want %s:%d: %s: …%s…", file, p, file, line, field, what)
		}
	}
}

// TestCeilingsAreTheLower (S1-12, F21, R4.2, R10.3): a source's ceiling is
// the lower of its pack's and the app's. The feed's pack allows interrupt
// and the app lowers it to show; the notes' pack allows show and the app
// sets none; the app can't raise the notes to interrupt
// (bad_ceiling_raise.toml), and if it tries, show still holds.
func TestCeilingsAreTheLower(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, c := range []struct {
		ceilings string
		want     map[string]kit.Class
	}{
		{"feed = \"show\"\n", map[string]kit.Class{"feed": kit.Show, "notes": kit.Show}},
		{"notes = \"interrupt\"\n", map[string]kit.Class{"feed": kit.Interrupt, "notes": kit.Show}},
	} {
		path := filepath.Join(t.TempDir(), "app.toml")
		app := "[app]\nname = \"demo\"\n\n[sources.feed]\npack = \"demo.feed\"\n\n[sources.notes]\npack = \"demo.notes\"\n\n[policy.ceilings]\n" + c.ceilings
		if err := os.WriteFile(path, []byte(app), 0o600); err != nil {
			t.Fatal(err)
		}
		a, _ := config.Load(path, "", "", config.WithRegistry(demoRegistry()))
		if !maps.Equal(a.Ceilings, c.want) {
			t.Errorf("with ceilings %q, Ceilings is %v; want %v", c.ceilings, a.Ceilings, c.want)
		}
	}
}

// TestDailyUSDNeverFailsOpen (S1-12, F8, R8.4): budget.daily_usd is the
// app's when it's a number above 0, and the documented 1.00 when the app has
// none, so there's always a cap. A string, 0 or a negative is a problem
// (bad_daily_usd*.toml, checked by TestEachBadFileGivesItsProblem).
func TestDailyUSDNeverFailsOpen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for _, c := range []struct {
		name, budget string
		want         float64
	}{
		{"set", "[budget]\ndaily_usd = 2.50\n", 2.50},
		{"an integer", "[budget]\ndaily_usd = 3\n", 3},
		{"no daily_usd", "[budget]\n", 1.00},
		{"no [budget]", "", 1.00},
	} {
		path := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "_")+".toml")
		if err := os.WriteFile(path, []byte("[app]\nname = \"demo\"\n\n"+c.budget), 0o600); err != nil {
			t.Fatal(err)
		}
		app, problems := config.Load(path, "", "", config.WithRegistry(demoRegistry()))
		if len(problems) > 0 {
			t.Errorf("%s: problems %q; want none", c.name, problems)
		}
		if app.DailyUSD != c.want {
			t.Errorf("%s: DailyUSD is %v; want %v", c.name, app.DailyUSD, c.want)
		}
	}
}
