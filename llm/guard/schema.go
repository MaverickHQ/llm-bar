package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// ErrRefused is a response the model refused (stop_reason refusal), which
// is a guard failure (R8.3, D5).
var ErrRefused = errors.New("the model refused")

// Answered checks that resp is an answer and not a refusal (R8.3).
func Answered(resp llm.Response) error {
	if resp.StopReason == llm.StopRefusal {
		return ErrRefused
	}
	return nil
}

// Valid checks output against schema (R8.3): the op's full JSON schema. The
// request's output_config.format is the same schema less what the API
// refuses, such as maxItems (llm/client, ADR 0017's decision 6), so this
// guard is what holds those limits. It knows the subset the ops' schemas
// use: type (object, array, string, boolean, integer, number), properties,
// required, additionalProperties false, enum, items, minItems and maxItems.
func Valid(schema, output json.RawMessage) error {
	var s node
	if err := json.Unmarshal(schema, &s); err != nil {
		return fmt.Errorf("the op's schema: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(output))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	if dec.More() {
		return fmt.Errorf("more than one JSON value")
	}
	return s.check("output", v)
}

// node is one schema.
type node struct {
	Type                 string           `json:"type"`
	Properties           map[string]*node `json:"properties"`
	Required             []string         `json:"required"`
	AdditionalProperties *bool            `json:"additionalProperties"`
	Enum                 []any            `json:"enum"`
	Items                *node            `json:"items"`
	MinItems             *int             `json:"minItems"`
	MaxItems             *int             `json:"maxItems"`
}

func (s *node) check(at string, v any) error {
	switch s.Type {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: want an object, got %s", at, kind(v))
		}
		for _, name := range s.Required {
			if _, ok := obj[name]; !ok {
				return fmt.Errorf("%s: no %q", at, name)
			}
		}
		for name, e := range obj {
			p, ok := s.Properties[name]
			if !ok {
				if s.AdditionalProperties != nil && !*s.AdditionalProperties {
					return fmt.Errorf("%s: %q isn't in the schema", at, name)
				}
				continue
			}
			if err := p.check(at+"."+name, e); err != nil {
				return err
			}
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: want an array, got %s", at, kind(v))
		}
		if s.MinItems != nil && len(arr) < *s.MinItems {
			return fmt.Errorf("%s: %d items; want at least %d", at, len(arr), *s.MinItems)
		}
		if s.MaxItems != nil && len(arr) > *s.MaxItems {
			return fmt.Errorf("%s: %d items; want at most %d", at, len(arr), *s.MaxItems)
		}
		if s.Items != nil {
			for i, e := range arr {
				if err := s.Items.check(fmt.Sprintf("%s[%d]", at, i), e); err != nil {
					return err
				}
			}
		}
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("%s: want a string, got %s", at, kind(v))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: want a boolean, got %s", at, kind(v))
		}
	case "integer":
		n, ok := v.(json.Number)
		if _, err := n.Int64(); !ok || err != nil {
			return fmt.Errorf("%s: want an integer, got %s", at, kind(v))
		}
	case "number":
		if _, ok := v.(json.Number); !ok {
			return fmt.Errorf("%s: want a number, got %s", at, kind(v))
		}
	default:
		return fmt.Errorf("%s: the schema's type %q isn't one the guard knows", at, s.Type)
	}
	if s.Enum != nil && !slices.Contains(s.Enum, v) {
		return fmt.Errorf("%s: %v isn't one of %v", at, v, s.Enum)
	}
	return nil
}

// kind names v's JSON type, for a problem.
func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	}
	return fmt.Sprintf("%T", v)
}
