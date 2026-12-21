package writepath

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Answers are JSON objects whose keys keep the order they were set in, so they are built as Obj
// values rather than maps. Compact writes one line (the form the submit helper reads), Indent2 the
// indented form a tool puts in its text content. Neither escapes <, > and &.

// KV is one key and value of an Obj.
type KV = struct {
	K string
	V any
}

// Obj is a JSON object that keeps its keys in insertion order.
type Obj []KV

// Set replaces the value of key k, or appends it when absent.
func (o *Obj) Set(k string, v any) {
	for i := range *o {
		if (*o)[i].K == k {
			(*o)[i].V = v
			return
		}
	}
	*o = append(*o, KV{k, v})
}

// Get returns the value of key k and whether it is present.
func (o Obj) Get(k string) (any, bool) {
	for _, kv := range o {
		if kv.K == k {
			return kv.V, true
		}
	}
	return nil, false
}

// Without returns a copy of o without key k.
func (o Obj) Without(k string) Obj {
	out := make(Obj, 0, len(o))
	for _, kv := range o {
		if kv.K != k {
			out = append(out, kv)
		}
	}
	return out
}

// MarshalJSON writes the object in its key order; a nil Obj is {}.
func (o Obj) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := marshal(kv.K)
		if err != nil {
			return nil, err
		}
		v, err := marshal(kv.V)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", kv.K, err)
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// marshal is json.Marshal without HTML escaping.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Compact is v as one line of JSON. A value encoding/json cannot write becomes a JSON string
// holding the error.
func Compact(v any) string {
	out, err := marshal(v)
	if err != nil {
		out, _ = marshal("unencodable value: " + err.Error())
	}
	return string(out)
}

// Indent2 is v as JSON indented by two spaces.
func Indent2(v any) string {
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(Compact(v)), "", "  "); err != nil {
		return Compact(v)
	}
	return b.String()
}

// Decode parses JSON into map[string]any, []any, json.Number, string, bool and nil.
func Decode(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after the JSON value")
	}
	return v, nil
}

// DecodeOrdered parses JSON like Decode, but objects become Obj in their source order.
func DecodeOrdered(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := decodeOrderedValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after the JSON value")
	}
	return v, nil
}

func decodeOrderedValue(d *json.Decoder) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	t, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch t {
	case '{':
		o := Obj{}
		for d.More() {
			kt, err := d.Token()
			if err != nil {
				return nil, err
			}
			k, _ := kt.(string)
			v, err := decodeOrderedValue(d)
			if err != nil {
				return nil, err
			}
			o.Set(k, v)
		}
		if _, err := d.Token(); err != nil {
			return nil, err
		}
		return o, nil
	case '[':
		l := []any{}
		for d.More() {
			v, err := decodeOrderedValue(d)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		if _, err := d.Token(); err != nil {
			return nil, err
		}
		return l, nil
	}
	return nil, fmt.Errorf("unexpected %v", t)
}
