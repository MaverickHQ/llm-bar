package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// setupSynopsis is setup's usage, after "llm-bar ".
const setupSynopsis = "setup -c <app.toml> [--profile <file>] [--firmware <dir>] [--no-open]"

// setup is lane setup's (phase 2's group 7).
var setupCmd = command{"setup", []string{
	setupSynopsis,
	"Serve the setup page for the app's profile (~/.config/llm-bar/<app>.toml unless --profile says) on 127.0.0.1 behind a one-time token and a key, and open it unless --no-open.",
}, runSetup}

// runSetup serves the setup page (phase 2's R12.1) until Ctrl-C. It prints
// the page's address, with its one-time token and its key (phase 3's D53),
// as the only line on stdout, and opens it in the browser unless --no-open.
// The key is in that address alone. It exits 0 when it stops, 2 on a usage
// error, and 1 if it can't serve.
func runSetup(c *cli, args []string) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	app := fs.String("c", "", "the app's TOML `file`; the share folder's travel-bar if not given and there is one")
	profile := fs.String("profile", "", "the owner's profile `file`, which the page writes; ~/.config/llm-bar/<the app's name>.toml if not given")
	firmware := fs.String("firmware", "", "the firmware the page flashes: a `folder` with manifest.json, or an ESP-IDF build directory; the share folder's firmware/ if not given")
	noOpen := fs.Bool("no-open", false, "print the page's address, and don't open it in the browser")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	*app = appOrShare(*app) // phase 3's D47
	*firmware = firmwareOrShare(*firmware)
	if *app == "" || fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+setupSynopsis)
		return 2
	}
	if *profile == "" {
		p, err := defaultProfile(*app)
		if err != nil {
			fmt.Fprintf(c.stderr, "llm-bar setup: %v; say where the profile is with --profile\n", err)
			return 2
		}
		*profile = p
	}
	sock, err := ctl.Path()
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar setup:", err)
		return 1
	}
	srv, err := setup.Listen(setup.Config{
		App: *app, Profile: *profile, Secrets: secretsPath(), Registry: registry(), Ctl: sock,
		Preview: previewOf(*app, secretsPath()), Firmware: *firmware,
	})
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar setup:", err)
		return 1
	}
	fmt.Fprintln(c.stdout, srv.URL())
	if !*noOpen {
		if err := openBrowser(srv.URL()); err != nil {
			fmt.Fprintf(c.stderr, "llm-bar setup: opening the browser: %v; open the address above\n", err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintln(c.stderr, "llm-bar setup:", err)
		return 1
	}
	return 0
}

// pageAddress is the only shape of address openBrowser opens: the page's,
// as setup.Server's URL gives it, with its token and, in its fragment, its
// key (phase 3's D53), which the browser keeps and never sends.
var pageAddress = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/\?t=[A-Za-z0-9_-]+#k=[A-Za-z0-9_-]+$`)

// openBrowser opens url, the page's address, in the default browser, as if
// the owner had typed it. Every process llm-bar starts has a fixed argv
// (N8), so the address goes to osascript on stdin, not as an argument; it's
// llm-bar's own, and is checked to be the page's before it's used.
func openBrowser(url string) error {
	if !pageAddress.MatchString(url) {
		return fmt.Errorf("%q isn't the page's address", url)
	}
	cmd := exec.Command("osascript")
	cmd.Stdin = strings.NewReader(`open location "` + url + `"` + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
