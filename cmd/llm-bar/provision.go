package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/provision"
	"github.com/MaverickHQ/llm-bar/internal/surface"
)

// provisionCmd is lane link's (task 6.6).
var provisionCmd = command{"provision", []string{
	"provision [-c <app>] --port <port> [--name <name>] [--pair-again] --wifi-ssid <ssid> [--wifi-ssid <ssid>]... --wifi-pass-stdin [--host <host>] [--yes]",
	"Pair a device over USB; --name defaults to the first free bar-NN. Each network's password is one line of stdin, in --wifi-ssid order; never an argument, and never printed. The device shows both fingerprints and you hold BOOT on it for 1 s; then this asks, on the terminal, whether they match these, and sends the networks only on a yes. --yes skips that question (for unattended tests), never BOOT. A device that is paired already is paired again with --pair-again and its --name: hold BOOT on the bar for 1 s when it asks.",
}, runProvision}

// runProvision pairs a device over its USB serial port, as herdr-pager's
// provision does (R9.7, R9.8): the copied provisioning lines, the Wi-Fi
// passwords from stdin only and never printed, and devices.toml changed
// only once the device says it saved its settings. It pairs in two steps
// (task 17.0g, ADR 0014's decision 10): the passwords go only once both
// fingerprints are confirmed, by a 1 s BOOT hold on the device and by the
// owner on /dev/tty.
func runProvision(c *cli, args []string) int {
	fl := flag.NewFlagSet("provision", flag.ContinueOnError)
	fl.SetOutput(c.stderr)
	var ssids ssidList
	app := fl.String("c", "", "the app's TOML `file`, whose server.listen is the port the device dials; the share folder's travel-bar if not given and there is one; with neither, serve's 2278")
	port := fl.String("port", "", "the device's serial port, such as /dev/cu.usbmodem1101")
	name := fl.String("name", "", "the device's name, 1 to 24 of A-Z a-z 0-9 . _ - (default: the first free bar-NN)")
	fl.Var(&ssids, "wifi-ssid", "a Wi-Fi network, highest priority first; up to 4")
	passStdin := fl.Bool("wifi-pass-stdin", false, "read each network's password from stdin, one line each, in --wifi-ssid order (an empty line for an open network)")
	host := fl.String("host", "", "the address the device dials (default: this Mac's <LocalHostName>.local; an IP always works)")
	pairAgain := fl.Bool("pair-again", false, "pair a device that is paired already, named by --name: it asks for a 1 s BOOT hold on the bar, forgets its pairing and restarts, pairing; its entry is replaced once the new pairing completes")
	yes := fl.Bool("yes", false, "don't ask whether the fingerprints match the device's screen, for unattended tests; the Mac then has only the device's own word for its 1 s BOOT hold, which anything on the port can send, so whatever answers there gets the Wi-Fi passwords")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	switch {
	case fl.NArg() > 0:
		fmt.Fprintf(c.stderr, "llm-bar provision: unexpected arguments\n")
		return 2
	case *port == "" || len(ssids) == 0:
		fmt.Fprintf(c.stderr, "llm-bar provision: --port and at least one --wifi-ssid are needed\n")
		return 2
	case *pairAgain && *name == "":
		fmt.Fprintf(c.stderr, "llm-bar provision: --pair-again needs --name, the device's name in devices.toml\n")
		return 2
	case !*passStdin:
		fmt.Fprintf(c.stderr, "llm-bar provision: give the passwords on stdin, with --wifi-pass-stdin; a password is never an argument\n")
		return 2
	}
	bridge, err := bridgePort(appOrShare(*app))
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar provision: %v. Nothing was sent to the device\n", err)
		return 1
	}
	if err := provisionWith(c, *port, *name, ssids, *host, bridge, *yes, *pairAgain); err != nil {
		fmt.Fprintf(c.stderr, "llm-bar provision: %v\n", err)
		return 1
	}
	return 0
}

// bridgePort is the port the device is told to dial: the one serve listens
// on for app, its server.listen (phase 4's code review, C14), or serve's
// default, 2278, with no app.
func bridgePort(app string) (int, error) {
	if app == "" {
		return provision.ServePort, nil
	}
	// Load gives the zero App, with no Providers, only when the app isn't TOML.
	a, _ := config.Load(app, "", "", config.WithRegistry(registry()))
	if a.Providers == nil {
		return 0, fmt.Errorf("-c's file, %s, doesn't load: run llm-bar check -c %s for why", app, app)
	}
	return provision.ListenPort(a.Listen)
}

// provisionWith reads the passwords, opens the terminal it asks on (unless
// yes), reads the host key (made on first use) and devices.toml, then pairs,
// telling the device to dial bridge.
func provisionWith(c *cli, port, name string, ssids []string, host string, bridge int, yes, pairAgain bool) error {
	nets, err := readPasswords(c.stdin, ssids)
	if err != nil {
		return err
	}
	confirm := func(context.Context) (bool, error) {
		fmt.Fprintf(c.stdout, "--yes: not asking whether the fingerprints match.\n")
		return true, nil
	}
	if !yes {
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("there's no terminal to ask on whether the fingerprints match (%v). Run provision in a terminal. Nothing was sent to the device", err)
		}
		defer tty.Close()
		confirm = askOn(tty)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := configDir(home)
	hostKey, err := surface.HostKey(dir)
	if err != nil {
		return err
	}
	path, err := devicesPath()
	if err != nil {
		return err
	}
	if name == "" {
		devs, err := devices.Load(path)
		if err != nil {
			return err
		}
		if name, err = freeName(devs); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return provision.Run(ctx, provision.Options{
		Port:          port,
		Name:          name,
		Networks:      nets,
		Host:          host,
		BridgePort:    bridge,
		HostKey:       hostKey.PublicKey(),
		Devices:       path,
		Out:           c.stdout,
		LocalHostName: provision.LocalHostName,
		KnownNetworks: provision.KnownNetworks,
		Confirm:       confirm,
		PairAgain:     pairAgain,
	})
}

// askOn is provision's second confirmation (task 17.0g, after herdr-pager's
// askOn): once the device has confirmed the offer with the BOOT hold, it
// asks on tty whether the fingerprints printed above match the device's
// screen, and is true only for y or yes. It gives up when ctx ends: the
// device has stopped waiting.
func askOn(tty io.ReadWriter) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		fmt.Fprintf(tty, "Do both fingerprints match the device's screen? [y/N] ")
		answer := make(chan string, 1)
		go func() {
			line, _ := bufio.NewReader(tty).ReadString('\n')
			answer <- line
		}()
		select {
		case a := <-answer:
			a = strings.ToLower(strings.TrimSpace(a))
			return a == "y" || a == "yes", nil
		case <-ctx.Done():
			fmt.Fprintf(tty, "\n")
			return false, ctx.Err()
		}
	}
}

// freeName is the first of bar-01 to bar-99 that no paired device has
// (R9.9).
func freeName(devs []devices.Device) (string, error) {
	for n := 1; n <= 99; n++ {
		name := fmt.Sprintf("bar-%02d", n)
		if !slices.ContainsFunc(devs, func(d devices.Device) bool { return d.Name == name }) {
			return name, nil
		}
	}
	return "", errors.New("bar-01 to bar-99 are all paired: give --name")
}

// readPasswords reads one password line from stdin for each network, in
// order, and nothing more: it reads a byte at a time and stops at the last
// password's newline, so it never waits for the end of stdin. An empty line
// is an open network. It never prints a password.
func readPasswords(stdin io.Reader, ssids []string) ([]provision.Network, error) {
	nets := make([]provision.Network, 0, len(ssids))
	var line []byte
	b := make([]byte, 1)
	for len(nets) < len(ssids) {
		n, err := stdin.Read(b)
		switch {
		case n == 1 && b[0] == '\n':
			nets = append(nets, provision.Network{SSID: ssids[len(nets)], Pass: strings.TrimSuffix(string(line), "\r")})
			line = line[:0]
		case n == 1:
			line = append(line, b[0])
		case errors.Is(err, io.EOF):
			return nil, fmt.Errorf("stdin gives a password for %d of the %d networks: one line each, in --wifi-ssid order", len(nets), len(ssids))
		case err != nil:
			return nil, fmt.Errorf("reading the passwords on stdin: %w", err)
		}
	}
	return nets, nil
}

// ssidList is --wifi-ssid, which repeats.
type ssidList []string

func (s *ssidList) String() string { return strings.Join(*s, ",") }

func (s *ssidList) Set(v string) error {
	*s = append(*s, v)
	return nil
}
