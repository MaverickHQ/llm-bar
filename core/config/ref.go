package config

import (
	"fmt"
	"regexp"
	"strings"
)

// ref is a ${…} reference: a dotted path into the config, such as
// ${profile.places.home.walk}.
var ref = regexp.MustCompile(`\$\{([^}]*)\}`)

// resolve replaces each reference in v's strings, in place, with what it
// names in doc, and calls bad with the field path and the reference of each
// one that names nothing. path is v's own field path.
//
// A string that is one reference and nothing else becomes the value itself,
// of whatever type (lines = "${profile.lines}" is a list); a reference
// inside other text is replaced by the value's text.
func resolve(v any, path string, doc map[string]any, bad func(field, ref string)) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			at := join(path, k)
			if s, ok := e.(string); ok {
				t[k] = resolveString(s, at, doc, bad)
			} else {
				resolve(e, at, doc, bad)
			}
		}
	case []any:
		for i, e := range t {
			at := index(path, i)
			if s, ok := e.(string); ok {
				t[i] = resolveString(s, at, doc, bad)
			} else {
				resolve(e, at, doc, bad)
			}
		}
	}
}

// resolveString is s, at field path, with its references resolved in doc.
func resolveString(s, path string, doc map[string]any, bad func(field, ref string)) any {
	if m := ref.FindStringSubmatch(s); m != nil && m[0] == s {
		v, ok := lookup(doc, m[1])
		if !ok {
			bad(path, m[0])
			return s
		}
		return v
	}
	return ref.ReplaceAllStringFunc(s, func(r string) string {
		v, ok := lookup(doc, ref.FindStringSubmatch(r)[1])
		if !ok {
			bad(path, r)
			return r
		}
		return fmt.Sprint(v)
	})
}

// lookup is the value at the dotted path in doc.
func lookup(doc map[string]any, path string) (any, bool) {
	var v any = doc
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}
