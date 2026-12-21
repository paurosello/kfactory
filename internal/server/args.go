package server

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/paurosello/kfactory/internal/policy"
	wp "github.com/paurosello/kfactory/internal/writepath"
)

// Tool arguments are checked leniently, because models send them in more than one form: a string
// that holds JSON for a field that is not a string is parsed first (models often send a list or
// an object as JSON text), and booleans and integers are also accepted as strings ("true",
// "yes", "12") or numbers (1, 0, 12.0).

type fieldKind int

const (
	kindStr fieldKind = iota
	kindBool
	kindPatch
	kindResolutions
	kindComments // a list of review comments, or null; optional
)

type field struct {
	name string
	kind fieldKind
}

// reviewComment is a validated review comment. LineText holds the line as text, so that an
// integer too large for an int64 (such a line is never in a diff) is still reported as sent.
type reviewComment struct {
	Path     string
	Line     int64
	LineText string
	Body     string
}

type toolArgs struct {
	resolutions map[string]string
	patch       *policy.PatchEvidence
	strs        map[string]string
	bools       map[string]bool
	comments    []reviewComment
}

// validate checks one tool's arguments. It returns the parsed arguments, or a message naming
// every problem ("" when there is none).
func validate(fields []field, raw wp.Obj) (toolArgs, string) {
	data := append(wp.Obj{}, raw...)
	for i, kv := range data {
		for _, f := range fields {
			if f.name != kv.K || f.kind == kindStr {
				continue
			}
			s, isStr := kv.V.(string)
			if !isStr {
				continue
			}
			parsed, err := wp.DecodeOrdered([]byte(s))
			if err != nil {
				continue
			}
			switch parsed.(type) {
			case string, json.Number, bool: // a scalar is left to the field's own parsing
				continue
			}
			data[i].V = parsed
		}
	}
	out := toolArgs{strs: map[string]string{}, bools: map[string]bool{}}
	var errs []string
	fail := func(loc, msg string) { errs = append(errs, loc+": "+msg) }
	for _, f := range fields {
		v, present := data.Get(f.name)
		if !present {
			if f.kind == kindComments || f.kind == kindPatch {
				continue
			}
			fail(f.name, "required")
			continue
		}
		switch f.kind {
		case kindStr:
			if s, isStr := v.(string); isStr {
				out.strs[f.name] = s
			} else {
				fail(f.name, "must be a string")
			}
		case kindBool:
			if b, ok := laxBool(v); ok {
				out.bools[f.name] = b
			} else {
				fail(f.name, "must be a boolean")
			}
		case kindPatch:
			if v == nil {
				continue
			}
			var e policy.PatchEvidence
			dec := json.NewDecoder(strings.NewReader(wp.Compact(v)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&e); err != nil {
				return out, "verified_patch requires an object with advisory, sources, affected and fix"
			}
			if err := e.Validate(); err != nil {
				return out, "verified_patch: " + err.Error()
			}
			out.patch = &e
		case kindResolutions:
			files, ok := v.(wp.Obj)
			if !ok || len(files) == 0 {
				return out, "resolutions requires a nonempty object mapping paths to text"
			}
			out.resolutions = map[string]string{}
			for _, file := range files {
				text, ok := file.V.(string)
				if !ok {
					return out, "each resolution must be text"
				}
				out.resolutions[file.K] = text
			}
		case kindComments:
			if v == nil {
				continue
			}
			list, isList := v.([]any)
			if !isList {
				fail(f.name, "must be a list of comments")
				continue
			}
			out.comments = []reviewComment{}
			for i, item := range list {
				loc := fmt.Sprintf("%s[%d]", f.name, i)
				obj, isObj := item.(wp.Obj)
				if !isObj {
					fail(loc, "must be an object with path, line and body")
					continue
				}
				var c reviewComment
				bad := false
				for _, sub := range []string{"path", "line", "body"} {
					sv, has := obj.Get(sub)
					if !has {
						fail(loc+"."+sub, "required")
						bad = true
						continue
					}
					if sub == "line" {
						n, text, ok := laxInt(sv)
						if !ok {
							fail(loc+".line", "must be an integer")
							bad = true
						} else {
							c.Line, c.LineText = n, text
						}
						continue
					}
					s, isStr := sv.(string)
					if !isStr {
						fail(loc+"."+sub, "must be a string")
						bad = true
						continue
					}
					if sub == "path" {
						c.Path = s
					} else {
						c.Body = s
					}
				}
				if !bad {
					out.comments = append(out.comments, c)
				}
			}
		}
	}
	if len(errs) == 0 {
		return out, ""
	}
	return out, "invalid arguments: " + strings.Join(errs, "; ")
}

// laxBool accepts a boolean, the strings 0/1, true/false, t/f, yes/no, y/n, on/off (any case),
// and the numbers 0 and 1.
func laxBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(x) {
		case "0", "off", "f", "false", "n", "no":
			return false, true
		case "1", "on", "t", "true", "y", "yes":
			return true, true
		}
	case json.Number:
		if f, err := x.Float64(); err == nil {
			if f == 0 {
				return false, true
			}
			if f == 1 {
				return true, true
			}
		}
	}
	return false, false
}

var intStringRE = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*(\.0+)?$`)

// laxInt accepts an integer of any size, a bool, a number without a fraction that fits 64 bits,
// or a string holding an integer. It returns the value (capped at MaxInt64) and its text.
func laxInt(v any) (int64, string, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, "1", true
		}
		return 0, "0", true
	case json.Number:
		if !strings.ContainsAny(x.String(), ".eE") {
			return bigInt(x.String())
		}
		f, err := x.Float64()
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || f != math.Trunc(f) ||
			f >= 9223372036854775807 || f < -9223372036854775808 {
			return 0, "", false
		}
		n := int64(f)
		return n, strconv.FormatInt(n, 10), true
	case string:
		s := strings.TrimSpace(x)
		if intStringRE.MatchString(s) {
			s = strings.ReplaceAll(s, "_", "")
			if i := strings.IndexByte(s, '.'); i >= 0 {
				s = s[:i]
			}
			return bigInt(s)
		}
	}
	return 0, "", false
}

func bigInt(s string) (int64, string, bool) {
	n := new(big.Int)
	if _, ok := n.SetString(strings.TrimPrefix(s, "+"), 10); !ok {
		return 0, "", false
	}
	if n.IsInt64() {
		return n.Int64(), n.String(), true
	}
	return math.MaxInt64, n.String(), true
}
