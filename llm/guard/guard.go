// Package guard holds the checks an op's output must pass before it's shown
// (R8): grounding, fit, schema and refusal. A failed check means the
// template stands in.
package guard

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

var (
	// token is what grounding checks in an output: a clock time, H:MM or
	// HH:MM, or else a digit run.
	token = regexp.MustCompile(`\d{1,2}:\d{2}|\d+`)
	// clock and digitRun are what a source's string form offers.
	clock    = regexp.MustCompile(`(\d{1,2}):(\d{2})`)
	digitRun = regexp.MustCompile(`\d+`)
	// stamp is an RFC 3339 timestamp inside a string.
	stamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`)
)

// Grounded checks text against R8.1 (design §Grounding): every digit run
// and every clock time in it must occur in the string form of one of the
// sources, an op's input facts or its tool results, or be one of the allowed
// derivations:
//   - minutes from a number of seconds, ⌊s/60⌋ and ⌈s/60⌉;
//   - the local HH:MM of an RFC 3339 timestamp, in loc.
//
// A source is any value: a map or a list is walked, and anything else is
// read in its string form.
//
// A number is read however it's written (F14): a numeral in any other
// script than ASCII's (full-width digits, Arabic-Indic, Roman numerals) is
// refused outright, since no fact is written so; and a run of English
// number words, such as "five" or "twenty-five", must be grounded as the
// number it says. A source's own number words are read the same way, so
// they ground that number (ADR 0018's decision 4).
func Grounded(text string, loc *time.Location, sources ...any) error {
	g := grounds{numbers: map[string]bool{}, times: map[int]bool{}, loc: loc}
	for _, s := range sources {
		g.collect(s)
	}
	for _, r := range text {
		if unicode.IsNumber(r) && (r < '0' || r > '9') {
			return fmt.Errorf("the numeral %q isn't written as the facts write numbers", r)
		}
	}
	for _, n := range numberWords(text) {
		if !g.numbers[strconv.Itoa(n.value)] {
			return fmt.Errorf("%q isn't in the facts", n.words)
		}
	}
	for _, tok := range token.FindAllString(text, -1) {
		if h, m, ok := strings.Cut(tok, ":"); ok {
			if !g.times[minuteOfDay(h, m)] {
				return fmt.Errorf("the time %q isn't in the facts", tok)
			}
			continue
		}
		if !g.numbers[canonical(tok)] {
			return fmt.Errorf("%q isn't in the facts", tok)
		}
	}
	return nil
}

// Printable checks that no string in output, a JSON value, holds a control
// character (F25): C0 (newline and tab included, since a card's line is one
// line), DEL or C1. Such text would reach the owner's terminal, which reads
// ESC as the start of an escape code, and the screen as it is.
func Printable(output []byte) error {
	var v any
	if err := json.Unmarshal(output, &v); err != nil {
		return err
	}
	return printable(v)
}

func printable(v any) error {
	switch v := v.(type) {
	case map[string]any:
		for _, e := range v {
			if err := printable(e); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range v {
			if err := printable(e); err != nil {
				return err
			}
		}
	case string:
		for _, r := range v {
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
				return fmt.Errorf("the control character %U in %q", r, v)
			}
		}
	}
	return nil
}

// KerningMargin is how many pixels under a line's width_px its advances
// may sum to (ADR 0020's decision 1): the advances leave out kerning, and
// Montserrat 20's positive pairs add up to about 3 px each.
const KerningMargin = 16

// Fits checks lines against R8.2, by the surface's caps, and there may be
// no more lines than the caps have. When the caps have advances, line i
// fits when the sum of its characters' advances is at most
// caps.WidthPx[i] less KerningMargin (ADR 0020's decision 1); without
// them, it may have at most caps.Chars[i] characters. Whatever the caps,
// and with none, no line may be longer than the protocol's
// protocol.MaxLineLen bytes, or the codec would refuse its card on the wire
// (F26). And whatever the caps, every character must be printable ASCII,
// 0x20 to 0x7E, all the board's fonts draw (ADR 0018's decision 3).
func Fits(lines []string, caps protocol.Caps) error {
	chars := caps.Chars
	for i, line := range lines {
		if n := len(line); n > protocol.MaxLineLen {
			return fmt.Errorf("line %d is %d bytes; a card's line holds %d", i+1, n, protocol.MaxLineLen)
		}
		for _, r := range line {
			if r < 0x20 || r > 0x7E {
				return fmt.Errorf("line %d has %q (%U), which the surface can't draw: only printable ASCII", i+1, r, r)
			}
		}
	}
	if len(chars) == 0 {
		return nil
	}
	if len(lines) > len(chars) {
		return fmt.Errorf("%d lines; the surface holds %d", len(lines), len(chars))
	}
	if len(caps.Advances) == protocol.NAdvances && len(caps.WidthPx) == len(chars) {
		for i, line := range lines {
			if w, most := Width(line, caps.Advances), caps.WidthPx[i]-KerningMargin; w > most {
				return fmt.Errorf("line %d is %d px; the surface's line holds %d", i+1, w, most)
			}
		}
		return nil
	}
	for i, line := range lines {
		if n := utf8.RuneCountInString(line); n > chars[i] {
			return fmt.Errorf("line %d has %d characters; the surface's line holds %d", i+1, n, chars[i])
		}
	}
	return nil
}

// Width is line's width in pixels by advances, the caps' advance of each of
// 0x20 to 0x7E (protocol.Caps.Advances), without kerning. Fits has already
// refused any other character; one here counts nothing.
func Width(line string, advances []int) int {
	w := 0
	for _, r := range line {
		if i := int(r) - 0x20; i >= 0 && i < len(advances) {
			w += advances[i]
		}
	}
	return w
}

// grounds are what the sources ground: digit runs, and times as minutes of
// the day.
type grounds struct {
	numbers map[string]bool
	times   map[int]bool
	loc     *time.Location
}

func (g grounds) collect(v any) {
	switch v := v.(type) {
	case map[string]any:
		for _, e := range v {
			g.collect(e)
		}
	case []any:
		for _, e := range v {
			g.collect(e)
		}
	case float64:
		g.collect(strconv.FormatFloat(v, 'f', -1, 64))
		g.minutes(v)
	case int:
		g.collect(strconv.Itoa(v))
		g.minutes(float64(v))
	case int64:
		g.collect(strconv.FormatInt(v, 10))
		g.minutes(float64(v))
	case time.Time:
		g.collect(v.Format(time.RFC3339Nano))
	case string:
		for _, run := range digitRun.FindAllString(v, -1) {
			g.numbers[canonical(run)] = true
		}
		// A source's number words ground the number they say, as a line's
		// are read (ADR 0018's decision 4): "Three Horseshoes" in a notice
		// grounds "Three Horseshoes" in its line.
		for _, n := range numberWords(v) {
			g.numbers[strconv.Itoa(n.value)] = true
		}
		// A timestamp is an instant: its time grounds as the profile's clock
		// reads it, not as the UTC clock it's written in, which in summer is
		// an hour off (18.1's review, L1). So it's cut out before the clock
		// scan; one that doesn't parse stays, for the scan.
		clocks := v
		if g.loc != nil {
			clocks = stamp.ReplaceAllStringFunc(v, func(s string) string {
				t, err := time.Parse(time.RFC3339Nano, s)
				if err != nil {
					return s
				}
				t = t.In(g.loc)
				g.times[t.Hour()*60+t.Minute()] = true
				return " "
			})
		}
		for _, m := range clock.FindAllStringSubmatch(clocks, -1) {
			g.times[minuteOfDay(m[1], m[2])] = true
		}
	default:
		g.collect(fmt.Sprint(v))
	}
}

// minutes adds the minutes a number of seconds may be written as, ⌊s/60⌋
// and ⌈s/60⌉: grounding's first allowed derivation. Any number may be
// seconds, since a fact doesn't carry its unit.
func (g grounds) minutes(s float64) {
	if s < 0 || math.IsInf(s, 0) || math.IsNaN(s) {
		return
	}
	g.numbers[strconv.FormatFloat(math.Floor(s/60), 'f', 0, 64)] = true
	g.numbers[strconv.FormatFloat(math.Ceil(s/60), 'f', 0, 64)] = true
}

// minuteOfDay is H:MM or HH:MM as minutes, so "8:05" and "08:05" are one
// time.
func minuteOfDay(h, m string) int {
	hh, _ := strconv.Atoi(h)
	mm, _ := strconv.Atoi(m)
	return hh*60 + mm
}

// numberWord gives each English number word its value; scale words
// multiply what comes before them. Ordinals ("first", "second") aren't
// read: they're words of order, not counts, and "second" is a unit too.
var numberWord = map[string]int{
	"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9,
	"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16,
	"seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
	"hundred": 100, "thousand": 1000,
}

// wordToken splits text into runs of letters and runs of anything else.
var wordToken = regexp.MustCompile(`\p{L}+|[^\p{L}]+`)

// A spelled number is a run of number words and the number it says.
type spelled struct {
	words string
	value int
}

// numberWords are text's runs of number words, each run its words joined by
// spaces or hyphens alone, such as "twenty-five" or "one hundred".
func numberWords(text string) []spelled {
	var out []spelled
	var run []string
	end := func() {
		if len(run) == 0 {
			return
		}
		total, cur := 0, 0
		for _, w := range run {
			switch v := numberWord[w]; v {
			case 100:
				cur = max(cur, 1) * 100
			case 1000:
				total += max(cur, 1) * 1000
				cur = 0
			default:
				cur += v
			}
		}
		out = append(out, spelled{strings.Join(run, " "), total + cur})
		run = nil
	}
	for _, tok := range wordToken.FindAllString(text, -1) {
		if _, ok := numberWord[strings.ToLower(tok)]; ok {
			run = append(run, strings.ToLower(tok))
			continue
		}
		if len(run) > 0 && strings.Trim(tok, " -") == "" && len(tok) == 1 {
			continue // one space or hyphen between number words
		}
		end()
	}
	end()
	return out
}

// canonical is a digit run without its leading zeros, so "07" is "7".
func canonical(run string) string {
	if s := strings.TrimLeft(run, "0"); s != "" {
		return s
	}
	return "0"
}
