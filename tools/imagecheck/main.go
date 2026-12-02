// Command imagecheck checks firmware images for credentials (N6): no
// Anthropic key and no TfL app_key may be on the device. It reads each
// image as `strings` does, its runs of 4 or more printable characters, and
// reports each run that holds sk-ant or app_key, by file and offset, never
// printing the run itself.
//
//	imagecheck [-partitions <csv>] [image…]
//
// With no image, it checks device/build/*.bin. The app image, llm-bar.bin,
// must also leave 32 KiB of its factory partition free, read from the
// partition table (device/partitions.csv unless -partitions names another),
// so the gate fails before the image outgrows it (B4). It exits 0 when every
// image is clean, 1 when one holds a credential or the app image hasn't the
// room, and 2 when there's nothing to check or a file can't be read.
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// marks are what a credential on the device would show (N6).
var marks = [][]byte{[]byte("sk-ant"), []byte("app_key")}

// minRun is the shortest printable run `strings` reports.
const minRun = 4

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// appImage is the firmware's app image, which must fit its factory partition
// with headroom (B4).
const appImage = "llm-bar.bin"

// minFree is the least of the factory partition the app image must leave
// free (B4): under it, the gate fails before the image outgrows it.
const minFree = 32 << 10

func run(args []string, stdout, stderr io.Writer) int {
	partitions := filepath.Join(moduleRoot(), "device", "partitions.csv")
	if len(args) >= 2 && args[0] == "-partitions" {
		partitions, args = args[1], args[2:]
	}
	images := args
	if len(images) == 0 {
		images, _ = filepath.Glob(filepath.Join("device", "build", "*.bin"))
		if len(images) == 0 {
			fmt.Fprintln(stderr, "imagecheck: no images: name them, or build the firmware into device/build")
			return 2
		}
	}
	found := false
	for _, path := range images {
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "imagecheck: %v\n", err)
			return 2
		}
		for _, f := range findings(data) {
			found = true
			fmt.Fprintf(stdout, "%s: %s in the string at byte %d\n", path, f.mark, f.at)
		}
		if filepath.Base(path) == appImage {
			size, err := factorySize(partitions)
			if err != nil {
				fmt.Fprintf(stderr, "imagecheck: %v\n", err)
				return 2
			}
			if free := size - int64(len(data)); free < minFree {
				found = true
				fmt.Fprintf(stdout, "%s: %d bytes free of its %d-byte partition; it must leave %d (B4)\n", path, free, size, minFree)
			}
		}
	}
	if found {
		return 1
	}
	fmt.Fprintf(stdout, "imagecheck: %d images, no credentials\n", len(images))
	return 0
}

// moduleRoot is the directory of the go.mod above the working directory, or
// the working directory if there's none.
func moduleRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// factorySize is the size of the factory app partition in the partition
// table at path: ESP-IDF's CSV, # comments, fields Name, Type, SubType,
// Offset, Size.
func factorySize(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ",")
		if len(f) >= 5 && strings.TrimSpace(f[1]) == "app" && strings.TrimSpace(f[2]) == "factory" {
			return strconv.ParseInt(strings.TrimSpace(f[4]), 0, 64)
		}
	}
	return 0, fmt.Errorf("%s: no factory app partition", path)
}

type finding struct {
	mark []byte
	at   int // the string's offset in the image
}

// findings are the printable runs of data that hold a mark.
func findings(data []byte) []finding {
	var fs []finding
	start := -1
	for i := 0; i <= len(data); i++ {
		if i < len(data) && printable(data[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= minRun {
			for _, m := range marks {
				if bytes.Contains(data[start:i], m) {
					fs = append(fs, finding{m, start})
				}
			}
		}
		start = -1
	}
	return fs
}

// printable is whether b is printable ASCII, or a tab, as `strings` takes it.
func printable(b byte) bool { return b == '\t' || (b >= 0x20 && b < 0x7f) }
