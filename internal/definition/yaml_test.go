package definition

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseYAMLTypes(t *testing.T) {
	v, err := ParseYAML("s: text\nq: '010'\ni: 10\nf: 1.5\nb: true\nn: null\non: yes\nl: [1, a]\nm: {k: v}\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"s": "text", "q": "010", "i": 10, "f": 1.5, "b": true, "n": nil, "on": "yes",
		"l": []any{1, "a"}, "m": map[string]any{"k": "v"}}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("%#v", v)
	}
	if v, err := ParseYAML(""); v != nil || err != nil {
		t.Errorf("empty document: %v %v", v, err)
	}
	if v, err := ParseYAML("a: &x {k: 1}\nb: *x\n"); err != nil || !reflect.DeepEqual(v.(map[string]any)["b"], map[string]any{"k": 1}) {
		t.Errorf("alias: %v %v", v, err)
	}
}

func TestParseYAMLErrors(t *testing.T) {
	for text, want := range map[string]string{
		"a: 1\na: 2\n":                "already defined",
		"1: x\n":                      "mapping key 1 is not a string",
		"{[a]: x}\n":                  "invalid map key",
		"a: [1\n":                     "",
		"a: 1\n---\nb: 2\n":           "found another document",
		"d: !!timestamp 2001-12-14\n": "is not a string, number",
	} {
		v, err := ParseYAML(text)
		if err == nil {
			t.Errorf("%q: no error, %#v", text, v)
			continue
		}
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%q: %q, want one line with %q", text, err, want)
		}
	}
}

func TestParseJSON(t *testing.T) {
	v, err := ParseJSON(`{"i": 3, "f": 3.0, "e": 1e2, "l": [null, true, "s"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"i": 3, "f": 3.0, "e": 100.0, "l": []any{nil, true, "s"}}; !reflect.DeepEqual(v, want) {
		t.Fatalf("%#v", v)
	}
	for _, text := range []string{"{", "{} {}", "[1,]"} {
		if _, err := ParseJSON(text); err == nil {
			t.Errorf("%q: no error", text)
		}
	}
}
