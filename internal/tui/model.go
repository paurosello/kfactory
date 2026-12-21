package tui

// What the UI shows, built from plain JSON objects so it can be tested without a cluster.
//
// Three inputs, all read from the cluster: the kfactory Agents, the controller Deployments (each
// names the repository its install works on) and the kfactory-definition ConfigMaps (the
// repository's .kfactory/ files as the controller last loaded them).

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
)

const (
	appLabel             = "app.kubernetes.io/name=kfactory"
	definitionConfigMap  = definition.ConfigMap
	repoEnv              = "KFACTORY_REPOS"
	unknownRepository    = "unknown repository"
	definitionSourceRepo = "repository"
)

// Agent is one kfactory Agent as the UI shows it. An empty string means the label or annotation
// is absent (an empty value counts as absent too).
type Agent struct {
	Namespace string
	Name      string
	Role      string
	// Kind is gate, author, router or reviewer.
	Kind    string
	RepoKey string
	// Repo is owner/name, from the issue or pull request annotation, or from another Agent with
	// the same repo-key.
	Repo          string
	Issue         *int
	PR            *int
	Head          string
	Branch        string
	Phase         string
	PhaseSince    string
	Attempt       string
	Round         string
	LastError     string
	SessionID     string
	TaskID        string
	DefinitionSHA string
	Created       string
	// Ready is the Ready condition's status (nil when there is no Ready condition).
	Ready        *bool
	ReadyMessage string
	TemplateRef  string
	HarnessRef   string
	ModelConfig  string
	MCPServers   []string
}

// Role is one role of the definition.
type Role struct {
	Kind        string
	Description string
	Model       string
	Security    bool
	Prompt      string
}

// LowRule is the route policy's low class.
type LowRule struct {
	MaxFiles        *int64
	MaxLines        *int64
	Paths           []string
	BugfixNeedsTest *bool
}

// Policy is the route policy.
type Policy struct {
	ProtectedPaths      []string
	SensitivePaths      []string
	DependencyManifests []string
	PreviewPaths        []string
	Low                 LowRule
}

// Label is one entry of the definition's labels, kept in key order.
type Label struct {
	Key   string
	Value string
}

// Definition is the definition as the controller publishes it in the kfactory-definition
// ConfigMap.
type Definition struct {
	// SourceKind is repository (unknown when absent).
	SourceKind           string
	SourceSHA            string
	Labels               []Label
	ChecksRequired       []string
	ChecksPreview        string
	Rounds               *int64
	ChecksTimeoutSeconds *int64
	ReplyWaitSeconds     *int64
	Gate                 string
	Author               string
	Route                string
	Review               []string
	Roles                map[string]Role
	Policy               Policy
}

// RepoDefinition is the namespace a definition was read from and the definition or why it could
// not be read.
type RepoDefinition struct {
	Namespace  string
	Definition *Definition
	Err        string
}

// Repo is one repository with its installs and Agents.
type Repo struct {
	// Name is owner/name, or "repo-key <key>" when no Agent or install names it.
	Name string
	// Installs are the namespaces with a controller for this repository.
	Installs []string
	// Namespaces are the namespaces its Agents live in.
	Namespaces []string
	// Agents are indexes into Cluster.Agents.
	Agents     []int
	Definition *RepoDefinition
}

// Cluster is everything one read produced.
type Cluster struct {
	Repos  []Repo
	Agents []Agent
}

// get walks nested JSON objects.
func get(v any, keys ...string) any {
	cur := v
	for _, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

// str is the non-empty string at the path, or "".
func str(v any, keys ...string) string {
	s, _ := get(v, keys...).(string)
	return s
}

func strs(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// integer reads a JSON number (decoded with UseNumber) that is a whole number.
func integer(v any) *int64 {
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			return &i
		}
	}
	return nil
}

func boolean(v any) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

// parseNumber parses an issue or pull request number (an unsigned 32-bit integer).
func parseNumber(s string) *int {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return nil
	}
	i := int(n)
	return &i
}

// splitRef turns owner/name#12 into (owner/name, 12); ok is false when there is no owner/name.
func splitRef(r string) (repo string, n *int, ok bool) {
	repo, num := r, ""
	if i := strings.LastIndex(r, "#"); i >= 0 {
		repo, num = r[:i], r[i+1:]
	}
	if !strings.Contains(repo, "/") {
		return "", nil, false
	}
	return repo, parseNumber(num), true
}

func parseAgent(v map[string]any) Agent {
	label := func(k string) string { return str(v, "metadata", "labels", k) }
	ann := func(k string) string { return str(v, "metadata", "annotations", k) }
	issueRepo, issueNum, issueOK := splitRef(ann("kfactory.dev/issue-ref"))
	prRepo, prNum, prOK := splitRef(ann("kfactory.dev/pull-request"))

	a := Agent{
		Namespace:     str(v, "metadata", "namespace"),
		Name:          str(v, "metadata", "name"),
		Role:          label("kfactory.dev/role"),
		Kind:          label("kfactory.dev/kind"),
		RepoKey:       label("kfactory.dev/repo-key"),
		Head:          label("kfactory.dev/head"),
		Branch:        ann("kfactory.dev/branch"),
		Phase:         ann("kfactory.dev/phase"),
		PhaseSince:    ann("kfactory.dev/phase-since"),
		Attempt:       ann("kfactory.dev/attempt"),
		Round:         ann("kfactory.dev/round"),
		LastError:     ann("kfactory.dev/last-error"),
		SessionID:     label("kfactory.dev/session-id"),
		TaskID:        ann("kfactory.dev/task-id"),
		DefinitionSHA: ann("kfactory.dev/definition"),
		Created:       str(v, "metadata", "creationTimestamp"),
	}
	switch {
	case issueOK:
		a.Repo = issueRepo
	case prOK:
		a.Repo = prRepo
	}
	a.Issue = parseNumber(label("kfactory.dev/issue"))
	if a.Issue == nil && issueOK {
		a.Issue = issueNum
	}
	a.PR = parseNumber(label("kfactory.dev/pr-number"))
	if a.PR == nil && prOK {
		a.PR = prNum
	}
	conditions, _ := get(v, "status", "conditions").([]any)
	for _, c := range conditions {
		if str(c, "type") != "Ready" {
			continue
		}
		if st, ok := get(c, "status").(string); ok {
			ready := st == "True"
			a.Ready = &ready
		}
		a.ReadyMessage = str(c, "message")
		break
	}
	a.TemplateRef = str(v, "spec", "template", "ref", "name")
	a.HarnessRef = str(v, "spec", "harnessRef", "name")
	inline := get(v, "spec", "template", "inline")
	a.ModelConfig = str(inline, "modelConfig", "name")
	tools, _ := get(inline, "tools").([]any)
	for _, t := range tools {
		if name := str(t, "mcp", "server", "name"); name != "" {
			a.MCPServers = append(a.MCPServers, name)
		}
	}
	return a
}

// parseDefinition reads definition.json. Values of the wrong type count as absent, as long as
// the text is a JSON object.
func parseDefinition(text string) (*Definition, error) {
	var raw any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("the definition is not JSON: %v", err)
	}
	if dec.More() {
		return nil, errors.New("the definition is not JSON: trailing characters")
	}
	v, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("the definition is not a JSON object")
	}
	d := &Definition{
		SourceKind:           str(v, "source", "kind"),
		SourceSHA:            str(v, "source", "sha"),
		ChecksRequired:       strs(get(v, "checks", "required")),
		ChecksPreview:        str(v, "checks", "preview"),
		Rounds:               integer(get(v, "limits", "rounds")),
		ChecksTimeoutSeconds: integer(get(v, "limits", "checksTimeoutSeconds")),
		ReplyWaitSeconds:     integer(get(v, "limits", "replyWaitSeconds")),
		Gate:                 str(v, "stages", "gate"),
		Author:               str(v, "stages", "author"),
		Route:                str(v, "stages", "route"),
		Review:               strs(get(v, "stages", "review")),
		Roles:                map[string]Role{},
	}
	if d.SourceKind == "" {
		d.SourceKind = "unknown"
	}
	if roles, ok := v["roles"].(map[string]any); ok {
		for name, r := range roles {
			security, _ := get(r, "security").(bool)
			d.Roles[name] = Role{
				Kind:        str(r, "kind"),
				Description: str(r, "description"),
				Model:       str(r, "model"),
				Security:    security,
				Prompt:      str(r, "prompt"),
			}
		}
	}
	if labels, ok := v["labels"].(map[string]any); ok {
		for k, x := range labels {
			if s, ok := x.(string); ok {
				d.Labels = append(d.Labels, Label{Key: k, Value: s})
			}
		}
		sort.Slice(d.Labels, func(i, j int) bool { return d.Labels[i].Key < d.Labels[j].Key })
	}
	policy := v["policy"]
	low := get(policy, "low")
	d.Policy = Policy{
		ProtectedPaths:      strs(get(policy, "protected_paths")),
		SensitivePaths:      strs(get(policy, "sensitive_paths")),
		DependencyManifests: strs(get(policy, "dependency_manifests")),
		PreviewPaths:        strs(get(policy, "preview_paths")),
		Low: LowRule{
			MaxFiles:        integer(get(low, "max_files")),
			MaxLines:        integer(get(low, "max_lines")),
			Paths:           strs(get(low, "paths")),
			BugfixNeedsTest: boolean(get(low, "bugfix_needs_test")),
		},
	}
	return d, nil
}

// install is a namespace with a controller Deployment and one repository it works on.
type install struct {
	Namespace string
	Repo      string
}

// installs finds every Deployment with a container that sets KFACTORY_REPOS: one install for
// each repository it lists.
func installs(deployments []map[string]any) []install {
	var out []install
	for _, d := range deployments {
		ns := str(d, "metadata", "namespace")
		if ns == "" {
			continue
		}
		containers, _ := get(d, "spec", "template", "spec", "containers").([]any)
		for _, c := range containers {
			env, _ := get(c, "env").([]any)
			for _, e := range env {
				if name, _ := get(e, "name").(string); name != repoEnv {
					continue
				}
				repos, err := definition.ParseRepos(str(e, "value"))
				if err != nil {
					continue
				}
				for _, repo := range repos {
					if in := (install{ns, repo}); !slices.Contains(out, in) {
						out = append(out, in)
					}
				}
			}
		}
	}
	return out
}

// namespacedText is the text of one repository's definition in one namespace's ConfigMap.
type namespacedText struct {
	Namespace string
	Repo      string
	Text      string
}

// build groups the Agents by repository and attaches each repository's definition.
func build(rawAgents, deployments []map[string]any, definitions []namespacedText) Cluster {
	agents := make([]Agent, 0, len(rawAgents))
	for _, v := range rawAgents {
		agents = append(agents, parseAgent(v))
	}
	sort.SliceStable(agents, func(i, j int) bool {
		if agents[i].Namespace != agents[j].Namespace {
			return agents[i].Namespace < agents[j].Namespace
		}
		return agents[i].Name < agents[j].Name
	})
	ins := installs(deployments)

	// Some Agents carry only the repository's hashed key: name them from one that has both.
	byKey := map[string]string{}
	for _, a := range agents {
		if a.Repo != "" && a.RepoKey != "" {
			if _, ok := byKey[a.RepoKey]; !ok {
				byKey[a.RepoKey] = a.Repo
			}
		}
	}
	repoOf := func(a Agent) string {
		if a.Repo != "" {
			return a.Repo
		}
		if r, ok := byKey[a.RepoKey]; ok {
			return r
		}
		// No annotation anywhere: the install in the Agent's namespace, if there is exactly one.
		var here []install
		for _, in := range ins {
			if in.Namespace == a.Namespace {
				here = append(here, in)
			}
		}
		switch {
		case len(here) == 1:
			return here[0].Repo
		case a.RepoKey == "":
			return unknownRepository
		default:
			return "repo-key " + a.RepoKey
		}
	}

	repos := map[string]*Repo{}
	repo := func(name string) *Repo {
		r, ok := repos[name]
		if !ok {
			r = &Repo{Name: name}
			repos[name] = r
		}
		return r
	}
	for _, in := range ins {
		r := repo(in.Repo)
		r.Installs = append(r.Installs, in.Namespace)
	}
	for i, a := range agents {
		r := repo(repoOf(a))
		r.Agents = append(r.Agents, i)
		if !slices.Contains(r.Namespaces, a.Namespace) {
			r.Namespaces = append(r.Namespaces, a.Namespace)
		}
	}
	hasDefinition := func(ns, repo string) bool {
		for _, d := range definitions {
			if d.Namespace == ns && d.Repo == repo {
				return true
			}
		}
		return false
	}
	ownedByInstall := func(ns string) bool {
		for _, in := range ins {
			if in.Namespace == ns {
				return true
			}
		}
		return false
	}
	for _, r := range repos {
		// More than one namespace can name the repository: the one that published a definition leads.
		sort.SliceStable(r.Installs, func(i, j int) bool {
			return hasDefinition(r.Installs[i], r.Name) && !hasDefinition(r.Installs[j], r.Name)
		})
		// The install's namespace first; else a namespace of its Agents that no other
		// repository's install owns.
		candidates := append([]string{}, r.Installs...)
		for _, ns := range r.Namespaces {
			if !ownedByInstall(ns) {
				candidates = append(candidates, ns)
			}
		}
	search:
		for _, ns := range candidates {
			for _, d := range definitions {
				if d.Namespace == ns && d.Repo == r.Name {
					def, err := parseDefinition(d.Text)
					rd := &RepoDefinition{Namespace: ns, Definition: def}
					if err != nil {
						rd.Err = err.Error()
					}
					r.Definition = rd
					break search
				}
			}
		}
	}
	for i := range agents {
		if agents[i].Repo == "" {
			agents[i].Repo = byKey[agents[i].RepoKey]
		}
	}
	names := make([]string, 0, len(repos))
	for n := range repos {
		names = append(names, n)
	}
	sort.Strings(names)
	out := Cluster{Agents: agents}
	for _, n := range names {
		out.Repos = append(out.Repos, *repos[n])
	}
	return out
}

// parseTime gives Unix seconds for an RFC 3339 UTC timestamp such as 2026-12-14T17:14:09Z.
func parseTime(t string) (int64, bool) {
	if len(t) < 20 || t[4] != '-' || t[7] != '-' || t[10] != 'T' || t[13] != ':' || t[16] != ':' || !strings.HasSuffix(t, "Z") {
		return 0, false
	}
	n := func(a, b int) (int64, bool) {
		v, err := strconv.ParseInt(t[a:b], 10, 64)
		return v, err == nil
	}
	y, ok1 := n(0, 4)
	m, ok2 := n(5, 7)
	d, ok3 := n(8, 10)
	hh, ok4 := n(11, 13)
	mm, ok5 := n(14, 16)
	ss, ok6 := n(17, 19)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
		return 0, false
	}
	// Days from civil (Howard Hinnant's algorithm).
	if m <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400
	mp := m + 9
	if m > 2 {
		mp = m - 3
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return (era*146097+doe-719468)*86400 + hh*3600 + mm*60 + ss, true
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// age is how long ago t was, seen from now (Unix seconds): 42s, 17m, 3h, 5d, or - when t is
// absent or not a timestamp.
func age(t string, now int64) string {
	then, ok := parseTime(t)
	if !ok {
		return "-"
	}
	d := now - then
	if d < 0 {
		d = 0
	}
	switch {
	case d < 120:
		return fmt.Sprintf("%ds", d)
	case d < 7200:
		return fmt.Sprintf("%dm", d/60)
	case d < 172800:
		return fmt.Sprintf("%dh", d/3600)
	default:
		return fmt.Sprintf("%dd", d/86400)
	}
}
