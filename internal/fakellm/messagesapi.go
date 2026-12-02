package fakellm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"regexp/syntax"
	"slices"
	"sort"
	"strings"
)

// What the Messages API refuses in a request's schemas, for the HTTP fakes
// of it (design D8, S1-6). The real API answers 400 to a request whose
// output_config.format.schema, or a strict tool's input_schema, uses JSON
// Schema it doesn't take (Anthropic's structured outputs docs, §JSON Schema
// limitations, read 2026-11-09; ADR 0017's decision 6). The fakes refuse
// the same, so a schema the API won't take can't pass offline (task 17.2b).

// unsupported are the keywords the API doesn't take anywhere in a schema.
var unsupported = []string{"maxItems", "minLength", "maxLength", "minimum", "maximum", "multipleOf"}

// SchemaRefusal is the API's message for a request body whose
// output_config.format.schema, or a strict tool's input_schema, holds at
// any depth an unsupported keyword, a minItems other than 0 or 1, or an
// additionalProperties other than false. It's "" when the API takes them.
func SchemaRefusal(body []byte) string {
	var req struct {
		OutputConfig struct {
			Format struct {
				Schema any `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
		Tools []struct {
			Name        string `json:"name"`
			Strict      bool   `json:"strict"`
			InputSchema any    `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}
	if msg := refusal("output_config.format.schema", req.OutputConfig.Format.Schema); msg != "" {
		return msg
	}
	for i, t := range req.Tools {
		if !t.Strict {
			continue
		}
		if msg := refusal(fmt.Sprintf("tools.%d.custom.input_schema", i), t.InputSchema); msg != "" {
			return msg
		}
	}
	return ""
}

// refusal is the API's message for the first thing in schema it doesn't
// take, or "".
func refusal(at string, schema any) string {
	switch s := schema.(type) {
	case []any:
		for _, e := range s {
			if msg := refusal(at, e); msg != "" {
				return msg
			}
		}
	case map[string]any:
		typ, _ := s["type"].(string)
		keys := make([]string, 0, len(s))
		for k := range s {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := s[k]
			switch {
			case slices.Contains(unsupported, k):
				return fmt.Sprintf("%s: For '%s' type, property '%s' is not supported", at, typ, k)
			case k == "minItems" && v != 0.0 && v != 1.0:
				return fmt.Sprintf("%s: For 'array' type, 'minItems' values other than 0 or 1 are not supported", at)
			case k == "additionalProperties" && v != false:
				return fmt.Sprintf("%s: For 'object' type, 'additionalProperties' must be explicitly set to false", at)
			case k == "pattern" && bounded(v):
				return tooComplex
			}
		}
		// Every value that may hold a schema: properties, items, anyOf, $defs
		// and the rest. A property's name is never taken for a keyword.
		for _, k := range keys {
			switch k {
			case "properties", "$defs", "definitions", "patternProperties":
				if m, ok := s[k].(map[string]any); ok {
					names := make([]string, 0, len(m))
					for n := range m {
						names = append(names, n)
					}
					sort.Strings(names)
					for _, n := range names {
						if msg := refusal(at, m[n]); msg != "" {
							return msg
						}
					}
				}
			case "items", "prefixItems", "anyOf", "allOf", "oneOf", "not":
				if msg := refusal(at, s[k]); msg != "" {
					return msg
				}
			}
		}
	}
	return ""
}

// tooComplex is the API's message for a schema it won't compile, as 17.3's
// third run got it for ^[ -~]{1,38}$ in an array's items (ADR 0018's
// decision 3 revised). Other times the call got no answer at all.
const tooComplex = "Schema is too complex."

// bounded is whether pattern, a pattern keyword's value, holds a bounded
// repetition, {n}, {n,} or {n,m}, which the fakes refuse wherever it is
// (task 17.2g). A pattern that won't parse is left to the API.
func bounded(pattern any) bool {
	p, ok := pattern.(string)
	if !ok {
		return false
	}
	re, err := syntax.Parse(p, syntax.Perl)
	if err != nil {
		return false
	}
	var walk func(*syntax.Regexp) bool
	walk = func(re *syntax.Regexp) bool {
		if re.Op == syntax.OpRepeat {
			return true
		}
		return slices.ContainsFunc(re.Sub, walk)
	}
	return walk(re)
}

// PatternBroken is the fake's message when reply, a Messages API response
// body, answers with a string that breaks a pattern in request's schemas:
// in its text, the output that output_config.format's schema describes, or
// in a tool_use's input, that the tool's strict schema describes. The real
// API decodes to a string schema's pattern, so it never sends such an
// answer (ADR 0018's decision 3); a fake that did would pass a test the
// real API can't. It's "" when the answer keeps every pattern.
func PatternBroken(request, reply []byte) string {
	var req struct {
		OutputConfig struct {
			Format struct {
				Schema any `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
		Tools []struct {
			Name        string `json:"name"`
			Strict      bool   `json:"strict"`
			InputSchema any    `json:"input_schema"`
		} `json:"tools"`
	}
	var resp struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if json.Unmarshal(request, &req) != nil || json.Unmarshal(reply, &resp) != nil {
		return ""
	}
	var text strings.Builder
	for _, b := range resp.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			for _, t := range req.Tools {
				if t.Name == b.Name && t.Strict {
					var in any
					if json.Unmarshal(b.Input, &in) == nil {
						if msg := broken("tool "+t.Name+"'s input", t.InputSchema, in); msg != "" {
							return msg
						}
					}
				}
			}
		}
	}
	if req.OutputConfig.Format.Schema != nil && text.Len() > 0 {
		var out any
		if json.Unmarshal([]byte(text.String()), &out) == nil {
			return broken("the output", req.OutputConfig.Format.Schema, out)
		}
	}
	return ""
}

// broken is the message for the first string in v that breaks a pattern of
// schema, which describes v, or "". It follows properties and items, the
// keywords the ops' schemas use.
func broken(at string, schema, v any) string {
	s, ok := schema.(map[string]any)
	if !ok {
		return ""
	}
	if p, ok := s["pattern"].(string); ok {
		if str, ok := v.(string); ok {
			re, err := regexp.Compile(p)
			if err != nil {
				return fmt.Sprintf("fakellm: %s: the pattern %q won't compile: %v", at, p, err)
			}
			if !re.MatchString(str) {
				return fmt.Sprintf("fakellm: %s: %q breaks the pattern %q, which the real API decodes to", at, str, p)
			}
		}
	}
	switch v := v.(type) {
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		names := make([]string, 0, len(v))
		for n := range v {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if msg := broken(at+"."+n, props[n], v[n]); msg != "" {
				return msg
			}
		}
	case []any:
		for i, e := range v {
			if msg := broken(fmt.Sprintf("%s[%d]", at, i), s["items"], e); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// RefusePattern answers w with an error when reply breaks a pattern of
// body's schemas (PatternBroken): 400, an invalid_request_error with its
// message, so the call fails rather than give a test an answer the real
// API can't. It's whether it did.
func RefusePattern(w http.ResponseWriter, body, reply []byte) bool {
	msg := PatternBroken(body, reply)
	if msg == "" {
		return false
	}
	b, _ := json.Marshal(map[string]any{
		"type":       "error",
		"error":      map[string]string{"type": "invalid_request_error", "message": msg},
		"request_id": "req_011FAKEpatternbroken001",
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	w.Write(b)
	return true
}

// RefuseSchema answers w as the API does when body's schemas hold what it
// doesn't take: 400, an invalid_request_error with SchemaRefusal's
// message. It's whether it did.
func RefuseSchema(w http.ResponseWriter, body []byte) bool {
	msg := SchemaRefusal(body)
	if msg == "" {
		return false
	}
	b, _ := json.Marshal(map[string]any{
		"type":       "error",
		"error":      map[string]string{"type": "invalid_request_error", "message": msg},
		"request_id": "req_011FAKEschemarefused0001",
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	w.Write(b)
	return true
}
