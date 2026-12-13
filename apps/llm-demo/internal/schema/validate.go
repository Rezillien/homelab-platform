// Package schema checks a JSON value against the subset of JSON Schema the
// demo's presets use, which is also what llama-server turns into a grammar:
// type, properties, required, additionalProperties, items, enum, const,
// minLength/maxLength, pattern, minimum/maximum and minItems/maxItems.
//
// It exists so the demo can show, for every reply, whether the output really
// matches the schema, with or without constrained decoding. Keywords outside
// the subset are reported by Check, so a custom schema never passes by
// silently skipping a rule.
package schema

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Supported lists the keywords Validate understands. Annotations that never
// constrain a value ($schema, title, description, examples, default) are
// accepted too.
var supported = map[string]bool{
	"type": true, "properties": true, "required": true,
	"additionalProperties": true, "items": true, "enum": true, "const": true,
	"minLength": true, "maxLength": true, "pattern": true,
	"minimum": true, "maximum": true, "minItems": true, "maxItems": true,
	"$schema": true, "title": true, "description": true, "examples": true,
	"default": true,
}

// MaxErrors caps the list Validate returns; the first few say enough.
const MaxErrors = 20

// Check reports what in a schema Validate can't enforce: unknown keywords,
// and keyword arguments of the wrong kind or range (a non-object
// "properties", a bad pattern, a string-valued minimum, a negative
// maxLength, a minimum above the maximum). Validate would otherwise skip
// such a rule silently, so the server rejects the schema before any model
// call.
func Check(s map[string]any) []string {
	var out []string
	check(s, "#", &out)
	return out
}

var jsonTypes = map[string]bool{
	"string": true, "number": true, "integer": true, "boolean": true,
	"array": true, "object": true, "null": true,
}

func check(s map[string]any, at string, out *[]string) {
	bad := func(format string, a ...any) { *out = append(*out, at+": "+fmt.Sprintf(format, a...)) }
	keys := sortedKeys(s)
	for _, k := range keys {
		if !supported[k] {
			*out = append(*out, fmt.Sprintf("%s: keyword %q isn't supported", at, k))
		}
	}
	if t, ok := s["type"]; ok {
		switch tt := t.(type) {
		case string:
			if !jsonTypes[tt] {
				bad("type %q isn't a JSON type", tt)
			}
		case []any:
			if len(tt) == 0 {
				bad("type must not be an empty list")
			}
			for _, x := range tt {
				if name, isStr := x.(string); !isStr || !jsonTypes[name] {
					bad("type list holds %s, not a JSON type name", compact(x))
				}
			}
		default:
			bad("type must be a string or a list of strings")
		}
	}
	// Counts: non-negative integers. Bounds: finite numbers. Each pair in order.
	for _, pair := range [][2]string{{"minLength", "maxLength"}, {"minItems", "maxItems"}, {"minimum", "maximum"}} {
		var vals [2]float64
		var have [2]bool
		for i, k := range pair {
			v, ok := s[k]
			if !ok {
				continue
			}
			f, isNum := v.(float64)
			switch {
			case !isNum || math.IsNaN(f) || math.IsInf(f, 0):
				bad("%s must be a number", k)
			case k != "minimum" && k != "maximum" && (f < 0 || f != math.Trunc(f)):
				bad("%s must be a non-negative integer", k)
			default:
				vals[i], have[i] = f, true
			}
		}
		if have[0] && have[1] && vals[0] > vals[1] {
			bad("%s %v is above %s %v", pair[0], vals[0], pair[1], vals[1])
		}
	}
	if r, ok := s["required"]; ok {
		list, isList := r.([]any)
		if !isList {
			bad("required must be a list of property names")
		}
		for _, x := range list {
			if _, isStr := x.(string); !isStr {
				bad("required holds %s, not a property name", compact(x))
			}
		}
	}
	if e, ok := s["enum"]; ok {
		if list, isList := e.([]any); !isList || len(list) == 0 {
			bad("enum must be a non-empty list")
		}
	}
	if p, ok := s["pattern"]; ok {
		ps, isStr := p.(string)
		if !isStr {
			*out = append(*out, at+": pattern must be a string")
		} else if _, err := regexp.Compile(ps); err != nil {
			*out = append(*out, fmt.Sprintf("%s: bad pattern: %v", at, err))
		}
	}
	if p, ok := s["properties"]; ok {
		props, isObj := p.(map[string]any)
		if !isObj {
			*out = append(*out, at+": properties must be an object")
		}
		for _, name := range sortedKeys(props) {
			sub, isObj := props[name].(map[string]any)
			if !isObj {
				*out = append(*out, fmt.Sprintf("%s/properties/%s: must be an object", at, name))
				continue
			}
			check(sub, at+"/properties/"+name, out)
		}
	}
	if it, ok := s["items"]; ok {
		sub, isObj := it.(map[string]any)
		if !isObj {
			*out = append(*out, at+": items must be an object")
		} else {
			check(sub, at+"/items", out)
		}
	}
	if ap, ok := s["additionalProperties"]; ok {
		switch v := ap.(type) {
		case bool:
		case map[string]any:
			check(v, at+"/additionalProperties", out)
		default:
			*out = append(*out, at+": additionalProperties must be a boolean or an object")
		}
	}
}

// Validate checks v (as decoded by encoding/json with UseNumber off, so
// numbers are float64) against s, and returns the problems as
// "path: message" lines. An empty result means v matches.
func Validate(s map[string]any, v any) []string {
	var out []string
	validate(s, v, "$", &out)
	if len(out) > MaxErrors {
		out = append(out[:MaxErrors], fmt.Sprintf("... and %d more", len(out)-MaxErrors))
	}
	return out
}

func validate(s map[string]any, v any, at string, out *[]string) {
	add := func(format string, a ...any) {
		*out = append(*out, at+": "+fmt.Sprintf(format, a...))
	}

	if t, ok := s["type"]; ok && !typeMatches(t, v) {
		add("expected %s, got %s", typeString(t), kind(v))
		return // the other keywords assume the right type
	}
	if c, ok := s["const"]; ok && !equal(c, v) {
		add("must be %s", compact(c))
	}
	if e, ok := s["enum"].([]any); ok {
		found := false
		for _, x := range e {
			if equal(x, v) {
				found = true
				break
			}
		}
		if !found {
			add("must be one of %s", compact(e))
		}
	}

	switch x := v.(type) {
	case string:
		n := utf8.RuneCountInString(x)
		if m, ok := num(s["minLength"]); ok && float64(n) < m {
			add("shorter than %v characters", m)
		}
		if m, ok := num(s["maxLength"]); ok && float64(n) > m {
			add("longer than %v characters", m)
		}
		if p, ok := s["pattern"].(string); ok {
			if re, err := regexp.Compile(p); err == nil && !re.MatchString(x) {
				add("doesn't match %q", p)
			}
		}
	case float64:
		if m, ok := num(s["minimum"]); ok && x < m {
			add("below the minimum %v", m)
		}
		if m, ok := num(s["maximum"]); ok && x > m {
			add("above the maximum %v", m)
		}
	case []any:
		if m, ok := num(s["minItems"]); ok && float64(len(x)) < m {
			add("fewer than %v items", m)
		}
		if m, ok := num(s["maxItems"]); ok && float64(len(x)) > m {
			add("more than %v items", m)
		}
		if items, ok := s["items"].(map[string]any); ok {
			for i, el := range x {
				validate(items, el, fmt.Sprintf("%s[%d]", at, i), out)
			}
		}
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				name, _ := r.(string)
				if _, present := x[name]; !present {
					add("missing required property %q", name)
				}
			}
		}
		for _, name := range sortedKeys(x) {
			child := at + "." + name
			if sub, ok := props[name].(map[string]any); ok {
				validate(sub, x[name], child, out)
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					*out = append(*out, child+": property isn't allowed")
				}
			case map[string]any:
				validate(ap, x[name], child, out)
			}
		}
	}
}

func typeMatches(t, v any) bool {
	switch tt := t.(type) {
	case string:
		return isType(tt, v)
	case []any:
		for _, x := range tt {
			if s, ok := x.(string); ok && isType(s, v) {
				return true
			}
		}
	}
	return false
}

func isType(t string, v any) bool {
	switch t {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f) && !math.IsInf(f, 0)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "null":
		return v == nil
	}
	return false
}

func kind(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		if x == math.Trunc(x) {
			return "integer"
		}
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func typeString(t any) string {
	if l, ok := t.([]any); ok {
		parts := make([]string, 0, len(l))
		for _, x := range l {
			parts = append(parts, fmt.Sprint(x))
		}
		return strings.Join(parts, " or ")
	}
	return fmt.Sprint(t)
}

func num(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

// equal compares two decoded JSON values. Re-encoding sorts object keys, so
// key order doesn't matter.
func equal(a, b any) bool {
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ja) == string(jb)
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
