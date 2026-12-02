package config

import (
	"regexp"
	"strconv"

	"github.com/pelletier/go-toml/v2/unstable"
)

// bareKey is a key TOML lets go unquoted.
var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// join is the field path of key k under path: a.b.c, with keys TOML would
// quote in quotes, such as surface.buttons."PWR.short".
func join(path, k string) string {
	if !bareKey.MatchString(k) {
		k = strconv.Quote(k)
	}
	if path == "" {
		return k
	}
	return path + "." + k
}

// index is the field path of element i of the array at path: a[2].
func index(path string, i int) string { return path + "[" + strconv.Itoa(i) + "]" }

// lines maps each field path in a TOML document to its 1-based line: each
// table, each key and each array element, as join and index write them.
// Entries of an array of tables are numbered in the file's order, as
// processors[0], processors[1].
type lines map[string]int

// lineIndex indexes doc, which decodes without error.
func lineIndex(doc []byte) lines {
	ls := lines{}
	counts := map[string]int{} // array tables seen so far, by path
	var p unstable.Parser
	p.Reset(doc)
	table := ""
	for p.NextExpression() {
		e := p.Expression()
		switch e.Kind {
		case unstable.Table, unstable.ArrayTable:
			path, line := ls.key(&p, "", e.Key())
			if e.Kind == unstable.ArrayTable {
				n := counts[path]
				counts[path] = n + 1
				path = index(path, n)
			}
			ls[path] = line
			table = path
		case unstable.KeyValue:
			ls.keyValue(&p, table, e)
		}
	}
	return ls
}

// key records each part of a dotted key under path, and gives the whole
// key's path and the line of its first part.
func (ls lines) key(p *unstable.Parser, path string, it unstable.Iterator) (string, int) {
	line := 0
	for it.Next() {
		n := it.Node()
		path = join(path, string(n.Data))
		if line == 0 {
			line = p.Shape(n.Raw).Start.Line
		}
		if _, ok := ls[path]; !ok {
			ls[path] = line
		}
	}
	return path, line
}

// keyValue records a key = value under path, and what's inside an inline
// table or an array value.
func (ls lines) keyValue(p *unstable.Parser, path string, kv *unstable.Node) {
	path, line := ls.key(p, path, kv.Key())
	ls[path] = line
	ls.value(p, path, kv.Value())
}

func (ls lines) value(p *unstable.Parser, path string, v *unstable.Node) {
	switch v.Kind {
	case unstable.InlineTable:
		it := v.Children()
		for it.Next() {
			ls.keyValue(p, path, it.Node())
		}
	case unstable.Array:
		it := v.Children()
		for i := 0; it.Next(); i++ {
			n := it.Node()
			at := index(path, i)
			if l := p.Shape(n.Raw).Start.Line; l > 0 {
				ls[at] = l
			} else {
				ls[at] = ls[path]
			}
			ls.value(p, at, n)
		}
	}
}

// line is the line of path, or of the nearest enclosing field that has one.
func (ls lines) line(path string) int {
	for path != "" {
		if l, ok := ls[path]; ok {
			return l
		}
		path = parent(path)
	}
	return 0
}

// parent is the field path that holds path: a.b for a.b.c, and a for a[2].
func parent(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		switch path[i] {
		case '.', '[':
			return path[:i]
		case '"':
			// Skip back over a quoted key.
			for i--; i >= 0 && path[i] != '"'; i-- {
			}
		}
	}
	return ""
}
