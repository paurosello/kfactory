// Package definition reads the factory's definition: what it does for one repository, from YAML
// files.
//
// Pure: no network and no file access of its own. The caller passes a ReadFunc, which gives a
// file's text or reports it absent, so the same code reads the default branch through GitHub's
// API (the controller) or a folder on disk (the validate command). A repository's definition is
// only what its own files say: there is no definition built into the binary to fall back to.
//
// The files (docs/CONTRACT.md section 13), each complete on its own:
//
//	.kfactory/factory.yaml        version, labels, checks, limits, stages, tooling, features, startApproval
//	.kfactory/policy.yaml         the route policy (optional; policy.Load fills defaults)
//	.kfactory/issue-spec.md       what an issue must and must not contain (optional Markdown)
//	.kfactory/roles/<role>.yaml   one file for each role a stage names
//
// The starter definition (starter/, embedded) is the set of files kfactory init copies into a
// repository once; StarterFiles gives them. After that the repository owns them, and nothing
// here reads the starter at run time.
//
// Every validation error is an *Error with one line naming the file and the key, because the
// controller shows it as a commit status description and in its log.
//
// What the tests cover (definition_test.go): the starter files and the demo repository's files
// load and give the golden JSON (internal/testdata/golden), the JSON round trip, and a failing
// case for each rule.
package definition

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paurosello/kfactory/internal/policy"
)

// RoleKinds are the kinds a role may have.
var RoleKinds = []string{"gate", "author", "router", "reviewer"}

// Path is the folder of the definition in a repository.
const Path = ".kfactory"

// Version is shared by repository files and expanded definitions.
const Version = 1

// SourceRepository is the only source kind: a definition is read from a repository's files.
const SourceRepository = "repository"

var (
	stageNames     = []string{"gate", "author", "route", "checks", "review", "decide"}
	requiredStages = []string{"author", "checks", "decide"}
	bareStages     = []string{"checks", "decide"} // these name no role
	stageKind      = map[string]string{"gate": "gate", "author": "author", "route": "router", "review": "reviewer"}
	models         = []string{"default", "security"}
	// The name goes into the Agent label kfactory.dev/role, and a label value must end in a
	// letter or digit, so a trailing dash is refused here rather than by Kubernetes.
	roleNameRE = regexp.MustCompile(`^[a-z](?:[a-z0-9-]{0,18}[a-z0-9])?$`)
	// A reviewer's status context is kfactory/<role>; these contexts are the factory's own.
	reservedReviewers = []string{"route", "decision", "definition"}
	// The caller fills source.sha with the commit it read. Only a loose shape is checked.
	shaRE       = regexp.MustCompile(`^[0-9A-Za-z._-]{1,64}$`)
	sourceKinds = []string{SourceRepository}

	factoryKeys = []string{"version", "labels", "checks", "limits", "stages", "tooling", "features", "startApproval"}
	labelKeys   = []string{"trigger", "needsInfo", "ready", "needsHuman"}
	checkKeys   = []string{"required"}
	limitKeys   = []string{"rounds", "checksTimeoutSeconds", "replyWaitSeconds"}
	roleKeys    = []string{"kind", "description", "model", "security", "prompt"}
	topKeys     = []string{"version", "source", "labels", "checks", "limits", "stages", "roles", "policy", "tooling", "issueSpec", "features", "startApproval"}
	// These are optional in definition.json: a definition without one leaves the key out.
	optionalTopKeys = []string{"tooling", "issueSpec", "features", "startApproval"}
	toolingKeys     = []string{"images"}
	featureKeys     = []string{"parallel"}
	// ToolingHarnesses are the kagent runtimes a tooling image can be built on.
	ToolingHarnesses = []string{"claude", "codex", "kagent"}
	// A tooling image is pinned by digest: kagent accepts only that for a Harness's workload.image.
	// A registry host with an optional port, one or more path components, and the digest; a tag
	// (a ':' after the host) is refused, even beside the digest.
	toolingImageRE = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$`)
)

const (
	maxReviewers         = 6
	maxPromptBytes       = 32 * 1024
	maxName              = 50
	MaxRequiredChecks    = 10
	minRounds            = 1
	maxRounds            = 10
	minChecksTimeout     = 60
	maxChecksTimeout     = 86400
	defaultRounds        = 3
	defaultChecksTimeout = 1800
	maxReplyWait         = 3600
	defaultReplyWait     = 60
	minParallel          = 1
	maxParallel          = 5
	// MaxIssueSpecBytes is the size limit of the issue spec.
	MaxIssueSpecBytes = 16 * 1024
)

// IssueSpecPath is the optional issue spec, plain Markdown.
const IssueSpecPath = Path + "/issue-spec.md"

var defaultLabels = map[string]string{"trigger": "kfactory", "needsInfo": "kfactory:needs-info",
	"ready": "kfactory:ready", "needsHuman": "kfactory:needs-human"}

var defaultRequired = []string{"ci", "security-scan"}

// Definition is what the factory does for one repository. Every default is filled.
type Definition struct {
	Version int             `json:"version"`
	Source  Source          `json:"source"`
	Labels  Labels          `json:"labels"`
	Checks  Checks          `json:"checks"`
	Limits  Limits          `json:"limits"`
	Stages  Stages          `json:"stages"`
	Roles   map[string]Role `json:"roles"`
	Policy  policy.Policy   `json:"policy"`
	// Tooling is the project's tooling images, nil when factory.yaml has no tooling.
	Tooling *Tooling `json:"tooling,omitempty"`
	// IssueSpec is the text of .kfactory/issue-spec.md, "" when the repository has none: what an
	// issue must and must not contain. The gate applies it.
	IssueSpec string `json:"issueSpec,omitempty"`
	// Features asks for feature branches, nil when factory.yaml has no features. The install must
	// allow them too (features.enabled).
	Features *Features `json:"features,omitempty"`
	// StartApproval says whose trigger label starts the factory: "" for anyone's, or StartByCodeOwners.
	StartApproval string `json:"startApproval,omitempty"`
}

// StartByCodeOwners is the StartApproval that asks for the label of a user named in CODEOWNERS.
const StartByCodeOwners = "codeowners"

// Features is how the sub-issues of a labelled parent are built, each merged into the parent's
// branch.
type Features struct {
	Parallel int `json:"parallel"` // sub-issues being built at once
}

// Source says where the definition came from. Sha is set by the caller ("" is JSON null).
type Source struct {
	Kind string `json:"kind"`
	Sha  string `json:"sha"`
}

// MarshalJSON writes an empty Sha as null.
func (s Source) MarshalJSON() ([]byte, error) {
	var sha any
	if s.Sha != "" {
		sha = s.Sha
	}
	return json.Marshal(map[string]any{"kind": s.Kind, "sha": sha})
}

// Labels are the label names the factory uses.
type Labels struct {
	Trigger    string `json:"trigger"`
	NeedsInfo  string `json:"needsInfo"`
	Ready      string `json:"ready"`
	NeedsHuman string `json:"needsHuman"`
}

// Checks are the status contexts the factory waits for.
type Checks struct {
	Required []string `json:"required"`
}

// Tooling is what the project's agents need in their sandbox besides the runtime: for each kagent
// runtime (claude, codex, kagent), an image built from that runtime's image with the project's
// tools added, pinned by digest. A step whose Harness runs a runtime with no image here keeps the
// install's Harness as it is.
type Tooling struct {
	Images map[string]string `json:"images"`
}

// Limits are the round, checks and reply-wait limits.
type Limits struct {
	Rounds               int `json:"rounds"`
	ChecksTimeoutSeconds int `json:"checksTimeoutSeconds"`
	ReplyWaitSeconds     int `json:"replyWaitSeconds"`
}

// Stages names the role of each stage. Gate and Route are "" when the stage is left out (JSON
// null); Review may be empty.
type Stages struct {
	Gate   string   `json:"gate"`
	Author string   `json:"author"`
	Route  string   `json:"route"`
	Review []string `json:"review"`
}

// MarshalJSON writes an absent gate or route as null and an empty review as [].
func (s Stages) MarshalJSON() ([]byte, error) {
	null := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	review := s.Review
	if review == nil {
		review = []string{}
	}
	return json.Marshal(map[string]any{"gate": null(s.Gate), "author": s.Author, "route": null(s.Route),
		"review": review})
}

// Role is one role file.
type Role struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Model       string `json:"model"`
	Security    bool   `json:"security"`
	Prompt      string `json:"prompt"`
}

// StageRole is a role named by a stage.
type StageRole struct {
	Stage string
	Role  string
}

// NamedRoles gives every role the stages name, in stage order (gate, author, route, then the
// reviewers in their order).
func (s Stages) NamedRoles() []StageRole {
	var out []StageRole
	for _, sr := range []StageRole{{"gate", s.Gate}, {"author", s.Author}, {"route", s.Route}} {
		if sr.Role != "" {
			out = append(out, sr)
		}
	}
	for _, r := range s.Review {
		out = append(out, StageRole{"review", r})
	}
	return out
}

// Error is an invalid definition. Its text names the file and the key.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(file, format string, args ...any) error {
	return &Error{Msg: file + ": " + fmt.Sprintf(format, args...)}
}

// ReadFunc gives the text of a file, or found false when it is absent. An error it returns is
// passed back unchanged by Load.
type ReadFunc func(path string) (text string, found bool, err error)

// ---------------------------------------------------------------------------------------------
// Small checks
// ---------------------------------------------------------------------------------------------

func yamlDoc(text, file string) (any, error) {
	v, err := ParseYAML(text)
	if err != nil {
		return nil, errf(file, "not valid YAML: %s", err.Error())
	}
	if v == nil {
		return map[string]any{}, nil
	}
	return v, nil
}

func mapping(v any, file, key string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errf(file, "%s must be a mapping", key)
	}
	return m, nil
}

// keys refuses unknown keys, so a typo cannot silently fall back to a default.
func keys(m map[string]any, allowed []string, file, where string) error {
	if unknown := policy.UnknownKeys(m, allowed); len(unknown) > 0 {
		return errf(file, "unknown key(s) %s: %s", where, strings.Join(unknown, ", "))
	}
	return nil
}

func get(m map[string]any, key string, def any) any {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

// ValidCheckName applies the same status context rules as checks.required.
func ValidCheckName(v any) bool {
	_, err := name(v, "factory.yaml", "checks.required")
	return err == nil
}

// name checks a label or status context name.
func name(v any, file, key string) (string, error) {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", errf(file, "%s must be a non-empty string", key)
	}
	if strings.ContainsAny(s, "\n\r") {
		return "", errf(file, "%s must not contain a newline", key)
	}
	if n := utf8.RuneCountInString(s); n > maxName {
		return "", errf(file, "%s is %d characters; at most %d", key, n, maxName)
	}
	return s, nil
}

func intRange(v any, lo, hi int, file, key string) (int, error) {
	n, ok := v.(int)
	if !ok || n < lo || n > hi {
		return 0, errf(file, "%s must be an integer from %d to %d", key, lo, hi)
	}
	return n, nil
}

// oneOf reports whether v is a string equal to one of names.
func oneOf(v any, names []string) bool {
	s, ok := v.(string)
	return ok && slices.Contains(names, s)
}

// show quotes a string value for an error message and writes any other value as it is.
func show(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case nil:
		return "null"
	}
	return fmt.Sprint(v)
}

// ValidRoleName reports whether name can identify a role in a definition.
func ValidRoleName(name string) bool { return roleNameRE.MatchString(name) }

func roleName(v any, file, key string) (string, error) {
	s, ok := v.(string)
	if !ok || !ValidRoleName(s) {
		return "", errf(file, "%s: %s is not a role name (a lowercase letter, then up to 19 lowercase "+
			"letters, digits or dashes, not ending in a dash)", key, show(v))
	}
	return s, nil
}

// ---------------------------------------------------------------------------------------------
// factory.yaml
// ---------------------------------------------------------------------------------------------

func labels(raw any, file string) (Labels, error) {
	m, err := mapping(raw, file, "labels")
	if err != nil {
		return Labels{}, err
	}
	if err := keys(m, labelKeys, file, "in labels"); err != nil {
		return Labels{}, err
	}
	vals := map[string]string{}
	for _, k := range labelKeys {
		v, err := name(get(m, k, defaultLabels[k]), file, "labels."+k)
		if err != nil {
			return Labels{}, err
		}
		vals[k] = v
	}
	for _, k := range labelKeys {
		// GitHub's issue list reads its labels= filter as comma-separated label names.
		if strings.Contains(vals[k], ",") {
			return Labels{}, errf(file, "labels.%s must not contain a comma", k)
		}
	}
	seen := map[string]string{}
	for _, k := range labelKeys {
		v := vals[k]
		if first, dup := seen[v]; dup {
			return Labels{}, errf(file, "labels.%s and labels.%s are both %s; each label must differ",
				first, k, strconv.Quote(v))
		}
		seen[v] = k
	}
	return Labels{Trigger: vals["trigger"], NeedsInfo: vals["needsInfo"], Ready: vals["ready"],
		NeedsHuman: vals["needsHuman"]}, nil
}

func checks(raw any, file string) (Checks, error) {
	m, err := mapping(raw, file, "checks")
	if err != nil {
		return Checks{}, err
	}
	if err := keys(m, checkKeys, file, "in checks"); err != nil {
		return Checks{}, err
	}
	def := make([]any, len(defaultRequired))
	for i, c := range defaultRequired {
		def[i] = c
	}
	required, ok := get(m, "required", def).([]any)
	if !ok {
		return Checks{}, errf(file, "checks.required must be a list of check names")
	}
	if len(required) > MaxRequiredChecks {
		return Checks{}, errf(file, "checks.required has %d checks; at most %d", len(required), MaxRequiredChecks)
	}
	out := []string{}
	for i, c := range required {
		s, err := name(c, file, fmt.Sprintf("checks.required[%d]", i))
		if err != nil {
			return Checks{}, err
		}
		if slices.Contains(out, s) {
			return Checks{}, errf(file, "checks.required names %s twice", strconv.Quote(s))
		}
		out = append(out, s)
	}
	return Checks{Required: out}, nil
}

// tooling checks factory.yaml's tooling: images maps a runtime to an image pinned by digest.
func tooling(raw any, file string) (*Tooling, error) {
	m, err := mapping(raw, file, "tooling")
	if err != nil {
		return nil, err
	}
	if err := keys(m, toolingKeys, file, "in tooling"); err != nil {
		return nil, err
	}
	imagesV, ok := m["images"]
	if !ok {
		return nil, errf(file, "tooling.images is required: an image for each runtime the agents use (%s)", strings.Join(ToolingHarnesses, ", "))
	}
	images, err := mapping(imagesV, file, "tooling.images")
	if err != nil {
		return nil, err
	}
	if len(images) == 0 {
		return nil, errf(file, "tooling.images is empty: name an image for at least one of %s, or leave tooling out", strings.Join(ToolingHarnesses, ", "))
	}
	if err := keys(images, ToolingHarnesses, file, "in tooling.images"); err != nil {
		return nil, err
	}
	out := &Tooling{Images: map[string]string{}}
	for _, harness := range slices.Sorted(maps.Keys(images)) {
		image, ok := images[harness].(string)
		if !ok || len(image) > 255 || !toolingImageRE.MatchString(image) {
			return nil, errf(file, "tooling.images.%s must be an image pinned by digest, <registry>/<repository>@sha256:<64 hex digits>; a tag is not enough", harness)
		}
		out.Images[harness] = image
	}
	return out, nil
}

func limits(raw any, file string) (Limits, error) {
	m, err := mapping(raw, file, "limits")
	if err != nil {
		return Limits{}, err
	}
	if err := keys(m, limitKeys, file, "in limits"); err != nil {
		return Limits{}, err
	}
	rounds, err := intRange(get(m, "rounds", defaultRounds), minRounds, maxRounds, file, "limits.rounds")
	if err != nil {
		return Limits{}, err
	}
	timeout, err := intRange(get(m, "checksTimeoutSeconds", defaultChecksTimeout), minChecksTimeout,
		maxChecksTimeout, file, "limits.checksTimeoutSeconds")
	if err != nil {
		return Limits{}, err
	}
	replyWait, err := intRange(get(m, "replyWaitSeconds", defaultReplyWait), 0, maxReplyWait, file,
		"limits.replyWaitSeconds")
	if err != nil {
		return Limits{}, err
	}
	return Limits{Rounds: rounds, ChecksTimeoutSeconds: timeout, ReplyWaitSeconds: replyWait}, nil
}

// stages reads the stage list: bare names for checks and decide, one-key mappings for the others.
func stages(raw any, file string) (Stages, error) {
	list, ok := raw.([]any)
	if !ok {
		return Stages{}, errf(file, "stages must be a list")
	}
	order := strings.Join(stageNames, ", ")
	out := Stages{Review: []string{}}
	var seen []string
	for i, item := range list {
		key := fmt.Sprintf("stages[%d]", i)
		var stage, value any
		bare := false
		if s, ok := item.(string); ok {
			stage, bare = s, true
		} else if m, ok := item.(map[string]any); ok && len(m) == 1 {
			for k, v := range m {
				stage, value = k, v
			}
		} else {
			return Stages{}, errf(file, "%s must be a stage name or a mapping of one stage to its role(s)", key)
		}
		st, isStr := stage.(string)
		if !isStr || !slices.Contains(stageNames, st) {
			return Stages{}, errf(file, "%s: unknown stage %s; the stages are %s", key, show(stage), order)
		}
		if slices.Contains(seen, st) {
			return Stages{}, errf(file, "%s: stage %s appears twice", key, st)
		}
		if len(seen) > 0 && slices.Index(stageNames, st) < slices.Index(stageNames, seen[len(seen)-1]) {
			return Stages{}, errf(file, "%s: stage %s must come before %s; the order is %s",
				key, st, seen[len(seen)-1], order)
		}
		seen = append(seen, st)
		if slices.Contains(bareStages, st) {
			if !bare {
				return Stages{}, errf(file, "%s: stage %s names no role; write it as '- %s'", key, st, st)
			}
			continue
		}
		if bare {
			return Stages{}, errf(file, "%s: stage %s needs a role: '- %s: <role>'", key, st, st)
		}
		key = "stages." + st
		if st != "review" {
			n, err := roleName(value, file, key)
			if err != nil {
				return Stages{}, err
			}
			switch st {
			case "gate":
				out.Gate = n
			case "author":
				out.Author = n
			case "route":
				out.Route = n
			}
			continue
		}
		names, ok := value.([]any)
		if !ok {
			return Stages{}, errf(file, "%s must be a list of reviewer roles ([] for none)", key)
		}
		if len(names) > maxReviewers {
			return Stages{}, errf(file, "%s has %d reviewers; at most %d", key, len(names), maxReviewers)
		}
		for j, v := range names {
			n, err := roleName(v, file, fmt.Sprintf("%s[%d]", key, j))
			if err != nil {
				return Stages{}, err
			}
			if slices.Contains(reservedReviewers, n) {
				return Stages{}, errf(file, "%s[%d]: a reviewer cannot be named %s: its status context "+
					"kfactory/%s is the factory's own", key, j, n, n)
			}
			out.Review = append(out.Review, n)
		}
	}
	for _, st := range requiredStages {
		if !slices.Contains(seen, st) {
			return Stages{}, errf(file, "stages: %s is required", st)
		}
	}
	named := map[string]string{}
	for _, sr := range out.NamedRoles() {
		if first, dup := named[sr.Role]; dup {
			return Stages{}, errf(file, "role %s is named twice (stages.%s and stages.%s)", sr.Role, first, sr.Stage)
		}
		named[sr.Role] = sr.Stage
	}
	return out, nil
}

func checkVersion(m map[string]any, file string) error {
	v, ok := m["version"]
	if !ok {
		return errf(file, "version is required (version: %d)", Version)
	}
	if n, ok := v.(int); !ok || n != Version {
		return errf(file, "version must be %d", Version)
	}
	return nil
}

func factory(raw any, file string) (*Definition, error) {
	m, err := mapping(raw, file, "the top level")
	if err != nil {
		return nil, err
	}
	if err := keys(m, factoryKeys, file, "at the top level"); err != nil {
		return nil, err
	}
	if err := checkVersion(m, file); err != nil {
		return nil, err
	}
	st, ok := m["stages"]
	if !ok {
		return nil, errf(file, "stages is required")
	}
	d := &Definition{Version: Version}
	if err := d.settings(m, file); err != nil {
		return nil, err
	}
	if d.Stages, err = stages(st, file); err != nil {
		return nil, err
	}
	return d, nil
}

// settings reads labels, checks, limits, tooling, features and startApproval, shared by factory.yaml and definition.json.
func (d *Definition) settings(m map[string]any, file string) (err error) {
	if d.Labels, err = labels(get(m, "labels", map[string]any{}), file); err != nil {
		return err
	}
	if d.Checks, err = checks(get(m, "checks", map[string]any{}), file); err != nil {
		return err
	}
	if d.Limits, err = limits(get(m, "limits", map[string]any{}), file); err != nil {
		return err
	}
	if t, ok := m["tooling"]; ok {
		if d.Tooling, err = tooling(t, file); err != nil {
			return err
		}
	}
	if f, ok := m["features"]; ok {
		if d.Features, err = features(f, file); err != nil {
			return err
		}
	}
	if a, ok := m["startApproval"]; ok {
		if a != StartByCodeOwners {
			return errf(file, "startApproval must be %s; leave the key out to let anyone who can apply the label start the factory", StartByCodeOwners)
		}
		d.StartApproval = StartByCodeOwners
	}
	return nil
}

func features(raw any, file string) (*Features, error) {
	m, err := mapping(raw, file, "features")
	if err != nil {
		return nil, err
	}
	if err := keys(m, featureKeys, file, "in features"); err != nil {
		return nil, err
	}
	n, err := intRange(get(m, "parallel", minParallel), minParallel, maxParallel, file, "features.parallel")
	if err != nil {
		return nil, err
	}
	return &Features{Parallel: n}, nil
}

// issueSpec checks the text of the issue spec. A file with only white space is no issue spec.
func issueSpec(text, file string) (string, error) {
	if len(text) > MaxIssueSpecBytes {
		return "", errf(file, "must be at most %d KiB", MaxIssueSpecBytes/1024)
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", errf(file, "must be UTF-8 text")
	}
	return strings.TrimSpace(text), nil
}

// ---------------------------------------------------------------------------------------------
// roles/<role>.yaml
// ---------------------------------------------------------------------------------------------

// role checks one role; prefix is "" for a role file and "roles.<name>." inside definition.json.
func role(raw any, file, prefix, stage, expected string) (Role, error) {
	where := strings.TrimRight(prefix, ".")
	top := where
	if top == "" {
		top = "the top level"
	}
	m, err := mapping(raw, file, top)
	if err != nil {
		return Role{}, err
	}
	inWhere := where
	if inWhere == "" {
		inWhere = "the role"
	}
	if err := keys(m, roleKeys, file, "in "+inWhere); err != nil {
		return Role{}, err
	}
	kindV, _ := m["kind"]
	if !oneOf(kindV, RoleKinds) {
		return Role{}, errf(file, "%skind must be one of %s", prefix, strings.Join(RoleKinds, ", "))
	}
	kind := kindV.(string)
	if kind != expected {
		return Role{}, errf(file, "%skind is %s, but stage %s needs a role of kind %s", prefix, kind, stage, expected)
	}
	description, ok := get(m, "description", "").(string)
	if !ok || strings.Contains(strings.Trim(description, "\n"), "\n") || strings.Contains(description, "\r") {
		return Role{}, errf(file, "%sdescription must be one line of text", prefix)
	}
	modelV := get(m, "model", "default")
	if !oneOf(modelV, models) {
		return Role{}, errf(file, "%smodel must be one of %s", prefix, strings.Join(models, ", "))
	}
	security, ok := get(m, "security", false).(bool)
	if !ok {
		return Role{}, errf(file, "%ssecurity must be true or false", prefix)
	}
	if security && kind != "reviewer" {
		return Role{}, errf(file, "%ssecurity: true is only for roles of kind reviewer", prefix)
	}
	promptV, _ := m["prompt"]
	prompt, ok := promptV.(string)
	if !ok || strings.TrimSpace(prompt) == "" {
		return Role{}, errf(file, "%sprompt is required and must be text", prefix)
	}
	if size := len(prompt); size > maxPromptBytes {
		return Role{}, errf(file, "%sprompt is %d bytes; at most %d", prefix, size, maxPromptBytes)
	}
	return Role{Kind: kind, Description: strings.Trim(description, "\n"), Model: modelV.(string),
		Security: security, Prompt: prompt}, nil
}

// ---------------------------------------------------------------------------------------------
// Public
// ---------------------------------------------------------------------------------------------

// InputFields returns the validator's accepted YAML keys, grouped by mapping.
func InputFields() map[string][]string {
	fields := map[string][]string{
		"factory.yaml": factoryKeys, "role file": roleKeys, "checks": checkKeys, "labels": labelKeys,
		"limits": limitKeys, "tooling": toolingKeys, "tooling.images": ToolingHarnesses, "features": featureKeys,
	}
	fields["policy"], fields["policy.low"] = policy.InputFields()
	for k, v := range fields {
		fields[k] = append([]string(nil), v...)
	}
	return fields
}

// build reads a definition from the files under .kfactory/, given factory.yaml's text.
func build(factoryText string, read ReadFunc) (*Definition, error) {
	const prefix, shown = Path + "/", Path + "/"
	raw, err := yamlDoc(factoryText, shown+"factory.yaml")
	if err != nil {
		return nil, err
	}
	d, err := factory(raw, shown+"factory.yaml")
	if err != nil {
		return nil, err
	}
	d.Source = Source{Kind: SourceRepository}
	d.Roles = map[string]Role{}
	for _, sr := range d.Stages.NamedRoles() {
		rel := "roles/" + sr.Role + ".yaml"
		text, found, err := read(prefix + rel)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errf(shown+rel, "missing; stages.%s names role %s", sr.Stage, sr.Role)
		}
		raw, err := yamlDoc(text, shown+rel)
		if err != nil {
			return nil, err
		}
		r, err := role(raw, shown+rel, "", sr.Stage, stageKind[sr.Stage])
		if err != nil {
			return nil, err
		}
		d.Roles[sr.Role] = r
	}
	text, found, err := read(prefix + "policy.yaml")
	if err != nil {
		return nil, err
	}
	if !found {
		text = "{}"
	}
	p, err := policy.Load(text, ParseYAML)
	if err != nil {
		return nil, &Error{Msg: shown + "policy.yaml: " + strings.TrimPrefix(err.Error(), "policy: ")}
	}
	d.Policy = *p
	if text, found, err = read(IssueSpecPath); err != nil {
		return nil, err
	}
	if found {
		if d.IssueSpec, err = issueSpec(text, IssueSpecPath); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Load reads a repository's definition. read takes paths under the repository root
// (".kfactory/factory.yaml"). It returns nil, nil when .kfactory/factory.yaml is absent: the
// repository has no definition, and each caller decides how to report that (it is never filled
// from a built-in definition). A definition that is present but invalid gives an *Error naming
// file and key; an error of read is returned unchanged. Unknown keys are errors, at the top of
// factory.yaml too. Keys a file may leave out take their documented values. Source.Kind is
// "repository"; Source.Sha is "", and the caller sets it to the commit it read from.
func Load(read ReadFunc) (*Definition, error) {
	text, found, err := read(Path + "/factory.yaml")
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	return build(text, read)
}

//go:embed starter
var starterFS embed.FS

// StarterFiles gives the starter definition that kfactory init copies into a repository: the
// text of each file, keyed by its path under the repository root (".kfactory/factory.yaml",
// ".kfactory/policy.yaml", ".kfactory/issue-spec.md", ".kfactory/roles/<role>.yaml"). The repository owns the files once
// they are written; kfactory never reads the starter for a repository after that.
func StarterFiles() (map[string]string, error) {
	files := map[string]string{}
	err := fs.WalkDir(starterFS, "starter", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := starterFS.ReadFile(p)
		if err != nil {
			return err
		}
		files[Path+strings.TrimPrefix(p, "starter")] = string(b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// LoadStarter loads the starter files as a repository would after kfactory init wrote them, for
// tests and for showing what init writes.
func LoadStarter() (*Definition, error) {
	files, err := StarterFiles()
	if err != nil {
		return nil, err
	}
	d, err := Load(func(p string) (string, bool, error) {
		text, ok := files[p]
		return text, ok, nil
	})
	if err == nil && d == nil {
		err = errors.New("definition: the starter has no " + Path + "/factory.yaml")
	}
	return d, err
}

// Dumps writes the definition as compact JSON for the ConfigMap. The same definition always
// gives the same text: fields in struct order, map keys sorted.
func Dumps(d *Definition) string {
	text, err := dumpJSON(d)
	if err != nil {
		panic("definition: " + err.Error()) // a Definition holds only strings, numbers and bools
	}
	return text
}

// Loads is the inverse of Dumps; it validates again with the same rules, so a ConfigMap edited by
// hand is held to them too.
func Loads(text string) (*Definition, error) {
	const file = "definition.json"
	parsed, err := ParseJSON(text)
	if err != nil {
		return nil, errf(file, "not valid JSON: %s", err.Error())
	}
	raw, err := mapping(parsed, file, "the top level")
	if err != nil {
		return nil, err
	}
	if err := keys(raw, topKeys, file, "at the top level"); err != nil {
		return nil, err
	}
	for _, k := range topKeys {
		if _, ok := raw[k]; !ok && !slices.Contains(optionalTopKeys, k) {
			return nil, errf(file, "%s is required", k)
		}
	}
	srcV := raw["source"]
	src, err := mapping(srcV, file, "source")
	if err != nil {
		return nil, err
	}
	if err := keys(src, []string{"kind", "sha"}, file, "in source"); err != nil {
		return nil, err
	}
	kindV := src["kind"]
	if !oneOf(kindV, sourceKinds) {
		return nil, errf(file, "source.kind must be one of %s", strings.Join(sourceKinds, ", "))
	}
	shaV := src["sha"]
	sha := ""
	if shaV != nil {
		s, ok := shaV.(string)
		if !ok || !shaRE.MatchString(s) {
			return nil, errf(file, "source.sha must be null or a commit sha on one line")
		}
		sha = s
	}

	stV := raw["stages"]
	st, err := mapping(stV, file, "stages")
	if err != nil {
		return nil, err
	}
	if err := keys(st, []string{"gate", "author", "route", "review"}, file, "in stages"); err != nil {
		return nil, err
	}
	items := []any{}
	for _, stage := range stageNames {
		switch {
		case slices.Contains(bareStages, stage):
			items = append(items, stage)
		case stage == "review":
			items = append(items, map[string]any{"review": st["review"]})
		default:
			if v := st[stage]; v != nil {
				items = append(items, map[string]any{stage: v})
			}
		}
	}
	fm := map[string]any{"stages": items}
	for _, k := range []string{"version", "labels", "checks", "limits"} {
		fm[k] = raw[k]
	}
	for _, k := range []string{"tooling", "features", "startApproval"} {
		if v, ok := raw[k]; ok {
			fm[k] = v
		}
	}
	d, err := factory(fm, file)
	if err != nil {
		return nil, err
	}
	d.Source = Source{Kind: kindV.(string), Sha: sha}

	roles, err := mapping(raw["roles"], file, "roles")
	if err != nil {
		return nil, err
	}
	named := d.Stages.NamedRoles()
	var extra []string
	for k := range roles {
		if !slices.ContainsFunc(named, func(sr StageRole) bool { return sr.Role == k }) {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return nil, errf(file, "roles holds %s, which no stage names", strings.Join(extra, ", "))
	}
	d.Roles = map[string]Role{}
	for _, sr := range named {
		rv, ok := roles[sr.Role]
		if !ok {
			return nil, errf(file, "roles has no entry for %s (stages.%s)", sr.Role, sr.Stage)
		}
		r, err := role(rv, file, "roles."+sr.Role+".", sr.Stage, stageKind[sr.Stage])
		if err != nil {
			return nil, err
		}
		d.Roles[sr.Role] = r
	}
	pv := raw["policy"]
	p, err := policy.FromValue(pv)
	if err != nil {
		return nil, errf(file, "%s", err.Error()) // policy's messages start with "policy: "
	}
	d.Policy = *p
	if v, ok := raw["issueSpec"]; ok {
		text, isText := v.(string)
		if !isText {
			return nil, errf(file, "issueSpec must be text")
		}
		if d.IssueSpec, err = issueSpec(text, file+": issueSpec"); err != nil {
			return nil, err
		}
	}
	return d, nil
}
