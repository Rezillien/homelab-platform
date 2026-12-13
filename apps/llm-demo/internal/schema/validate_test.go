package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad test JSON %q: %v", s, err)
	}
	return v
}

const quest = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["title", "difficulty", "steps", "gold"],
  "properties": {
    "title": {"type": "string", "minLength": 3, "maxLength": 40},
    "emoji": {"type": "string"},
    "difficulty": {"enum": ["easy", "medium", "hard"]},
    "gold": {"type": "integer", "minimum": 0, "maximum": 500},
    "date": {"type": "string", "pattern": "^\\d{4}-\\d{2}-\\d{2}$"},
    "steps": {
      "type": "array", "minItems": 1, "maxItems": 3,
      "items": {
        "type": "object",
        "required": ["goal"],
        "properties": {"goal": {"type": "string"}}
      }
    },
    "note": {"type": ["string", "null"]}
  }
}`

func TestValidate(t *testing.T) {
	s := decode(t, quest).(map[string]any)
	if p := Check(s); len(p) != 0 {
		t.Fatalf("Check(quest) = %v, want nothing", p)
	}

	tests := []struct {
		name string
		v    string
		want []string // substrings, one per expected error; nil means valid
	}{
		{"valid", `{"title":"The Lost Key","difficulty":"easy","gold":50,"steps":[{"goal":"find it"}],"note":null}`, nil},
		{"emoji counts as one character", `{"title":"🗝️🗝️🗝️","difficulty":"easy","gold":0,"steps":[{"goal":"x"}]}`, nil},
		{"not an object", `[1,2]`, []string{"$: expected object, got array"}},
		{"missing required", `{"title":"abc","difficulty":"easy","steps":[{"goal":"x"}]}`, []string{`missing required property "gold"`}},
		{"enum", `{"title":"abc","difficulty":"brutal","gold":1,"steps":[{"goal":"x"}]}`, []string{"$.difficulty: must be one of"}},
		{"integer", `{"title":"abc","difficulty":"easy","gold":1.5,"steps":[{"goal":"x"}]}`, []string{"$.gold: expected integer, got number"}},
		{"range", `{"title":"abc","difficulty":"easy","gold":900,"steps":[{"goal":"x"}]}`, []string{"above the maximum 500"}},
		{"length", `{"title":"ab","difficulty":"easy","gold":1,"steps":[{"goal":"x"}]}`, []string{"shorter than 3"}},
		{"pattern", `{"title":"abc","difficulty":"easy","gold":1,"date":"tomorrow","steps":[{"goal":"x"}]}`, []string{"$.date: doesn't match"}},
		{"items", `{"title":"abc","difficulty":"easy","gold":1,"steps":[{"goal":"x"},{},{"goal":"y"},{"goal":"z"}]}`,
			[]string{"$.steps: more than 3 items", `$.steps[1]: missing required property "goal"`}},
		{"additional", `{"title":"abc","difficulty":"easy","gold":1,"steps":[{"goal":"x"}],"extra":true}`, []string{"$.extra: property isn't allowed"}},
		{"type list", `{"title":"abc","difficulty":"easy","gold":1,"steps":[{"goal":"x"}],"note":5}`, []string{"expected string or null"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Validate(s, decode(t, tt.v))
			if len(got) != len(tt.want) {
				t.Fatalf("Validate = %q, want %d error(s) like %q", got, len(tt.want), tt.want)
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("error %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}

func TestConst(t *testing.T) {
	s := decode(t, `{"const": {"a": 1, "b": [true]}}`).(map[string]any)
	if got := Validate(s, decode(t, `{"b":[true],"a":1}`)); len(got) != 0 {
		t.Errorf("same value, other key order: %v", got)
	}
	if got := Validate(s, decode(t, `{"a":2,"b":[true]}`)); len(got) != 1 {
		t.Errorf("different value: %v", got)
	}
}

func TestCheck(t *testing.T) {
	s := decode(t, `{
	  "type": "object",
	  "oneOf": [],
	  "properties": {
	    "a": {"type": "string", "pattern": "("},
	    "b": {"type": "array", "items": {"format": "email"}},
	    "c": 3
	  }
	}`).(map[string]any)
	got := strings.Join(Check(s), "\n")
	for _, w := range []string{
		`#: keyword "oneOf" isn't supported`,
		"#/properties/a: bad pattern",
		`#/properties/b/items: keyword "format" isn't supported`,
		"#/properties/c: must be an object",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("Check missing %q in:\n%s", w, got)
		}
	}
}

func TestMaxErrors(t *testing.T) {
	s := decode(t, `{"type":"array","items":{"type":"string"}}`).(map[string]any)
	v := make([]any, 30)
	for i := range v {
		v[i] = float64(i)
	}
	got := Validate(s, v)
	if len(got) != MaxErrors+1 || !strings.Contains(got[MaxErrors], "10 more") {
		t.Errorf("got %d errors, last %q", len(got), got[len(got)-1])
	}
}

func TestCheckRejectsMalformedArguments(t *testing.T) {
	cases := map[string]string{
		"string minimum":      `{"type":"number","minimum":"5"}`,
		"bool maximum":        `{"type":"number","maximum":true}`,
		"negative maxLength":  `{"type":"string","maxLength":-1}`,
		"fractional minItems": `{"type":"array","minItems":1.5}`,
		"min above max":       `{"type":"integer","minimum":10,"maximum":3}`,
		"minLength above max": `{"type":"string","minLength":5,"maxLength":2}`,
		"unknown type":        `{"type":"text"}`,
		"type not a string":   `{"type":7}`,
		"empty type list":     `{"type":[]}`,
		"required not a list": `{"type":"object","required":"name"}`,
		"required non-string": `{"type":"object","required":[1]}`,
		"empty enum":          `{"enum":[]}`,
		"enum not a list":     `{"enum":"a"}`,
		"nested":              `{"type":"object","properties":{"n":{"type":"number","minimum":"0"}}}`,
	}
	for name, src := range cases {
		var s map[string]any
		if err := json.Unmarshal([]byte(src), &s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := Check(s); len(got) == 0 {
			t.Errorf("%s: Check accepted %s", name, src)
		}
	}
}

func TestCheckAcceptsWellFormedArguments(t *testing.T) {
	src := `{"type":["integer","null"],"minimum":-3.5,"maximum":3.5,
		"properties":{},"required":[],"enum":[1,null]}`
	var s map[string]any
	if err := json.Unmarshal([]byte(src), &s); err != nil {
		t.Fatal(err)
	}
	if got := Check(s); len(got) != 0 {
		t.Errorf("Check: %v", got)
	}
}
