package repocheck_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// repo is the repository's root, from this package.
const repo = "../.."

// The live hosts, spelt in two parts so that this file doesn't name them.
const (
	tflHost       = "api." + "tfl.gov.uk"
	openMeteoHost = "api." + "open-meteo.com"
	anthropicHost = "api." + "anthropic.com"
)

// plant writes files, by slash path, into a new temporary tree.
func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// where is each violation's file:line, sorted.
func where(vs []repocheck.Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.File+":"+strconv.Itoa(v.Line))
	}
	slices.Sort(out)
	return out
}

// check runs rule on a planted tree, wanting exactly the violations at want
// (file:line), then on the repository, wanting none.
func check(t *testing.T, rule func(string) ([]repocheck.Violation, error), files map[string]string, want []string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // R13.2
	vs, err := rule(plant(t, files))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	if got := where(vs); !slices.Equal(got, want) {
		t.Errorf("on the planted tree, the rule found %q; want %q", got, want)
	}
	for _, v := range vs {
		t.Logf("planted: %s", v)
	}
	vs, err = rule(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}

// TestNoProbeFiles is B5's rule: a review's probe, a file named zz_…, is
// never left in the tree, emptied or not (the review found three tracked).
// A name that only has zz_ in it isn't one. What builds write isn't walked:
// make dist's dist/ among it (phase 3's 1.5), which git ignores.
func TestNoProbeFiles(t *testing.T) {
	check(t, repocheck.ProbeFiles, map[string]string{
		"core/pipeline/zz_probe_test.go":              "package pipeline\n",
		"device/main/app/zz_note.c":                   "",
		"cmd/llm-bar/buzz_zz_test.go":                 "package main\n",
		"docs/fizz.md":                                "zz_ in a line\n",
		"dist/llm-bar-0.3.0-darwin-arm64/zz_left.txt": "",
		"build/zz_left.txt":                           "",
		"device/build-emu/zz_left.txt":                "",
	}, []string{"core/pipeline/zz_probe_test.go:1", "device/main/app/zz_note.c:1"})
}

// TestNoProfileInRepo is R13.3's rule: no NaPTAN stop id (490…) in the
// repository outside testdata/, eval/sets/, apps/travel-bar/, docs/ and .kiro/,
// unless it's the example's, 490000173RC. A run of digits that only contains
// 490 isn't an id.
func TestNoProfileInRepo(t *testing.T) {
	other := "490" + "00777XY" // a made-up stop, spelt in two parts
	check(t, repocheck.ProfileIDs, map[string]string{
		"packs/tfl/stops.go":           "package tfl\n\n// home\nconst home = \"" + other + "\"\n",
		"README.md":                    "My stop is " + other + ".\n",
		"cmd/llm-bar/example.go":       "package main\n\nconst stop = \"490000173RC\"\n",
		"internal/x/x.go":              "package x\n\nconst unix = 1749012345\n",
		"testdata/tfl/arrivals.json":   "{\"naptanId\": \"" + other + "\"}\n",
		"eval/sets/tfl/cases.jsonl":    "{\"stop\": \"" + other + "\"}\n",
		"apps/travel-bar/llm-bar.toml": "tfl_stop = \"" + other + "\"\n",
		"docs/llm-bar.md":              other + "\n",
		".kiro/specs/x.md":             other + "\n",
	}, []string{"packs/tfl/stops.go:4", "README.md:1"})
}

// TestNoDomainWordsInCore is R10.1's rule, its grep -rniwE 'tfl|bus|buses|weather'
// over kit, core, source, llm, internal/surface and device/main/app: whole
// words, in any case. "busy" and "bus_stop" are other words, and packs and
// the device's fetcher may name their domains.
func TestNoDomainWordsInCore(t *testing.T) {
	check(t, repocheck.DomainWords, map[string]string{
		"core/router/router.go":  "package router\n\n// routes the Bus\n",
		"kit/kit.go":             "package kit\n// TfL\n",
		"llm/ops/brief/brief.go": "package brief\n\n\nconst topic = \"weather\"\n",
		"device/main/app/app.c":  "/* two buses */\n",
		"source/poll/poll.go":    "package poll\n// for the busy app\n",
		"internal/surface/s.go":  "package surface\n// a bus_stop\n",
		"packs/tfl/tfl.go":       "package tfl\n// bus\n",
		"device/main/fetch/f.c":  "/* tfl-countdown */\n",
		"internal/ctl/ctl.go":    "package ctl\n// weather\n",
	}, []string{"core/router/router.go:3", "kit/kit.go:2", "llm/ops/brief/brief.go:4", "device/main/app/app.c:1"})
}

// launches is a planted program, its refused launches marked by line.
const launches = `package main

import (
	"context"
	"os"
	"os/exec"
	run "os/exec"
	"syscall"
)

const tool = "/usr/bin/true"

func f(s string) {
	exec.Command("scutil", "--get", "LocalHostName")
	exec.Command(tool, "-n")
	exec.Command("echo", s)
	run.CommandContext(context.Background(), "sh", "-c", s)
	args := []string{"a"}
	exec.Command("ls", args...)
	_ = exec.Cmd{Path: "/bin/ls"}
	g := exec.Command
	_ = g
	os.StartProcess("/bin/ls", nil, nil)
	syscall.Exec("/bin/ls", nil, nil)
	exec.CommandContext(context.Background(), tool)
}
`

// runners is a planted program in the copied link's style
// (internal/link/provision's LocalHostName): a launch through a function
// value, allowed only when every call of it passes constants.
const runners = `package main

import "os/exec"

func local() ([]byte, error) {
	return name(func(argv ...string) ([]byte, error) {
		return exec.Command(argv[0], argv[1:]...).Output()
	})
}

func name(run func(argv ...string) ([]byte, error)) ([]byte, error) {
	return run("/usr/sbin/scutil", "--get", "LocalHostName")
}

func remote(host string) ([]byte, error) {
	return ping(host, func(argv ...string) ([]byte, error) {
		return exec.Command(argv[0], argv[1:]...).Output()
	})
}

func ping(host string, run func(argv ...string) ([]byte, error)) ([]byte, error) {
	return run("ping", "-c", "1", host)
}
`

// TestNoTextInArgv is N8's rule: every process the program starts has a
// fixed argv, so no source, LLM or device text becomes an argument. In
// non-test Go files, exec.Command and exec.CommandContext take only string
// literals and package constants, never a spread slice; and nothing builds
// an exec.Cmd by hand, passes exec.Command around, or starts a process
// another way. One indirection is followed, as herdr-pager's check does: a
// function value passed straight to a function of the package that only
// ever calls it with constants. Tests may run programs with their own
// arguments, and testdata/ isn't built.
func TestNoTextInArgv(t *testing.T) {
	check(t, repocheck.TextInArgv, map[string]string{
		"cmd/a/a.go":               launches,
		"cmd/b/b.go":               runners,
		"cmd/a/a_test.go":          "package main\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc g(s string) { exec.Command(os.Args[0], s) }\n",
		"internal/x/testdata/t.go": "package t\n\nimport \"os/exec\"\n\nfunc h(s string) { exec.Command(\"x\", s) }\n",
	}, []string{"cmd/a/a.go:16", "cmd/a/a.go:17", "cmd/a/a.go:19", "cmd/a/a.go:20", "cmd/a/a.go:21", "cmd/a/a.go:23", "cmd/a/a.go:24", "cmd/b/b.go:17"})
}

// firewall is a planted doctor in herdr-pager's form (its
// testdata/launch/firewall/ask.go): the firewall's question about this
// binary, allowed in internal/doctor only, its refused launches marked.
const firewall = `package doctor

import (
	"context"
	"os/exec"
)

const socketfilterfw = "/usr/libexec/ApplicationFirewall/socketfilterfw"

type Env struct{ Executable string }

func ownPath(env Env) string { return env.Executable }

func Run(env Env) {
	run(env, func(argv ...string) ([]byte, error) {
		return exec.CommandContext(context.Background(), argv[0], argv[1:]...).Output()
	})
}

func run(env Env, cmd func(argv ...string) ([]byte, error)) {
	cmd(socketfilterfw, "--getglobalstate")
	cmd(socketfilterfw, "--getappblocked", ownPath(env))
}

func direct(env Env) error {
	return exec.Command("/usr/libexec/ApplicationFirewall/socketfilterfw", "--getappblocked", ownPath(env)).Run()
}

func field(env Env) error {
	return exec.Command(socketfilterfw, "--getappblocked", env.Executable).Run() // refused: not ownPath's result
}

func otherQuestion(env Env) error {
	return exec.Command(socketfilterfw, "--unblockapp", ownPath(env)).Run() // refused: another question
}

func otherProgram(env Env) error {
	return exec.Command("/bin/rm", ownPath(env)).Run() // refused: another program
}

func notLast(env Env) error {
	return exec.Command(socketfilterfw, ownPath(env), "--getappblocked").Run() // refused: not last
}

func extra(env Env) error {
	return exec.Command(socketfilterfw, "--getappblocked", ownPath(env), "-x").Run() // refused: a word after it
}

func value(env Env) error {
	p := ownPath
	return exec.Command(socketfilterfw, "--getappblocked", p(env)).Run() // refused: a function value
}

func shadowed(ownPath func(Env) string, env Env) error {
	return exec.Command(socketfilterfw, "--getappblocked", ownPath(env)).Run() // refused: a parameter named ownPath
}

func local(env Env) error {
	ownPath := func(Env) string { return "/bin/sh" }
	return exec.Command(socketfilterfw, "--getappblocked", ownPath(env)).Run() // refused: a local named ownPath
}

func viaRunner(env Env) {
	other(env, func(argv ...string) ([]byte, error) {
		return exec.Command(argv[0], argv[1:]...).Output() // refused: its runner asks another question
	})
}

func other(env Env, c func(argv ...string) ([]byte, error)) {
	c(socketfilterfw, "--unblockapp", ownPath(env))
}
`

// TestFirewallAsksOnlyAboutItself is N8's one exception (the owner's
// decision of 2026-11-25, ADR 0023, as herdr-pager's checkpoint 7.2):
// doctor asks the firewall `socketfilterfw --getappblocked <this binary's
// own path>`, the path as the direct result of ownPath, internal/doctor's
// own function. Any other word there, question, program or package is
// refused, and so is a value or a parameter or local named ownPath.
func TestFirewallAsksOnlyAboutItself(t *testing.T) {
	check(t, repocheck.TextInArgv, map[string]string{
		"internal/doctor/ask.go": firewall,
		"internal/setup/ask.go":  firewall,
	}, []string{
		"internal/doctor/ask.go:30", "internal/doctor/ask.go:34", "internal/doctor/ask.go:38", "internal/doctor/ask.go:42",
		"internal/doctor/ask.go:46", "internal/doctor/ask.go:51", "internal/doctor/ask.go:55", "internal/doctor/ask.go:60",
		"internal/doctor/ask.go:65",
		"internal/setup/ask.go:16", "internal/setup/ask.go:26",
		"internal/setup/ask.go:30", "internal/setup/ask.go:34", "internal/setup/ask.go:38", "internal/setup/ask.go:42",
		"internal/setup/ask.go:46", "internal/setup/ask.go:51", "internal/setup/ask.go:55", "internal/setup/ask.go:60",
		"internal/setup/ask.go:65",
	})
}

// TestFirmwareTargetsOnlyInTheLink is R1.3's rule, the phase's gate G2 (task
// 18.1): under device/main, only net/ssh_link.c includes libssh's headers or
// checks CONFIG_IDF_TARGET, in a C source or header.
//
// The repository breaks it in one place, kept for the owner (open item
// O-21): prov/emu_restart.c, copied from herdr-pager, makes esp_restart() a
// reset in the kit's emulator, which ends the product on any other exit, and
// the kit v0.1.0 has no restart of its own. Anything more fails.
func TestFirmwareTargetsOnlyInTheLink(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	vs, err := repocheck.FirmwareTargets(plant(t, map[string]string{
		"device/main/net/ssh_link.c":      "#include <libssh/libssh.h>\n#if CONFIG_IDF_TARGET_LINUX\n#endif\n",
		"device/main/platform/settings.c": "#include \"x.h\"\n\n#if !CONFIG_IDF_TARGET_LINUX\n#endif\n",
		"device/main/ui/ui.h":             "#include \"libssh/libssh.h\"\n",
		"device/main/app/app.c":           "/* no libssh here */\n",
		"device/main/ORIGIN.md":           "CONFIG_IDF_TARGET in prose\n",
		"device/test_host/t.c":            "#if CONFIG_IDF_TARGET_LINUX\n#endif\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := where(vs), []string{"device/main/platform/settings.c:3", "device/main/ui/ui.h:1"}; !slices.Equal(got, want) {
		t.Errorf("on the planted tree, the rule found %q; want %q", got, want)
	}
	if vs, err = repocheck.FirmwareTargets(repo); err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if v.File != "device/main/prov/emu_restart.c" {
			t.Errorf("the repository: %s", v)
		}
	}
}

// TestFirmwareRunsNoServer is R9.7's rule (task 18.1): the device dials out
// and never runs a network server, so no firmware source listens, binds, or
// starts an HTTP, SSH or mDNS server. A function of the app's own named
// accept, and the HTTP client, are not servers. The board's check is K10.
func TestFirmwareRunsNoServer(t *testing.T) {
	check(t, repocheck.DeviceServers, map[string]string{
		"device/main/net/a.c":       "int f(int s) {\n  return listen(s, 1);\n}\n",
		"device/main/net/b.c":       "\n\nlwip_bind(s, a, n);\n",
		"device/main/net/c.c":       "ssh_bind b = ssh_bind_new();\n",
		"device/main/fetch/d.c":     "#include \"esp_http_server.h\"\n",
		"device/main/app/pairing.c": "static void accept(s_t *s);\n/* a listener */\n",
		"device/main/fetch/e.c":     "#include \"esp_http_client.h\"\n",
	}, []string{"device/main/fetch/d.c:1", "device/main/net/a.c:2", "device/main/net/b.c:3", "device/main/net/c.c:1"})
}

// TestFirmwarePinsTheKit is R1.1's rule, the pin half of the phase's gate G1
// (task 18.1), turned round for publishing (phase 4's R5.1, R5.2, D59; task
// 1.3): the firmware's manifest takes lcd349 from the kit's public git
// repository at v0.2.2 (phase 3's decision 13), never from a local file://
// repository or another URL, and nothing has an override_path.
func TestFirmwarePinsTheKit(t *testing.T) {
	const pinned = "dependencies:\n  lcd349:\n    git: \"https://github.com/MaverickHQ/lcd349-kit.git\"\n    path: \"components/lcd349\"\n    version: \"v0.2.2\"\n"
	cases := []struct {
		name, manifest string
		want           []string
	}{
		{"pinned", pinned, nil},
		{"from a local repository", strings.Replace(pinned, "https://github.com/MaverickHQ/lcd349-kit.git", "file:///kit", 1), []string{"device/main/idf_component.yml:3"}},
		{"from another repository", strings.Replace(pinned, "MaverickHQ/lcd349-kit", "someone/lcd349-kit", 1), []string{"device/main/idf_component.yml:3"}},
		{"another tag", strings.Replace(pinned, "v0.2.2", "v0.1.0", 1), []string{"device/main/idf_component.yml:5"}},
		{"from the registry", "dependencies:\n  lcd349:\n    version: \"v0.2.2\"\n", []string{"device/main/idf_component.yml:2"}},
		{"overridden", pinned + "    override_path: \"../../kit\"\n", []string{"device/main/idf_component.yml:6"}},
		{"a later entry's version", "dependencies:\n  lcd349:\n    git: \"https://github.com/MaverickHQ/lcd349-kit.git\"\n  other:\n    version: \"v0.1.0\"\n", []string{"device/main/idf_component.yml:2"}},
		{"no kit", "dependencies:\n  idf: \">=5.5\"\n", []string{"device/main/idf_component.yml:1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			check(t, repocheck.KitPin, map[string]string{"device/main/idf_component.yml": c.manifest}, c.want)
		})
	}
}

// TestThirdPartyListsEveryModule is R1.5's and N7's rule over the host's
// modules (task 18.1): every module go.mod requires, direct or indirect, has
// a row in THIRD_PARTY.md at its exact version, named whole or by the end of
// its path, and none of those rows is GPL. The LGPL is allowed (N7).
func TestThirdPartyListsEveryModule(t *testing.T) {
	check(t, repocheck.ThirdParty, map[string]string{
		"go.mod": "module x\n\ngo 1.26.0\n\ntoolchain go1.26.10\n\nrequire (\n" +
			"\tgithub.com/a/one v1.1.1\n" + // 8: listed
			"\tgithub.com/a/two v0.2.0\n" + // 9: listed at another version
			"\tgithub.com/b/three/v2 v2.0.0 // indirect\n" + // 10: listed by the end of its path
			"\tgithub.com/c/gpl v1.0.0\n" + // 11: GPL
			"\tgithub.com/c/lgpl v1.0.0\n" + // 12: LGPL
			"\tgithub.com/d/missing v1.0.0\n" + // 13: no row
			")\n\nrequire github.com/e/single v0.0.1\n", // 16: no row
		"THIRD_PARTY.md": "| Module | Version | Licence |\n|---|---|---|\n" +
			"| `github.com/a/one` | v1.1.1 | MIT |\n" +
			"| `github.com/a/two` | v0.2.1 | MIT |\n" +
			"| `github.com/b/one`, `three/v2` | v1.0.0, v2.0.0 | MIT |\n" +
			"| `github.com/c/gpl` | v1.0.0 | GPL-3.0 |\n" +
			"| `github.com/c/lgpl` | v1.0.0 | LGPL-2.1 |\n" +
			"`github.com/e/single` v0.0.1 in prose, not a row\n",
	}, []string{"go.mod:11", "go.mod:13", "go.mod:16", "go.mod:9"})
}

// TestNoLiveHostsOutsideLiveTests is R13.1's rule: the live APIs' hosts
// appear only in packs' defaults.go, tools/capture, testdata/capture.toml and
// *_live_test.go files (design §Test strategy). Markdown is prose and can't
// reach a host, so it's exempt; a subdomain such as the Countdown feed's is
// another host.
func TestNoLiveHostsOutsideLiveTests(t *testing.T) {
	check(t, repocheck.LiveHosts, map[string]string{
		"core/fetch.go":                 "package core\n\nconst u = \"https://" + tflHost + "/Line\"\n",
		"testdata/other.json":           "{\"url\": \"https://" + openMeteoHost + "/v1\"}\n",
		"llm/client/client.go":          "package client\n// " + anthropicHost + "\n",
		"packs/tfl/defaults.go":         "package tfl\n\nconst base = \"https://" + tflHost + "\"\n",
		"packs/weather/defaults.go":     "package weather\n\nconst base = \"https://" + openMeteoHost + "\"\n",
		"tools/capture/main.go":         "package main\n// " + tflHost + "\n",
		"testdata/capture.toml":         "url = \"https://" + tflHost + "/StopPoint\"\n",
		"eval/gate/triage_live_test.go": "package gate\n// " + anthropicHost + "\n",
		"apps/travel-bar/llm-bar.toml":  "url = \"https://countdown." + tflHost + "/interfaces\"\n",
		"docs/llm-bar.md":               "Requests go to `" + tflHost + "` and `" + anthropicHost + "`.\n",
		"build/log.txt":                 tflHost + "\n",
	}, []string{"core/fetch.go:3", "testdata/other.json:1", "llm/client/client.go:2"})
}
