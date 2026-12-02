package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/share"
)

// doctorSynopsis is doctor's usage, after "llm-bar ".
const doctorSynopsis = "doctor [--json] [--live] [-c <app.toml>] [--profile <file>]"

// doctor is lane mac's (phase 3, design §Lanes): internal/doctor's checks of
// this Mac (R2, design §llm-bar doctor --json).
var doctorCmd = command{"doctor", []string{
	doctorSynopsis,
	"Check this Mac for llm-bar: its folder and key, the app, the profile, the keys, the port, the firewall, run at login, serve and the bars. --live calls each key's service once.",
}, runDoctor}

// runDoctor prints doctor's report, for people or, with --json, as design
// §llm-bar doctor --json gives it; --live tests each key that's set (R2.2).
// It exits 0 when every check passes, 1 when one fails, and 2 on a usage
// error.
func runDoctor(c *cli, args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	live := fs.Bool("live", false, "test each key that's set, with one call to its service")
	app := fs.String("c", "", "the app's TOML `file`")
	profile := fs.String("profile", "", "the owner's profile `file`; ~/.config/llm-bar/<the app's name>.toml if not given")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+doctorSynopsis)
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar doctor:", err)
		return 1
	}
	r := doctor.Run(doctor.Env{
		Home: home, App: *app, Share: share.Dir(), Profile: *profile, ProfileOf: defaultProfile,
		Registry: registry(), Getenv: os.Getenv, Live: *live,
	})
	if *asJSON {
		enc := json.NewEncoder(c.stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(r)
	} else {
		err = r.WriteText(c.stdout)
	}
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar doctor:", err)
		return 1
	}
	if !r.OK {
		return 1
	}
	return 0
}
