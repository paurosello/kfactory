package definition

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// ParseYAML parses one YAML document into plain Go values: map[string]any, []any, string, int,
// float64, bool and nil. An empty document gives nil. A mapping key that is not a string, a key
// given twice, a value of any other type (a timestamp, an integer beyond int) and a stream of more
// than one document are errors. The error is one line.
func ParseYAML(text string) (any, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var v any
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, nil
		}
		return nil, yamlError(err)
	}
	var next yaml.Node
	if err := dec.Decode(&next); err != io.EOF {
		if err == nil {
			return nil, errors.New("expected a single document but found another document")
		}
		return nil, yamlError(err)
	}
	return plain(v)
}

func yamlError(err error) error {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	return errors.New(strings.Join(strings.Fields(msg), " "))
}

// plain checks the decoded value holds only the types the rules read, and gives every mapping
// as map[string]any.
func plain(v any) (any, error) {
	switch x := v.(type) {
	case nil, bool, int, float64, string:
		return x, nil
	case []any:
		for i, e := range x {
			p, err := plain(e)
			if err != nil {
				return nil, err
			}
			x[i] = p
		}
		return x, nil
	case map[string]any:
		for k, e := range x {
			p, err := plain(e)
			if err != nil {
				return nil, err
			}
			x[k] = p
		}
		return x, nil
	case map[any]any:
		for k := range x {
			if _, ok := k.(string); !ok {
				return nil, fmt.Errorf("mapping key %v is not a string", k)
			}
		}
		out := make(map[string]any, len(x))
		for k, e := range x {
			p, err := plain(e)
			if err != nil {
				return nil, err
			}
			out[k.(string)] = p
		}
		return out, nil
	}
	return nil, fmt.Errorf("value %v (%T) is not a string, number, boolean, null, list or mapping", v, v)
}

// ParseJSON parses one JSON value into the same Go values as ParseYAML: a number without a
// fraction or exponent is an int, any other number a float64. Trailing data is an error.
func ParseJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON value")
	}
	return numbers(v)
}

func numbers(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		if !strings.ContainsAny(string(x), ".eE") {
			if n, err := x.Int64(); err == nil && int64(int(n)) == n {
				return int(n), nil
			}
		}
		return x.Float64()
	case []any:
		for i, e := range x {
			n, err := numbers(e)
			if err != nil {
				return nil, err
			}
			x[i] = n
		}
	case map[string]any:
		for k, e := range x {
			n, err := numbers(e)
			if err != nil {
				return nil, err
			}
			x[k] = n
		}
	}
	return v, nil
}

// dumpJSON writes v as compact JSON without escaping <, > and &, so prompts stay readable.
func dumpJSON(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}
