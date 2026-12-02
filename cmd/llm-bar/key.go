package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"

	"golang.org/x/sys/unix"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
)

// key is lane keys' (phase 3, design §Lanes): the keys from the terminal,
// through internal/secrets, as the page's keys (R6.3, R6.7, D40). A key is
// read from stdin, never from the command line, where the shell's history
// and ps would see it, and nothing it prints holds a key.
var keyCmd = command{"key", []string{
	"key set [-c <app.toml>] <name>",
	"Set a key, read as one line from stdin, never from the command line: printf '%s\\n' \"$KEY\" | llm-bar key set tfl. A name is tfl, or a provider of the app's, such as claude.",
	"key list [-c <app.toml>]",
	"Each key the app uses: set or not, where it's kept, and what uses it. Never a key's value.",
	"key rm [-c <app.toml>] <name>",
	"Remove a key, keeping the rest.",
}, runKey}

// keyUsage is key's usage line.
const keyUsage = "usage: llm-bar key set [-c <app.toml>] <name> | key list [-c <app.toml>] | key rm [-c <app.toml>] <name>"

// runKey runs key's subcommands.
func runKey(c *cli, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "set":
			return keySet(c, args[1:])
		case "list":
			return keyList(c, args[1:])
		case "rm":
			return keyRm(c, args[1:])
		}
	}
	fmt.Fprintln(c.stderr, keyUsage)
	return 2
}

// keyFlags parses a key subcommand's flags, -c and --profile, before or
// after its words, and loads the app they name, or the share folder's
// (D47), for its keys' places (D40): with neither, the zero App, which
// knows TfL's key alone. It gives the app, whether there is one, and the
// words. The flag package's own messages are discarded, since they'd quote
// a bad flag, which could be a key; a bad flag is a usage error.
func keyFlags(c *cli, name string, args []string) (config.App, bool, []string, int) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	app := fs.String("c", "", "")
	profile := fs.String("profile", "", "")
	var words []string
	for rest := args; ; rest = fs.Args()[1:] {
		if err := fs.Parse(rest); err != nil {
			fmt.Fprintln(c.stderr, keyUsage)
			return config.App{}, false, nil, 2
		}
		if fs.NArg() == 0 {
			break
		}
		words = append(words, fs.Arg(0))
	}
	*app = appOrShare(*app)
	a, err := keyLoadApp(c, name, *app, *profile)
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar %s: %v\n", name, err)
		return config.App{}, false, nil, 1
	}
	return a, *app != "", words, 0
}

// keyLoadApp loads the app at app, with the profile at profile, or, if
// that's "", the app's default profile if it's there (D9): the profile may
// change which provider an op calls. A profile that doesn't load is left
// out, saying so, as the page does: the app's own keys are known without
// it. It's the zero App for app "". A flag's value that names no file is
// refused without being quoted: it could be a key typed in the wrong place.
func keyLoadApp(c *cli, cmd, app, profile string) (config.App, error) {
	if profile != "" {
		if _, err := os.Stat(profile); err != nil {
			return config.App{}, errors.New("--profile names no file this can read")
		}
	}
	if app == "" {
		return config.App{}, nil
	}
	if _, err := os.Stat(app); err != nil {
		return config.App{}, errors.New("-c names no app file this can read")
	}
	if profile == "" {
		if p, err := defaultProfile(app); err == nil {
			if _, err := os.Stat(p); err == nil {
				profile = p
			}
		}
	}
	// Load gives the zero App, with no Providers, only when the app or the
	// profile isn't TOML; any App it makes has claude among its Providers.
	a, problems := config.Load(app, profile, secretsPath(), config.WithRegistry(registry()))
	if a.Providers == nil && profile != "" {
		a, problems = config.Load(app, "", secretsPath(), config.WithRegistry(registry()))
		if a.Providers != nil {
			fmt.Fprintf(c.stderr, "llm-bar %s: the profile %s doesn't load, so it's left out: run llm-bar check for why\n", cmd, keyTilde(profile))
		}
	}
	if a.Providers == nil && len(problems) > 0 {
		// Fixed words: the TOML parser's own message names a key or a table
		// written twice, which could be a key pasted into the file (N7).
		return a, fmt.Errorf("-c's file, %s, doesn't load: run llm-bar check -c %s for why", keyTilde(app), keyTilde(app))
	}
	return a, nil
}

// keyFind is the key name among a's, or 2 after saying there's none. The
// message never quotes name, which could be a key typed in its place.
func keyFind(c *cli, cmd string, a config.App, name string) (secrets.Key, int) {
	k, err := secrets.Find(a, name)
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar %s: %v; -c names the app, for its providers' keys\n", cmd, err)
		return k, 2
	}
	return k, 0
}

// keySet sets the key name from one line of stdin (R6.7). A second
// argument, which would be the key, is refused without being echoed.
func keySet(c *cli, args []string) int {
	a, _, words, code := keyFlags(c, "key set", args)
	if code != 0 {
		return code
	}
	if len(words) == 0 {
		fmt.Fprintln(c.stderr, keyUsage)
		return 2
	}
	name := words[0]
	if len(words) > 1 {
		fmt.Fprintf(c.stderr, "llm-bar key set: a key is never taken from the command line, where the shell's history and ps would see it. Pipe it in: %s\n", keyPipe)
		return 2
	}
	k, code := keyFind(c, "key set", a, name)
	if code != 0 {
		return code
	}
	value, err := keyFromStdin(c)
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar key set:", err)
		return 1
	}
	path := secretsPath()
	if err := k.Set(path, value); err != nil {
		fmt.Fprintln(c.stderr, "llm-bar key set:", err)
		return 1
	}
	fmt.Fprintf(c.stdout, "%s: set, as %s\n", k.Name, k.Where(keyTilde(path)))
	return 0
}

// keyList prints each key the app uses: its name, set or not, where it's
// kept, and what uses it (R6.5, R6.7). Never a value.
func keyList(c *cli, args []string) int {
	a, hasApp, words, code := keyFlags(c, "key list", args)
	if code != 0 {
		return code
	}
	if len(words) > 0 {
		fmt.Fprintln(c.stderr, keyUsage)
		return 2
	}
	path := secretsPath()
	// A file serve would refuse is said so, its keys are listed as not set,
	// and the exit is 1.
	present, err := secrets.Present(path)
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar key list:", err)
		code = 1
	}
	if !hasApp {
		fmt.Fprintln(c.stderr, "llm-bar key list: no app, so only TfL's key is known: -c names the app, for its providers' keys and what uses each")
	}
	w := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tWHERE\tFOR")
	for _, k := range secrets.Keys(a) {
		state := "not set"
		if k.IsSet(present) {
			state = "set"
		}
		uses := k.For
		switch {
		case !hasApp:
			uses = "-"
		case uses == "":
			uses = "unused"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", k.Name, state, k.Where(keyTilde(path)), uses)
	}
	if err := w.Flush(); err != nil {
		return 1
	}
	return code
}

// keyRm removes the key name, keeping the rest (R6.6, R6.7).
func keyRm(c *cli, args []string) int {
	a, _, words, code := keyFlags(c, "key rm", args)
	if code != 0 {
		return code
	}
	if len(words) != 1 {
		fmt.Fprintln(c.stderr, keyUsage)
		return 2
	}
	k, code := keyFind(c, "key rm", a, words[0])
	if code != 0 {
		return code
	}
	path := secretsPath()
	removed, err := k.Remove(path)
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar key rm:", err)
		return 1
	}
	if !removed {
		fmt.Fprintf(c.stdout, "%s: wasn't set, at %s\n", k.Name, k.Where(keyTilde(path)))
		return 0
	}
	fmt.Fprintf(c.stdout, "%s: removed, from %s\n", k.Name, k.Where(keyTilde(path)))
	return 0
}

// keyFromStdin reads the key from stdin. On a terminal, it asks for it on
// stderr and turns the terminal's echo off while it's typed, as `read -s`
// does, so it never reaches the screen.
func keyFromStdin(c *cli) (string, error) {
	f, ok := c.stdin.(*os.File)
	if !ok {
		return readKey(c.stdin)
	}
	fd := int(f.Fd())
	saved, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil { // not a terminal
		return readKey(c.stdin)
	}
	// A signal while it waits, Ctrl-C, Ctrl-\ or the terminal closing, gives
	// the terminal its echo back first. The signals are caught before echo
	// goes off, and let go only after it's back: the restore is deferred
	// last, so it runs first.
	sig, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	defer signal.Stop(sig)
	defer close(done)
	go func() {
		select {
		case <-sig:
			unix.IoctlSetTermios(fd, unix.TIOCSETA, saved)
			fmt.Fprintln(c.stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	quiet := *saved
	quiet.Lflag &^= unix.ECHO | unix.ECHONL
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &quiet); err != nil {
		return "", errors.New("can't turn the terminal's echo off, so the key isn't read from it: pipe it in, as " + keyPipe)
	}
	defer unix.IoctlSetTermios(fd, unix.TIOCSETA, saved)
	fmt.Fprint(c.stderr, "Paste the key, then press Return. It isn't shown: ")
	value, err := readKey(c.stdin)
	fmt.Fprintln(c.stderr)
	return value, err
}

// keyLine is the longest first line readKey takes: the secrets writer's
// 4,096 bytes for a key, and a line end (11.1's review, finding 8).
const keyLine = 4096 + 2

// readKey is the key on stdin's first line, without its line end or the
// spaces around it. It reads at most a byte past keyLine, so a stdin that
// never ends a line is refused, not kept. The error never holds what was
// read.
func readKey(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, keyLine+1)).ReadString('\n')
	if len(line) > keyLine {
		return "", errors.New("the line on stdin is longer than any key: pipe the key in alone, as " + keyPipe)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("can't read the key from stdin")
	}
	if key := strings.TrimSpace(line); key != "" {
		return key, nil
	}
	return "", errors.New("no key on stdin: pipe it in, as " + keyPipe)
}

// keyPipe is how to give key set a key.
const keyPipe = `printf '%s\n' "$KEY" | llm-bar key set <name>`

// keyTilde is path with the home folder written as ~.
func keyTilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return path
}
