package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/paurosello/kfactory/internal/policy"
	wp "github.com/paurosello/kfactory/internal/writepath"
)

// Tool arguments are checked leniently, because models send them in more than one form: a string
// that holds JSON for a field that is not a string is parsed first (models often send a list or
// an object as JSON text), and integers are also accepted as strings ("12") or numbers without a
// fraction (12.0). An argument the tool does not have is ignored.

type fieldKind int

const (
	kindStr fieldKind = iota
	kindPatch
	kindResolutions
	kindComments // a list of review comments, or null; optional
)

type field struct {
	name string
	kind fieldKind
}

type reviewComment struct {
	Path string
	Line int64
	Body string
}

type toolArgs struct {
	resolutions map[string]string
	patch       *policy.PatchEvidence
	strs        map[string]string
	comments    []reviewComment
}

// validate checks one tool's arguments. It returns the parsed arguments, or a message naming
// every problem ("" when there is none).
func validate(fields []field, data map[string]any) (toolArgs, string) {
	out := toolArgs{strs: map[string]string{}}
	var errs []string
	fail := func(loc, msg string) { errs = append(errs, loc+": "+msg) }
	for _, f := range fields {
		v, present := data[f.name]
		if !present {
			if f.kind == kindComments || f.kind == kindPatch {
				continue
			}
			fail(f.name, "required")
			continue
		}
		if text, ok := v.(string); ok && f.kind != kindStr {
			if parsed, err := wp.Decode([]byte(text)); err == nil {
				v = parsed
			}
		}
		switch f.kind {
		case kindStr:
			if s, isStr := v.(string); isStr {
				out.strs[f.name] = s
			} else {
				fail(f.name, "must be a string")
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
			files, ok := v.(map[string]any)
			if !ok || len(files) == 0 {
				return out, "resolutions requires a nonempty object mapping paths to text"
			}
			out.resolutions = map[string]string{}
			for path, file := range files {
				text, ok := file.(string)
				if !ok {
					return out, "each resolution must be text"
				}
				out.resolutions[path] = text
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
				obj, isObj := item.(map[string]any)
				if !isObj {
					fail(loc, "must be an object with path, line and body")
					continue
				}
				var c reviewComment
				bad := false
				for _, sub := range []string{"path", "line", "body"} {
					sv, has := obj[sub]
					if !has {
						fail(loc+"."+sub, "required")
						bad = true
						continue
					}
					if sub == "line" {
						n, ok := lineNumber(sv)
						if !ok {
							fail(loc+".line", "must be an integer")
							bad = true
						} else {
							c.Line = n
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

// Allow whole decimals without rounding fractional or oversized line numbers.
func lineNumber(v any) (int64, bool) {
	var s string
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	default:
		return 0, false
	}
	whole, frac, dot := strings.Cut(s, ".")
	if dot && (frac == "" || strings.Trim(frac, "0") != "") {
		return 0, false
	}
	n, err := strconv.ParseInt(whole, 10, 64)
	return n, err == nil
}
