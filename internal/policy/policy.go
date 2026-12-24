// Package policy holds the route rules and the Security patch check of kfactory.
//
// Pure functions. The caller supplies file metadata and reviewer evidence. No network or filesystem access is needed.
package policy

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The route classes, least strict first.
const (
	Low           = "low"
	SecurityPatch = "security-patch"
	Normal        = "normal"
	Sensitive     = "sensitive"
)

// Classes lists the route classes.
var Classes = []string{Low, SecurityPatch, Normal, Sensitive}

// Rank orders the classes; higher is stricter.
var Rank = map[string]int{Low: 0, SecurityPatch: 0, Normal: 1, Sensitive: 2}

// Statuses are the file statuses Classify takes.
var Statuses = []string{"added", "modified", "removed", "renamed"}

// AlwaysProtected is added to protected_paths whatever the policy file says.
const AlwaysProtected = ".kfactory/**"

// Error is a policy that cannot be loaded or an input the rules refuse. Its text is shown as it
// is (commit status descriptions, logs).
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

// Policy is .kfactory/policy.yaml with every default filled.
type Policy struct {
	ProtectedPaths      []string `json:"protected_paths"`
	SensitivePaths      []string `json:"sensitive_paths"`
	DependencyManifests []string `json:"dependency_manifests"`
	Low                 LowRule  `json:"low"`
}

// LowRule is what may take the low class.
type LowRule struct {
	MaxFiles        int      `json:"max_files"`
	MaxLines        int      `json:"max_lines"`
	Paths           []string `json:"paths"`
	BugfixNeedsTest bool     `json:"bugfix_needs_test"`
	// TestPaths are where the repository keeps its tests: a bug fix outside Paths may take the
	// low class only if it touches one of them (when BugfixNeedsTest is true).
	TestPaths []string `json:"test_paths"`
}

// Defaults returns the policy every key left out takes (the contract's example file).
func Defaults() Policy {
	return Policy{
		ProtectedPaths:      []string{AlwaysProtected},
		SensitivePaths:      []string{},
		DependencyManifests: []string{},
		Low: LowRule{MaxFiles: 5, MaxLines: 80, Paths: []string{"docs/**", "**/*.md", "tests/**"},
			BugfixNeedsTest: true, TestPaths: []string{"tests/**"}},
	}
}

var (
	topKeys  = []string{"protected_paths", "sensitive_paths", "dependency_manifests", "low"}
	listKeys = []string{"protected_paths", "sensitive_paths", "dependency_manifests"}
	lowKeys  = []string{"max_files", "max_lines", "paths", "bugfix_needs_test", "test_paths"}
)

// ParseFunc parses a document into map[string]any, []any, string, int, float64, bool or nil
// values; nil means an empty document.
type ParseFunc func(text string) (any, error)

// UnknownKeys gives the sorted names of the keys of m outside allowed.
func UnknownKeys(m map[string]any, allowed []string) []string {
	var out []string
	for k := range m {
		if !slices.Contains(allowed, k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Load parses .kfactory/policy.yaml with parse (the definition package hands in its YAML parser)
// and fills defaults. An empty document means every default. Unknown keys are refused so a typo
// cannot loosen the policy. ".kfactory/**" is always protected, whatever the file says.
func Load(text string, parse ParseFunc) (*Policy, error) {
	raw, err := parse(text)
	if err != nil {
		return nil, errf("policy: cannot be parsed: %s", err.Error())
	}
	return FromValue(raw)
}

// FromValue does what Load does after parsing, for a document already parsed (see ParseFunc)
// (nil means every default). Error messages start with "policy: ".
func FromValue(raw any) (*Policy, error) {
	if raw == nil {
		raw = map[string]any{}
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errf("policy: the top level must be a mapping")
	}
	if unknown := UnknownKeys(m, topKeys); len(unknown) > 0 {
		return nil, errf("policy: unknown key(s): %s", strings.Join(unknown, ", "))
	}
	def := Defaults()
	defLists := map[string][]string{
		"protected_paths": def.ProtectedPaths, "sensitive_paths": def.SensitivePaths,
		"dependency_manifests": def.DependencyManifests,
	}
	lists := map[string][]string{}
	for _, key := range listKeys {
		v, present := m[key]
		if !present {
			lists[key] = append([]string{}, defLists[key]...)
			continue
		}
		l, err := strList(v, key)
		if err != nil {
			return nil, err
		}
		lists[key] = l
	}
	out := &Policy{ProtectedPaths: lists["protected_paths"], SensitivePaths: lists["sensitive_paths"],
		DependencyManifests: lists["dependency_manifests"]}
	if !slices.Contains(out.ProtectedPaths, AlwaysProtected) {
		out.ProtectedPaths = append(out.ProtectedPaths, AlwaysProtected)
	}

	var lowRaw any = map[string]any{}
	if v, present := m["low"]; present {
		lowRaw = v
	}
	lm, ok := lowRaw.(map[string]any)
	if !ok {
		return nil, errf("policy: low must be a mapping")
	}
	if unknown := UnknownKeys(lm, lowKeys); len(unknown) > 0 {
		return nil, errf("policy: unknown key(s) in low: %s", strings.Join(unknown, ", "))
	}
	for _, key := range []string{"max_files", "max_lines"} {
		n := def.Low.MaxFiles
		if key == "max_lines" {
			n = def.Low.MaxLines
		}
		if v, present := lm[key]; present {
			// A float, even 3.0, is refused.
			i, ok := v.(int)
			if !ok || i < 0 {
				return nil, errf("policy: low.%s must be a non-negative integer", key)
			}
			n = i
		}
		if key == "max_files" {
			out.Low.MaxFiles = n
		} else {
			out.Low.MaxLines = n
		}
	}
	out.Low.Paths = append([]string{}, def.Low.Paths...)
	if v, present := lm["paths"]; present {
		l, err := strList(v, "low.paths")
		if err != nil {
			return nil, err
		}
		out.Low.Paths = l
	}
	out.Low.BugfixNeedsTest = def.Low.BugfixNeedsTest
	if v, present := lm["bugfix_needs_test"]; present {
		b, ok := v.(bool)
		if !ok {
			return nil, errf("policy: low.bugfix_needs_test must be true or false")
		}
		out.Low.BugfixNeedsTest = b
	}
	out.Low.TestPaths = append([]string{}, def.Low.TestPaths...)
	if v, present := lm["test_paths"]; present {
		l, err := strList(v, "low.test_paths")
		if err != nil {
			return nil, err
		}
		out.Low.TestPaths = l
	}
	if err := checkPatterns(out); err != nil {
		return nil, err
	}
	return out, nil
}

func strList(v any, name string) ([]string, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, errf("policy: %s must be a list of non-empty strings", name)
	}
	out := make([]string, 0, len(l))
	for _, x := range l {
		s, ok := x.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, errf("policy: %s must be a list of non-empty strings", name)
		}
		out = append(out, s)
	}
	return out, nil
}

// ---------------------------------------------------------------------------------------------
// Path globs
// ---------------------------------------------------------------------------------------------

// segmentRegex is the regex of one path segment: * and ? never cross a slash; [...] is a
// character class.
func segmentRegex(seg []rune) string {
	var out strings.Builder
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch c {
		case '*':
			for i+1 < len(seg) && seg[i+1] == '*' {
				i++
			}
			out.WriteString("[^/]*")
		case '?':
			out.WriteString("[^/]")
		case '[':
			from := i + 1
			if i+1 < len(seg) && (seg[i+1] == '!' || seg[i+1] == '^') {
				from = i + 2
			}
			j := -1
			for k := from; k < len(seg); k++ {
				if seg[k] == ']' {
					j = k
					break
				}
			}
			if j == -1 {
				out.WriteString(regexp.QuoteMeta(string(c)))
				continue
			}
			body := string(seg[i+1 : j])
			neg := strings.HasPrefix(body, "!") || strings.HasPrefix(body, "^")
			if neg {
				body = body[1:]
			}
			body = strings.ReplaceAll(body, `\`, `\\`)
			// A "[" inside a class is a plain character; RE2 would read "[:" as the start
			// of a POSIX class.
			body = strings.ReplaceAll(body, "[", `\[`)
			out.WriteString("[")
			if neg {
				out.WriteString("^/")
			}
			out.WriteString(body)
			out.WriteString("]")
			i = j
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	return out.String()
}

// globRegex translates a path glob. A segment that is exactly ** matches zero or more whole
// segments; dir/** matches everything below dir (not dir itself). Patterns are anchored at the
// repository root and case-sensitive.
func globRegex(pattern string) string {
	var segs []string
	for _, s := range strings.Split(strings.Trim(pattern, "/"), "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	var parts strings.Builder
	n := len(segs)
	for idx, seg := range segs {
		last := idx == n-1
		if seg == "**" {
			if last {
				if idx > 0 {
					parts.WriteString(".+")
				} else {
					parts.WriteString(".*")
				}
			} else {
				parts.WriteString("(?:[^/]+/)*")
			}
			continue
		}
		parts.WriteString(segmentRegex([]rune(seg)))
		if !last {
			parts.WriteString("/")
		}
	}
	return `^(?:` + parts.String() + `)\z`
}

var globCache sync.Map // pattern -> *regexp.Regexp, nil when it does not compile

// MatchPath reports whether filePath (repository-relative, forward slashes) matches pattern.
// A pattern whose character class does not compile matches
// nothing; Classify refuses a policy that holds one.
func MatchPath(pattern, filePath string) bool {
	v, ok := globCache.Load(pattern)
	if !ok {
		rx, err := regexp.Compile(globRegex(pattern))
		if err != nil {
			rx = nil
		}
		v, _ = globCache.LoadOrStore(pattern, rx)
	}
	rx := v.(*regexp.Regexp)
	if rx == nil {
		return false
	}
	return rx.MatchString(strings.TrimLeft(filePath, "/"))
}

func firstMatch(patterns []string, filePath string) string {
	for _, p := range patterns {
		if MatchPath(p, filePath) {
			return p
		}
	}
	return ""
}

// ---------------------------------------------------------------------------------------------
// Classify
// ---------------------------------------------------------------------------------------------

// File is one file of a diff. PreviousPath is set for a renamed file ("" when absent).
type File struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	PreviousPath string `json:"previous_path,omitempty"`
	// Patch is the file's unified diff when known; its added lines are checked for suppressions.
	Patch string `json:"-"`
}

// Classification is the rule floor of a diff.
type Classification struct {
	Floor                  string   `json:"floor"`
	Reasons                []string `json:"reasons"`
	SecurityPatchCandidate bool     `json:"security_patch_candidate"`
}

// checkPatterns refuses a policy with a glob that does not compile, when it is loaded and again
// before a classification, rather than letting the pattern match nothing.
func checkPatterns(p *Policy) error {
	for _, list := range [][]string{p.ProtectedPaths, p.SensitivePaths, p.DependencyManifests, p.Low.Paths, p.Low.TestPaths} {
		for _, pat := range list {
			if _, err := regexp.Compile(globRegex(pat)); err != nil {
				return errf("policy: pattern %s is not a valid glob", strconv.Quote(pat))
			}
		}
	}
	return nil
}

func checkFiles(files []File) error {
	for _, f := range files {
		if f.Path == "" {
			return errf("each file needs a non-empty path")
		}
		if !slices.Contains(Statuses, f.Status) {
			return errf("file %s: status must be one of %s", f.Path, strings.Join(Statuses, ", "))
		}
		if f.Additions < 0 {
			return errf("file %s: additions must be a non-negative integer", f.Path)
		}
		if f.Deletions < 0 {
			return errf("file %s: deletions must be a non-negative integer", f.Path)
		}
	}
	return nil
}

// pathsOf: a renamed file counts under its old and its new path.
func pathsOf(f File) []string {
	out := []string{f.Path}
	if f.PreviousPath != "" && f.PreviousPath != f.Path {
		out = append(out, f.PreviousPath)
	}
	return out
}

// goModPair is the candidate reason when the changed manifests are exactly a go.mod and the
// go.sum next to it, both modified; "" otherwise.
func goModPair(files []File, idx []int) string {
	if len(idx) != 2 {
		return ""
	}
	a, b := files[idx[0]], files[idx[1]]
	if path.Base(a.Path) == "go.sum" {
		a, b = b, a
	}
	if path.Base(a.Path) != "go.mod" || b.Path != path.Join(path.Dir(a.Path), "go.sum") ||
		a.Status != "modified" || b.Status != "modified" {
		return ""
	}
	return fmt.Sprintf("only the dependency manifests %s and %s changed: security patch candidate", a.Path, b.Path)
}

// suppressionRE matches a comment that silences a linter or security scanner finding.
var suppressionRE = regexp.MustCompile(`(?i)\bnosec\b|\bnolint\b|\bnosemgrep\b|\bnosonar\b|\bnoqa\b|` +
	`eslint-disable|@SuppressWarnings|\b(?:tfsec|trivy|kics|checkov):(?:ignore|skip)|gitleaks:allow|pragma: allowlist secret`)

// Suppressions lists the added lines that silence a finding: such a change is never low.
func Suppressions(files []File) []string {
	var out []string
	for _, f := range files {
		for line := range strings.SplitSeq(f.Patch, "\n") {
			if strings.HasPrefix(line, "+") {
				if m := suppressionRE.FindString(line); m != "" {
					out = append(out, fmt.Sprintf("%s adds the suppression %s: not low", f.Path, strconv.Quote(m)))
				}
			}
		}
	}
	return out
}

// maxPatches is how many bytes of patches the router is given per head.
const maxPatches = 64 << 10

var hunkStartRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+\d+(?:,\d+)? @@`)

// Patches gives the patch of each file, "" for one that is missing or no longer fits in
// maxPatches, and whether together they show the whole change. GitHub sends no patch for a binary
// file, a large diff or a plain rename, and may cut one short.
func Patches(files []File) (patches []string, complete bool) {
	patches, complete = make([]string, len(files)), true
	remaining := maxPatches
	for i, f := range files {
		if len(f.Patch) > remaining || !hunkStartRE.MatchString(f.Patch) {
			complete = false
			continue
		}
		remaining -= len(f.Patch)
		patches[i] = f.Patch
		adds, dels := 0, 0
		for line := range strings.SplitSeq(f.Patch, "\n") {
			if strings.HasPrefix(line, "+") {
				adds++
			}
			if strings.HasPrefix(line, "-") {
				dels++
			}
		}
		if adds+dels == 0 || adds != f.Additions || dels != f.Deletions {
			complete = false
		}
	}
	return patches, complete
}

// Incomplete is the floor of a diff whose patches are not complete: at least normal, and never a
// security patch candidate. The merge step also leaves such a diff to a person.
func (c Classification) Incomplete() Classification {
	if Rank[c.Floor] < Rank[Normal] {
		c.Floor = Normal
		c.SecurityPatchCandidate = false
		c.Reasons = append(c.Reasons, "incomplete patch evidence requires human review")
	}
	return c
}

// RouterFloor leaves the meaning of a small diff to the router. A comment
// and a bug fix in the same source file need different evidence. Keep hard
// path, manifest and size constraints even when a model is present.
func RouterFloor(p *Policy, files []File) (Classification, error) {
	rules := *p
	rules.Low.BugfixNeedsTest = false
	c, err := Classify(&rules, files)
	if err != nil || c.Floor != Low {
		return c, err
	}
	c.SecurityPatchCandidate = true
	for _, f := range files {
		if f.Status != "modified" {
			c.SecurityPatchCandidate = false
			break
		}
	}
	return c, nil
}

// Classify gives the least strict class the rules allow for a diff, the reasons,
// and whether it is a security patch candidate.
func Classify(p *Policy, files []File) (Classification, error) {
	if err := checkFiles(files); err != nil {
		return Classification{}, err
	}
	if err := checkPatterns(p); err != nil {
		return Classification{}, err
	}
	reasons := []string{}
	type pathOf struct {
		path string
		idx  int
	}
	var all []pathOf
	nLines := 0
	for i, f := range files {
		for _, q := range pathsOf(f) {
			all = append(all, pathOf{q, i})
		}
		nLines += f.Additions + f.Deletions
	}
	nFiles := len(files)

	result := func(floor string, candidate bool) (Classification, error) {
		return Classification{Floor: floor, Reasons: reasons, SecurityPatchCandidate: candidate}, nil
	}

	if len(files) == 0 {
		reasons = append(reasons, "the diff changes no files; an empty diff is not low")
		return result(Normal, false)
	}

	// 1. protected or sensitive paths
	var hits []string
	for _, q := range all {
		if rule := firstMatch(p.ProtectedPaths, q.path); rule != "" {
			hits = append(hits, fmt.Sprintf("%s matches protected path %s", q.path, rule))
		}
		if rule := firstMatch(p.SensitivePaths, q.path); rule != "" {
			hits = append(hits, fmt.Sprintf("%s matches sensitive path %s", q.path, rule))
		}
	}
	if len(hits) > 0 {
		reasons = append(reasons, hits...)
		return result(Sensitive, false)
	}

	// 2. dependency manifests
	var manifests, others []string
	var manifestIdx []int
	for i, f := range files {
		isManifest := false
		for _, q := range pathsOf(f) {
			if firstMatch(p.DependencyManifests, q) != "" {
				isManifest = true
				break
			}
		}
		if isManifest {
			manifests = append(manifests, f.Path)
			manifestIdx = append(manifestIdx, i)
		} else {
			others = append(others, f.Path)
		}
	}
	if len(manifests) > 0 {
		names := strings.Join(manifests, ", ")
		if len(others) > 0 {
			reasons = append(reasons, fmt.Sprintf("dependency manifest %s changed together with other files (%s)",
				names, strings.Join(others, ", ")))
			return result(Sensitive, false)
		}
		if pair := goModPair(files, manifestIdx); pair != "" {
			reasons = append(reasons, pair)
			return result(SecurityPatch, true)
		}
		if len(manifests) != 1 {
			reasons = append(reasons, fmt.Sprintf("more than one dependency manifest changed (%s)", names))
			return result(Sensitive, false)
		}
		f := files[manifestIdx[0]]
		if f.Status != "modified" {
			reasons = append(reasons, fmt.Sprintf("dependency manifest %s was %s, not modified", f.Path, f.Status))
			return result(Sensitive, false)
		}
		reasons = append(reasons, fmt.Sprintf("only the dependency manifest %s changed: security patch candidate", f.Path))
		return result(SecurityPatch, true)
	}

	// 3. low
	low := p.Low
	within := true
	if hits := Suppressions(files); len(hits) > 0 {
		within = false
		reasons = append(reasons, hits...)
	}
	if nFiles > low.MaxFiles {
		within = false
		reasons = append(reasons, fmt.Sprintf("%d files changed, more than low.max_files %d", nFiles, low.MaxFiles))
	}
	if nLines > low.MaxLines {
		within = false
		reasons = append(reasons, fmt.Sprintf("%d lines changed, more than low.max_lines %d", nLines, low.MaxLines))
	}
	if within {
		var outside []string
		for _, q := range all {
			if firstMatch(low.Paths, q.path) == "" {
				outside = append(outside, q.path)
			}
		}
		if len(outside) == 0 {
			reasons = append(reasons, fmt.Sprintf("every path matches low.paths and the diff is within the limits (%d files, %d lines)", nFiles, nLines))
			return result(Low, false)
		}
		if !low.BugfixNeedsTest {
			reasons = append(reasons, fmt.Sprintf("the diff is within the limits (%d files, %d lines)", nFiles, nLines))
			return result(Low, false)
		}
		for _, q := range all {
			if rule := firstMatch(low.TestPaths, q.path); rule != "" {
				reasons = append(reasons, fmt.Sprintf("the diff is within the limits (%d files, %d lines) and touches %s", nFiles, nLines, rule))
				return result(Low, false)
			}
		}
		tests := strings.Join(low.TestPaths, ", ")
		if tests == "" {
			tests = "low.test_paths (empty)"
		}
		reasons = append(reasons, fmt.Sprintf("%s outside low.paths and the diff touches no %s", strings.Join(outside, ", "), tests))
	}

	// 4. everything else
	reasons = append(reasons, "not low: normal")
	return result(Normal, false)
}

// ---------------------------------------------------------------------------------------------
// AcceptRoute
// ---------------------------------------------------------------------------------------------

// Route is the router's proposal as accepted or corrected by the rules.
type Route struct {
	Class    string `json:"class"`
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason"`
}

// AcceptRoute lets the router only tighten. A proposal less strict than the floor is not
// accepted; the result then carries the floor. "security-patch" is accepted only when the floor
// is a security patch candidate. Only an eligible low floor may move to security-patch.
func AcceptRoute(floor Classification, proposed string) (Route, error) {
	floorClass := floor.Floor
	if !slices.Contains(Classes, floorClass) {
		return Route{}, errf("floor has no valid class: %s", strconv.Quote(floorClass))
	}
	candidate := floor.SecurityPatchCandidate

	refusal := ""
	switch {
	case !slices.Contains(Classes, proposed):
		refusal = fmt.Sprintf("unknown class %s; the floor %s stands", strconv.Quote(proposed), floorClass)
	case proposed == SecurityPatch && !candidate:
		refusal = fmt.Sprintf("security-patch needs a security patch candidate; the floor %s stands", floorClass)
	case Rank[proposed] < Rank[floorClass]:
		refusal = fmt.Sprintf("%s is less strict than the floor %s", proposed, floorClass)
	case Rank[proposed] == Rank[floorClass] && proposed != floorClass && proposed != SecurityPatch:
		refusal = fmt.Sprintf("%s is not stricter than the floor %s", proposed, floorClass)
	}
	class := proposed
	if refusal != "" {
		class = floorClass
	}
	if refusal != "" {
		return Route{Class: class, Accepted: false, Reason: refusal}, nil
	}
	var reason string
	if proposed == SecurityPatch && floorClass == Low {
		reason = "router identified a security patch candidate"
	} else if proposed == floorClass {
		reason = fmt.Sprintf("class %s equals the floor", class)
	} else {
		reason = fmt.Sprintf("class %s is stricter than the floor %s", class, floorClass)
	}
	return Route{Class: class, Accepted: true, Reason: reason}, nil
}

// InputFields returns accepted keys for policy and policy.low.
func InputFields() ([]string, []string) {
	return append([]string(nil), topKeys...), append([]string(nil), lowKeys...)
}

// Protects says whether protected_paths covers the path.
func (p *Policy) Protects(path string) bool { return firstMatch(p.ProtectedPaths, path) != "" }
