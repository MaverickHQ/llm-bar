// Package dotfont reads the dot fonts' sources (device/main/ui/fonts/*.txt, phase 2's D26) and generates
// the firmware's C tables and the setup page's JSON from them, so the glyphs live in one place:
//
//	go run ./tools/dotfont/cmd/dotfont                     # writes device/main/ui/core/dotfont_gen.c
//	go run ./tools/dotfont/cmd/dotfont -json dotfont.json  # and the page's JSON too
//
// The sources' form is described at the top of big.txt. TestDotFontGenUpToDate checks the committed C file
// is what the sources give.
package dotfont

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FontsDir holds the sources, from the repository's root.
const FontsDir = "device/main/ui/fonts"

// CFile is the firmware's generated tables, from the repository's root.
const CFile = "device/main/ui/core/dotfont_gen.c"

// The most dots a glyph or an icon may be wide (a row is a byte in C) and tall.
const (
	maxW = 8
	maxH = 16
)

// Glyph is one character's or icon's dots: Rows[j][i] is true when the dot in row j, column i is lit.
// Every row is W wide.
type Glyph struct {
	W    int
	Rows []string // of '#' and '.', each W long
}

// Font is a dot font: its metrics and its glyphs by character.
type Font struct {
	Cap      int
	Gap      int
	Fallback rune
	Upper    bool
	Glyphs   map[rune]Glyph
}

// Set is the two fonts and the icons.
type Set struct {
	Big, Small *Font
	Icons      map[string]Glyph
}

// Load reads big.txt, small.txt and icons.txt from dir.
func Load(dir string) (*Set, error) {
	big, err := loadFont(filepath.Join(dir, "big.txt"))
	if err != nil {
		return nil, err
	}
	small, err := loadFont(filepath.Join(dir, "small.txt"))
	if err != nil {
		return nil, err
	}
	icons, err := loadIcons(filepath.Join(dir, "icons.txt"))
	if err != nil {
		return nil, err
	}
	return &Set{Big: big, Small: small, Icons: icons}, nil
}

// lines calls fn with each line of path that isn't blank, a comment or (for fonts) a metric, numbered from 1.
func lines(path string, fn func(n int, line string) error) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("%s: not UTF-8", path)
	}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.ContainsRune(line, '\r') {
			return fmt.Errorf("%s:%d: a carriage return", path, i+1)
		}
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		if err := fn(i+1, line); err != nil {
			return fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
	}
	return nil
}

// parseRows reads a glyph's rows, "#.#/.#./#.#", padding short rows with '.' on the right.
func parseRows(s string) (Glyph, error) {
	rows := strings.Split(s, "/")
	w := 0
	for _, r := range rows {
		if strings.Trim(r, "#.") != "" {
			return Glyph{}, fmt.Errorf("row %q holds a character other than '#' and '.'", r)
		}
		w = max(w, len(r))
	}
	if w == 0 || w > maxW || len(rows) > maxH {
		return Glyph{}, fmt.Errorf("%d × %d dots: a glyph is 1-%d wide and 1-%d tall", w, len(rows), maxW, maxH)
	}
	for i, r := range rows {
		rows[i] = r + strings.Repeat(".", w-len(r))
	}
	return Glyph{W: w, Rows: rows}, nil
}

func loadFont(path string) (*Font, error) {
	f := &Font{Glyphs: map[rune]Glyph{}}
	var hasCap, hasGap, hasFallback bool
	err := lines(path, func(_ int, line string) error {
		if strings.HasPrefix(line, "@") {
			key, val, _ := strings.Cut(line[1:], " ")
			switch key {
			case "cap", "gap":
				n, err := strconv.Atoi(val)
				if err != nil || n < 0 || n > maxH {
					return fmt.Errorf("@%s %q isn't 0-%d", key, val, maxH)
				}
				if key == "cap" {
					f.Cap, hasCap = n, true
				} else {
					f.Gap, hasGap = n, true
				}
			case "fallback":
				r, size := utf8.DecodeRuneInString(val)
				if size == 0 || size != len(val) {
					return fmt.Errorf("@fallback %q isn't one character", val)
				}
				f.Fallback, hasFallback = r, true
			case "upper":
				if val != "" {
					return fmt.Errorf("@upper takes nothing")
				}
				f.Upper = true
			default:
				return fmt.Errorf("unknown metric @%s", key)
			}
			return nil
		}
		ch, size := utf8.DecodeRuneInString(line)
		if len(line) < size+2 || line[size] != ' ' {
			return fmt.Errorf("a glyph is its character, a space, then its rows")
		}
		if _, dup := f.Glyphs[ch]; dup {
			return fmt.Errorf("%q twice", ch)
		}
		g, err := parseRows(line[size+1:])
		if err != nil {
			return fmt.Errorf("%q: %w", ch, err)
		}
		f.Glyphs[ch] = g
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !hasCap || !hasGap || !hasFallback {
		return nil, fmt.Errorf("%s: @cap, @gap and @fallback are each needed", path)
	}
	if _, ok := f.Glyphs[f.Fallback]; !ok {
		return nil, fmt.Errorf("%s: the fallback %q has no glyph", path, f.Fallback)
	}
	return f, nil
}

var iconName = regexp.MustCompile(`^[a-z]{1,12}$`)

func loadIcons(path string) (map[string]Glyph, error) {
	icons := map[string]Glyph{}
	err := lines(path, func(_ int, line string) error {
		name, rows, ok := strings.Cut(line, " ")
		if !ok || !iconName.MatchString(name) {
			return fmt.Errorf("an icon is its name (1-12 of a-z), a space, then its rows")
		}
		if _, dup := icons[name]; dup {
			return fmt.Errorf("icon %s twice", name)
		}
		g, err := parseRows(rows)
		if err != nil {
			return fmt.Errorf("icon %s: %w", name, err)
		}
		icons[name] = g
		return nil
	})
	return icons, err
}

// bits is a row as a byte, its leftmost dot the top bit.
func bits(row string) byte {
	var b byte
	for i := 0; i < len(row); i++ {
		if row[i] == '#' {
			b |= 0x80 >> i
		}
	}
	return b
}

// label names a character in a C comment: its code point, and itself when that's safe there.
func label(r rune) string {
	if r < 0x20 || r == 0x7f || r == '\\' || r == '*' || r == '/' {
		return fmt.Sprintf("U+%04X", r)
	}
	return fmt.Sprintf("U+%04X %s", r, string(r))
}

func (f *Font) runes() []rune {
	rs := make([]rune, 0, len(f.Glyphs))
	for r := range f.Glyphs {
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i] < rs[j] })
	return rs
}

func writeFont(b *bytes.Buffer, name string, f *Font) {
	rs := f.runes()
	fmt.Fprintf(b, "static const uint8_t s_%s_rows[] = {\n", name)
	for _, r := range rs {
		g := f.Glyphs[r]
		fmt.Fprintf(b, "    /* %s */", label(r))
		for _, row := range g.Rows {
			fmt.Fprintf(b, " 0x%02x,", bits(row))
		}
		b.WriteString("\n")
	}
	b.WriteString("};\n\n")
	fmt.Fprintf(b, "static const dotfont_glyph_t s_%s_glyphs[] = {\n", name)
	off := 0
	for _, r := range rs {
		g := f.Glyphs[r]
		fmt.Fprintf(b, "    {0x%04x, %d, %d, %d}, /* %s */\n", r, g.W, len(g.Rows), off, label(r))
		off += len(g.Rows)
	}
	b.WriteString("};\n\n")
	fmt.Fprintf(b, "const dotfont_t dotfont_%s = {\n", name)
	fmt.Fprintf(b, "    .cap = %d,\n    .gap = %d,\n    .upper = %t,\n    .fallback = 0x%04x,\n", f.Cap, f.Gap, f.Upper, f.Fallback)
	fmt.Fprintf(b, "    .n_glyphs = %d,\n    .glyphs = s_%s_glyphs,\n    .rows = s_%s_rows,\n};\n\n", len(rs), name, name)
}

// C is the firmware's tables, dotfont_gen.c, for dotfont.h. Glyphs are sorted by code point and icons by
// name, so the firmware can search them.
func (s *Set) C() []byte {
	var b bytes.Buffer
	b.WriteString("/* The dot fonts and icons (phase 2's D26): generated by tools/dotfont from device/main/ui/fonts/, its\n")
	b.WriteString(" * big.txt, small.txt and icons.txt.\n")
	b.WriteString(" * Don't edit it: edit the sources, then run `go run ./tools/dotfont/cmd/dotfont`. TestDotFontGenUpToDate\n")
	b.WriteString(" * checks it's up to date. Each glyph row is a byte, its leftmost dot the top bit. */\n")
	b.WriteString("#include \"dotfont.h\"\n\n")
	writeFont(&b, "big", s.Big)
	writeFont(&b, "small", s.Small)

	names := make([]string, 0, len(s.Icons))
	for n := range s.Icons {
		names = append(names, n)
	}
	sort.Strings(names)
	b.WriteString("static const uint8_t s_icon_rows[] = {\n")
	for _, n := range names {
		fmt.Fprintf(&b, "    /* %s */", n)
		for _, row := range s.Icons[n].Rows {
			fmt.Fprintf(&b, " 0x%02x,", bits(row))
		}
		b.WriteString("\n")
	}
	b.WriteString("};\n\n")
	b.WriteString("const dotfont_icon_t dotfont_icons[] = {\n")
	off := 0
	for _, n := range names {
		g := s.Icons[n]
		fmt.Fprintf(&b, "    {%q, %d, %d, %d},\n", n, g.W, len(g.Rows), off)
		off += len(g.Rows)
	}
	b.WriteString("};\n\n")
	fmt.Fprintf(&b, "const uint16_t dotfont_n_icons = %d;\n", len(names))
	b.WriteString("const uint8_t *const dotfont_icon_rows = s_icon_rows;\n")
	return b.Bytes()
}

// The page's JSON: the mockup's DOTFONT, so the page's painter reads it as bar.js did.
type jsonGlyph struct {
	W    int      `json:"w"`
	Rows []string `json:"rows"`
}

type jsonFont struct {
	Cap      int                  `json:"cap"`
	Gap      int                  `json:"gap"`
	Fallback string               `json:"fallback"`
	Upper    bool                 `json:"upper"`
	Glyphs   map[string]jsonGlyph `json:"glyphs"`
}

func toJSON(f *Font) jsonFont {
	j := jsonFont{Cap: f.Cap, Gap: f.Gap, Fallback: string(f.Fallback), Upper: f.Upper, Glyphs: map[string]jsonGlyph{}}
	for r, g := range f.Glyphs {
		j.Glyphs[string(r)] = jsonGlyph(g)
	}
	return j
}

// JSON is the setup page's dotfont.json: {"big": font, "small": font, "icons": {name: glyph}}, each font
// {cap, gap, fallback, upper, glyphs: {character: {w, rows}}}, its keys sorted, indented by one space.
func (s *Set) JSON() []byte {
	icons := map[string]jsonGlyph{}
	for n, g := range s.Icons {
		icons[n] = jsonGlyph(g)
	}
	v := struct {
		Big   jsonFont             `json:"big"`
		Small jsonFont             `json:"small"`
		Icons map[string]jsonGlyph `json:"icons"`
	}{toJSON(s.Big), toJSON(s.Small), icons}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		panic(err) // maps of strings and ints always encode
	}
	return b.Bytes()
}
