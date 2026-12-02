// Command llm-bar is the llm-bar host: it checks apps, serves pagers over
// SSH, and runs the tools for replay, eval and pairing (design §Architecture).
//
// Each subcommand lives in its own file, with its lines in the help, and each
// file is owned by one lane (design §Lanes). This file only dispatches, with
// the standard library alone: each command parses its own flags with package
// flag.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/MaverickHQ/llm-bar/device"
)

// A command is one subcommand: its lines in the help, and what runs it.
type command struct {
	name  string
	usage []string // pairs: the synopsis after "llm-bar ", then what it does
	run   func(c *cli, args []string) int
}

// cli is what a command runs with. Commands write to these, never to
// os.Stdout or os.Stderr.
type cli struct {
	stdin          io.Reader
	stdout, stderr io.Writer
}

var commands = []command{
	checkCmd, serveCmd, onCmd, offCmd, notifyCmd, askCmd, statusCmd,
	setupCmd, doctorCmd, keyCmd, demoCmd, replayCmd, evalCmd, devicesCmd, provisionCmd,
}

func main() {
	os.Exit(run(&cli{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}, os.Args[1:]))
}

func run(c *cli, args []string) int {
	if len(args) == 0 {
		usage(c.stderr)
		return 2
	}
	switch args[0] {
	case "help", "-h", "-help", "--help":
		usage(c.stdout)
		return 0
	case "--version", "-version":
		fmt.Fprintf(c.stdout, "llm-bar %s\n", device.Version())
		return 0
	}
	for _, cmd := range commands {
		if cmd.name == args[0] {
			return cmd.run(c, args[1:])
		}
	}
	fmt.Fprintf(c.stderr, "llm-bar: no command %q\n", args[0])
	usage(c.stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, "llm-bar: a dev kit for LLM pagers.\n\nUsage:\n")
	for _, cmd := range commands {
		for i := 0; i < len(cmd.usage); i += 2 {
			fmt.Fprintf(w, "\n  llm-bar %s\n      %s\n", cmd.usage[i], cmd.usage[i+1])
		}
	}
	fmt.Fprint(w, "\n  llm-bar --version\n      Print llm-bar's version, which is the firmware's it ships with.\n")
	fmt.Fprint(w, "\nllm-bar is an attention device, not a security gate.\n")
}
