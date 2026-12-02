package main

import (
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// devicesCmd is lane link's (task 6.6).
var devicesCmd = command{"devices", []string{
	"devices list", "List the paired devices: name, key type, full fingerprint, date added.",
	"devices revoke <name>", "Unpair a device; a running serve closes its session within 2 s.",
}, runDevices}

// configDir is llm-bar's config directory under home, ~/.config/llm-bar
// (mode 0700; decision 19): devices.toml and the host key live there.
func configDir(home string) string { return filepath.Join(home, ".config", "llm-bar") }

// devicesPath is devices.toml's path for the user running llm-bar.
func devicesPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir(home), devices.File), nil
}

// runDevices is `devices list` and `devices revoke <name>` (R9.8), as
// herdr-pager's are.
func runDevices(c *cli, args []string) int {
	switch {
	case len(args) == 1 && args[0] == "list":
		return devicesList(c)
	case len(args) == 2 && args[0] == "revoke":
		return devicesRevoke(c, args[1])
	}
	fmt.Fprintf(c.stderr, "llm-bar devices: use `devices list` or `devices revoke <name>`\n")
	return 2
}

// devicesList prints the paired devices as a table, each with its full
// fingerprint.
func devicesList(c *cli) int {
	path, err := devicesPath()
	var devs []devices.Device
	if err == nil {
		devs, err = devices.Load(path)
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar devices list: %v\n", err)
		return 1
	}
	if len(devs) == 0 {
		fmt.Fprintf(c.stdout, "No paired devices. Pair one with `llm-bar provision`.\n")
		return 0
	}
	w := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTYPE\tFINGERPRINT\tADDED")
	for _, d := range devs {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", d.Name, d.KeyType(), d.Fingerprint(), d.Added.UTC().Format(time.RFC3339))
	}
	w.Flush()
	return 0
}

// devicesRevoke removes the device named name from devices.toml,
// atomically. A running serve sees the change within 500 ms and closes the
// device's session.
func devicesRevoke(c *cli, name string) int {
	path, err := devicesPath()
	var devs []devices.Device
	if err == nil {
		devs, err = devices.Load(path)
	}
	if err == nil {
		err = devices.Revoke(path, name)
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar devices revoke: %v\n", err)
		return 1
	}
	for _, d := range devs {
		if d.Name == name {
			fmt.Fprintf(c.stdout, "Revoked %s (%s %s). A running serve closes its session within 2 s.\n",
				d.Name, d.KeyType(), d.Fingerprint())
		}
	}
	return 0
}
