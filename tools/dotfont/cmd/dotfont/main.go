// Command dotfont generates the firmware's dot font tables (and, with -json, the setup page's dotfont.json)
// from device/main/ui/fonts/*.txt (phase 2's D26). Run it from anywhere in the repository:
//
//	go run ./tools/dotfont/cmd/dotfont [-c device/main/ui/core/dotfont_gen.c] [-json path]
//
// Paths are from the repository's root.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MaverickHQ/llm-bar/tools/dotfont"
)

// repoRoot is the nearest directory up from the working directory that holds go.mod.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("dotfont: no go.mod here or above")
		}
		dir = up
	}
}

func run() error {
	cOut := flag.String("c", dotfont.CFile, "the C tables to write, from the repository's root")
	jsonOut := flag.String("json", "", "the page's dotfont.json to write too, from the repository's root")
	flag.Parse()
	root, err := repoRoot()
	if err != nil {
		return err
	}
	set, err := dotfont.Load(filepath.Join(root, dotfont.FontsDir))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, *cOut), set.C(), 0o644); err != nil {
		return err
	}
	if *jsonOut != "" {
		return os.WriteFile(filepath.Join(root, *jsonOut), set.JSON(), 0o644)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
