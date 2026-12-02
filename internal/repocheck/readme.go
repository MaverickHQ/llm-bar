package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// readmeSections are R3.2's: the README's ## sections, in this order, as
// herdr-pager's README has them (phase 4's D69).
var readmeSections = []string{
	"Status", "Why a bar", "What it does", "How it works", "Safety", "The hardware",
	"Install", "Build from source", "Limitations", "The buttons and the screen",
	"By the numbers", "Roadmap", "Develop", "Documentation", "Built with", "Licence",
}

// The parts of the README's centred header, in R3.1's order.
const (
	partImage   = "the social preview image"
	partTagline = "the tagline (a line in bold)"
	partPitch   = "the pitch"
	partBadges  = "the badges"
	partLinks   = "the line of links to its sections"
)

var headerParts = []string{partImage, partTagline, partPitch, partBadges, partLinks}

var (
	// tagline is a line wholly in bold.
	tagline = regexp.MustCompile(`^\*\*[^*].*\*\*$`)
	// badge is a linked image on a line of its own: [![alt](image)](link).
	badge = regexp.MustCompile(`^\[!\[([^\]]*)\]\(([^)\s]+)\)\]\(([^)\s]+)\)$`)
	// linksLine is two or more links to the README's own headings, and
	// nothing else but the dots between them.
	linksLine = regexp.MustCompile(`^\[[^\]]+\]\(#[^)\s]+\)(?:\s*·\s*\[[^\]]+\]\(#[^)\s]+\))+$`)
	// sentenceEnd is a full stop, question or exclamation mark that ends a
	// sentence: before a space or the paragraph's end.
	sentenceEnd = regexp.MustCompile(`[.!?](?:\s|$)`)
	// mdLink is a Markdown link's or image's target; htmlLink an HTML
	// attribute's.
	mdLink   = regexp.MustCompile(`\]\(([^)\s]+)`)
	htmlLink = regexp.MustCompile(`(?:src|href)="([^"]+)"`)
	// inlineCode is a code span, which holds no link.
	inlineCode = regexp.MustCompile("`[^`]*`")
	// webURL is an address on the web, whose digits are no stop's code.
	webURL = regexp.MustCompile(`[a-z]+://[^\s)"'>]+`)
	// stopCode is a word of five digits: a stop's code is five, printed on
	// its sign (phase 4's R14.4).
	stopCode = regexp.MustCompile(`\b[0-9]{5}\b`)
	// heading is a Markdown heading of any level, outside code.
	heading = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)
)

// exampleCode is the example stop's code, as its sign has it (testdata's
// stop_search_code.json).
const exampleCode = "71995"

// readmeLine is one of the README's lines, by its number.
type readmeLine struct {
	n    int
	text string
	code bool // inside a fenced code block, or its fence
}

// Readme is phase 4's rule for the README (R3.1, R3.2, R3.8; seam S4-5):
//   - it opens with a centred block (<div align="center">) holding, in this
//     order, the social preview image, a tagline in bold, a pitch of two
//     sentences, three badges (CI, licence, the latest release) and a line
//     of links to its sections;
//   - its ## sections are R3.2's, in R3.2's order, and no others;
//   - every image and relative link resolves: to a heading of its own, or
//     to a file or folder of the tree that isn't private (D56), since a
//     private one isn't in the public tree;
//   - the only stop it names, by NaPTAN id or by the 5-digit code on its
//     sign, is the docs' example, 490000173RC, code 71995.
func Readme(root string) ([]Violation, error) {
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		return nil, err
	}
	lines := readmeLines(string(data))
	vs := readmeHeader(lines)
	vs = append(vs, readmeSectionOrder(lines)...)
	links, err := readmeLinks(root, lines)
	if err != nil {
		return nil, err
	}
	vs = append(vs, links...)
	return append(vs, readmeStops(lines)...), nil
}

// readmeLines splits a README into its lines, marking those in code.
func readmeLines(s string) []readmeLine {
	var out []readmeLine
	fence := ""
	for i, t := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		trimmed := strings.TrimSpace(t)
		inCode := fence != ""
		switch {
		case fence == "" && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")):
			fence, inCode = trimmed[:3], true
		case fence != "" && strings.HasPrefix(trimmed, fence):
			fence = ""
		}
		out = append(out, readmeLine{i + 1, t, inCode})
	}
	return out
}

// readmeAt is a violation of the README at line n.
func readmeAt(n int, what string) Violation { return Violation{"README.md", n, what} }

// readmeHeader checks R3.1's centred block.
func readmeHeader(lines []readmeLine) []Violation {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start].text) == "" {
		start++
	}
	if start == len(lines) || strings.TrimSpace(lines[start].text) != `<div align="center">` {
		n := 1
		if start < len(lines) {
			n = lines[start].n
		}
		return []Violation{readmeAt(n, `doesn't open with a centred block, <div align="center">, as R3.1 asks`)}
	}
	end := -1
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i].text) == "</div>" {
			end = i
			break
		}
	}
	if end < 0 {
		return []Violation{readmeAt(lines[start].n, "its centred block never ends: no </div>")}
	}

	// Each part of the block, by its first line; a paragraph's lines are one
	// part, and so are the badges' lines.
	type part struct {
		kind string
		n    int
		text string
	}
	var parts []part
	var badges []readmeLine
	for _, l := range lines[start+1 : end] {
		t := strings.TrimSpace(l.text)
		kind := partPitch
		switch {
		case t == "":
			if len(parts) > 0 && parts[len(parts)-1].kind == partPitch {
				parts = append(parts, part{kind: ""}) // the paragraph ends
			}
			continue
		case strings.HasPrefix(t, "<img") || strings.HasPrefix(t, "!["):
			kind = partImage
		case tagline.MatchString(t):
			kind = partTagline
		case badge.MatchString(t):
			kind = partBadges
			badges = append(badges, l)
		case linksLine.MatchString(t):
			kind = partLinks
		}
		if last := len(parts) - 1; last >= 0 && parts[last].kind == kind && (kind == partPitch || kind == partBadges) {
			parts[last].text += " " + t
			continue
		}
		parts = append(parts, part{kind, l.n, t})
	}
	var got []part
	for _, p := range parts {
		if p.kind != "" {
			got = append(got, p)
		}
	}

	var vs []Violation
	for i, want := range headerParts {
		if i == len(got) {
			vs = append(vs, readmeAt(lines[end].n, "its centred block ends before "+want+" (R3.1)"))
			break
		}
		if got[i].kind != want {
			vs = append(vs, readmeAt(got[i].n, "its centred block holds "+got[i].kind+" where R3.1 wants "+want))
			break
		}
	}
	if len(vs) == 0 && len(got) > len(headerParts) {
		vs = append(vs, readmeAt(got[len(headerParts)].n, "its centred block holds "+got[len(headerParts)].kind+" after "+partLinks))
	}
	for _, p := range got {
		if p.kind == partPitch {
			if n := len(sentenceEnd.FindAllString(p.text, -1)); n != 2 {
				vs = append(vs, readmeAt(p.n, "its pitch is "+strconv.Itoa(n)+" sentences; R3.1 wants two"))
			}
			break
		}
	}
	return append(vs, readmeBadges(badges)...)
}

// The badges R3.1 asks for, in its order, each known by what it shows or
// where it goes.
var badgeKinds = []struct {
	name string
	is   func(image, link string) bool
}{
	{"CI", func(image, _ string) bool { return strings.Contains(image, "/actions/workflows/ci.yml/badge.svg") }},
	{"licence", func(_, link string) bool { return link == "LICENSE" }},
	{"latest release", func(image, link string) bool {
		return strings.Contains(image, "/release/") && strings.Contains(link, "/releases")
	}},
}

// readmeBadges checks R3.1's three badges, in its order.
func readmeBadges(badges []readmeLine) []Violation {
	if len(badges) == 0 {
		return nil // the header's parts say so
	}
	if len(badges) != len(badgeKinds) {
		return []Violation{readmeAt(badges[0].n, "it has "+strconv.Itoa(len(badges))+" badges; R3.1 wants three: CI, licence and latest release")}
	}
	for i, b := range badges {
		m := badge.FindStringSubmatch(strings.TrimSpace(b.text))
		if !badgeKinds[i].is(m[2], m[3]) {
			return []Violation{readmeAt(b.n, "its badge "+strconv.Itoa(i+1)+" isn't the "+badgeKinds[i].name+" badge: R3.1 wants CI, licence and latest release, in that order")}
		}
	}
	return nil
}

// readmeSectionOrder checks R3.2's sections and their order.
func readmeSectionOrder(lines []readmeLine) []Violation {
	type section struct {
		n    int
		name string
	}
	var got []section
	for _, l := range lines {
		if !l.code && strings.HasPrefix(l.text, "## ") {
			got = append(got, section{l.n, strings.TrimSpace(strings.TrimPrefix(l.text, "## "))})
		}
	}
	want := "R3.2 wants " + strings.Join(readmeSections, ", ") + ", in that order"
	for i, s := range got {
		if i == len(readmeSections) {
			return []Violation{readmeAt(s.n, "its section "+s.name+" comes after the last of R3.2's: "+want)}
		}
		if s.name != readmeSections[i] {
			return []Violation{readmeAt(s.n, "its section "+strconv.Itoa(i+1)+" is "+s.name+", where "+readmeSections[i]+" should be: "+want)}
		}
	}
	if len(got) < len(readmeSections) {
		return []Violation{readmeAt(lines[len(lines)-1].n, "it ends before the section "+readmeSections[len(got)]+": "+want)}
	}
	return nil
}

// readmeLinks checks that every image and relative link resolves (R3.1:
// the image; S4-5: the links).
func readmeLinks(root string, lines []readmeLine) ([]Violation, error) {
	return linkViolations(root, "README.md", lines)
}

// lineTargets are a line's link and image targets, Markdown's and HTML's,
// outside code spans; none for a line in a code block.
func lineTargets(l readmeLine) []string {
	if l.code {
		return nil
	}
	text := inlineCode.ReplaceAllString(l.text, "")
	var targets []string
	for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
		targets = append(targets, m[1])
	}
	for _, m := range htmlLink.FindAllStringSubmatch(text, -1) {
		targets = append(targets, m[1])
	}
	return targets
}

// linkViolations checks that every image and relative link in file, a
// Markdown file of the tree by its slash path, whose lines are lines,
// resolves: to one of its own headings, or to a file or folder of the
// public tree, relative to file's folder.
func linkViolations(root, file string, lines []readmeLine) ([]Violation, error) {
	anchors := map[string]bool{}
	seen := map[string]int{}
	for _, l := range lines {
		if m := heading.FindStringSubmatch(l.text); m != nil && !l.code {
			slug := slugOf(m[2])
			if k := seen[slug]; k > 0 {
				anchors[slug+"-"+strconv.Itoa(k)] = true
			} else {
				anchors[slug] = true
			}
			seen[slug]++
		}
	}
	var vs []Violation
	for _, l := range lines {
		for _, t := range lineTargets(l) {
			why, err := unresolved(root, path.Dir(file), t, anchors)
			if err != nil {
				return nil, err
			}
			if why != "" {
				vs = append(vs, Violation{file, l.n, "links to " + t + ", " + why})
			}
		}
	}
	return vs, nil
}

// unresolved says why target, a link in a file in the folder base (a slash
// path from the tree's root), doesn't resolve, or "" if it does or is on the
// web. anchors are the file's own headings.
func unresolved(root, base, target string, anchors map[string]bool) (string, error) {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
		return "", nil
	}
	if a, ok := strings.CutPrefix(target, "#"); ok {
		if !anchors[a] {
			return "which is no heading of the file", nil
		}
		return "", nil
	}
	rel, _, _ := strings.Cut(target, "#")
	rel, _, _ = strings.Cut(rel, "?")
	if path.IsAbs(rel) {
		return "which is outside the repository", nil
	}
	rel = path.Join(base, rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "which is outside the repository", nil
	}
	if private(rel) || private(rel+"/") {
		return "which is private (D56) and not in the public tree", nil
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
		return "which isn't there", nil
	} else if err != nil {
		return "", err
	}
	return "", nil
}

// slugOf is a heading's anchor as GitHub makes it: lower case, its spaces
// made hyphens, and every other character but letters, digits, hyphens and
// underscores dropped.
func slugOf(h string) string {
	h = inlineCode.ReplaceAllStringFunc(h, func(s string) string { return strings.Trim(s, "`") })
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// readmeStops checks R3.8: the only stop the README names is the example's.
func readmeStops(lines []readmeLine) []Violation {
	var vs []Violation
	for _, l := range lines {
		for _, id := range stopID.FindAllString(l.text, -1) {
			if id != exampleStop {
				vs = append(vs, readmeAt(l.n, "names the stop "+id+": R3.8 allows only the docs' example, "+exampleStop))
			}
		}
		for _, code := range stopCode.FindAllString(webURL.ReplaceAllString(l.text, ""), -1) {
			if code != exampleCode {
				vs = append(vs, readmeAt(l.n, "names the stop code "+code+": R3.8 allows only the docs' example's, "+exampleCode))
			}
		}
	}
	return vs
}
