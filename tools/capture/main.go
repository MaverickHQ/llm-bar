// Command capture records the fixtures that llm-bar's tests run against
// (task 1.3, R13.1): it fetches every URL of one set in testdata/capture.toml
// and writes each response's body as it came. It's the only program allowed
// to fetch at fixture time, and no URL comes from its command line.
//
// Run it from the repository's root:
//
//	go run ./tools/capture -set fixtures
//	go run ./tools/capture -set tube
//	go run ./tools/capture -set phase2
//	go run ./tools/capture -set phase4
//	go run ./tools/capture -set phase6
//	go run ./tools/capture -set eval
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// listFile is the fixed list of URLs.
const listFile = "testdata/capture.toml"

// stampFile is written beside the captures in each directory.
const stampFile = "captured.toml"

// An entry is one URL to capture.
type entry struct {
	URL   string `toml:"url"`
	Out   string `toml:"out"`
	Times int    `toml:"times"`
	Every string `toml:"every"`
}

// A stamp is when a file was captured, and what came back.
type stamp struct {
	Captured time.Time `toml:"captured"`
	Status   int       `toml:"status"`
	Bytes    int       `toml:"bytes"`
	SHA256   string    `toml:"sha256"`
}

func main() {
	set := flag.String("set", "fixtures", "the set of URLs in "+listFile+" to capture: fixtures, tube, phase2, phase4, phase6 or eval")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: go run ./tools/capture [-set fixtures|tube|phase2|phase4|phase6|eval]\n\nIt fetches the URLs of one set in %s; no URL comes from the command line.\n", listFile)
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*set); err != nil {
		fmt.Fprintln(os.Stderr, "capture:", err)
		os.Exit(1)
	}
}

func run(set string) error {
	data, err := os.ReadFile(listFile)
	if err != nil {
		return err
	}
	var sets map[string][]entry
	dec := toml.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sets); err != nil {
		return fmt.Errorf("%s: %w", listFile, err)
	}
	entries, ok := sets[set]
	if !ok {
		return fmt.Errorf("%s has no set %q", listFile, set)
	}
	for _, e := range entries {
		if err := check(e); err != nil {
			return fmt.Errorf("%s: %s: %w", listFile, e.Out, err)
		}
	}
	client := &http.Client{Timeout: 30 * time.Second}
	for _, e := range entries {
		every := 30 * time.Second
		if e.Every != "" {
			every, _ = time.ParseDuration(e.Every) // check parsed it
		}
		for n := 1; n <= max(e.Times, 1); n++ {
			if n > 1 {
				time.Sleep(every)
			}
			if err := capture(client, e, n); err != nil {
				return err
			}
		}
	}
	return nil
}

// check refuses an entry that could fetch or write outside the plan: only
// https, and only into testdata/ or eval/sets/.
func check(e entry) error {
	if !strings.HasPrefix(e.URL, "https://") {
		return errors.New("the url isn't https")
	}
	clean := filepath.Clean(e.Out)
	if filepath.IsAbs(clean) || strings.Contains(clean, "..") ||
		!(strings.HasPrefix(clean, "testdata/") || strings.HasPrefix(clean, "eval/sets/")) {
		return errors.New("out must be a path under testdata/ or eval/sets/")
	}
	if e.Times < 0 {
		return errors.New("times is negative")
	}
	if e.Every != "" {
		if d, err := time.ParseDuration(e.Every); err != nil || d <= 0 {
			return fmt.Errorf("every %q isn't a positive duration", e.Every)
		}
	}
	return nil
}

// capture fetches e's URL once, as fetch n, and writes the body and its stamp.
func capture(client *http.Client, e entry, n int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "llm-bar-capture/1 (test fixtures)")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", e.URL, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d, nothing written", e.URL, resp.StatusCode)
	}
	out := strings.NewReplacer("{n}", strconv.Itoa(n), "{date}", at.Format("2006-01-02T150405Z")).Replace(e.Out)
	if err := writeFile(out, body); err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	if err := addStamp(filepath.Dir(out), filepath.Base(out), stamp{at, resp.StatusCode, len(body), hex.EncodeToString(sum[:])}); err != nil {
		return err
	}
	fmt.Printf("%s  HTTP %d  %d bytes  %s\n", out, resp.StatusCode, len(body), at.Format(time.RFC3339))
	return nil
}

// writeFile puts data at path whole: a temporary file renamed over it.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".capture-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// addStamp records file's stamp in dir's captured.toml, keeping the others.
func addStamp(dir, file string, s stamp) error {
	path := filepath.Join(dir, stampFile)
	stamps := map[string]stamp{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := toml.Unmarshal(data, &stamps); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	stamps[file] = s
	out, err := toml.Marshal(stamps)
	if err != nil {
		return err
	}
	head := "# Written by tools/capture (testdata/capture.toml): when each file here was\n# fetched, its HTTP status, its size and its sha256.\n\n"
	return writeFile(path, append([]byte(head), out...))
}
