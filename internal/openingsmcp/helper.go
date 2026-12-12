package openingsmcp

import (
	"encoding/json"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jaytaylor/html2text"
)

type stringEnum interface {
	~string
	Validate() error
}

func mustSchema(rawSchema []byte) *jsonschema.Schema {
	var s jsonschema.Schema
	if err := json.Unmarshal(rawSchema, &s); err != nil {
		panic(fmt.Sprintf("openingsmcp tool schema: %v", err))
	}
	return &s
}

func enumArrayProp(name, desc string, enum ...string) string {
	prop := map[string]any{
		"type":        "array",
		"minItems":    1,
		"uniqueItems": true,
		"items":       map[string]any{"type": "string", "enum": enum},
	}
	if desc != "" {
		prop["description"] = desc
	}
	k, _ := json.Marshal(name)
	v, _ := json.Marshal(prop)
	return string(k) + ":" + string(v)
}

func htmlToText(s string) string {
	if s == "" {
		return ""
	}
	if text, err := html2text.FromString(s, html2text.Options{}); err == nil {
		return text
	}
	return s
}

func urlIf(prefix, id string) string {
	if id == "" {
		return ""
	}
	return prefix + id
}

func lookupMap[V any](m map[string]V, key, field string) (V, error) {
	v, ok := m[key]
	if !ok {
		return v, fmt.Errorf("invalid %s %q", field, key)
	}
	return v, nil
}

func lookupAssign[V any](m map[string]V, key, field string, assign func(V)) error {
	if key == "" {
		return nil
	}
	v, err := lookupMap(m, key, field)
	if err == nil {
		assign(v)
	}
	return err
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func validateEnum[T stringEnum](val, field string) (T, error) {
	item := T(val)
	if err := item.Validate(); err != nil {
		return item, fmt.Errorf("invalid %s %q: %w", field, val, err)
	}
	return item, nil
}

func validateEnums[T stringEnum](vals []string, field string) ([]T, error) {
	return mapSliceErr(vals, func(val string) (T, error) { return validateEnum[T](val, field) })
}

func validateOptEnum[T stringEnum](val, field string, assign func(T)) error {
	if val == "" {
		return nil
	}
	v, err := validateEnum[T](val, field)
	if err == nil {
		assign(v)
	}
	return err
}

func mapSlice[T, U any](in []T, fn func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, fn(v))
	}
	return out
}

func mapNonEmptySlice[T, U any](in []T, fn func(T) U) []U {
	if len(in) == 0 {
		return nil
	}
	return mapSlice(in, fn)
}

func mapSliceErr[T, U any](in []T, fn func(T) (U, error)) ([]U, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]U, 0, len(in))
	for _, v := range in {
		u, err := fn(v)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}
