package cluster

// The model, built from plain JSON objects so it can be tested without a cluster.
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
	appLabel            = "app.kubernetes.io/name=kfactory"
	definitionConfigMap = definition.ConfigMap
	repoEnv             = "KFACTORY_REPOS"
	unknownRepository   = "unknown repository"
)

// Agent is one kfactory Agent. An empty string means the label or annotation is absent (an empty
// value counts as absent too).
type Agent struct {
	Namespace string
	Name      string
	Role      string
	// Kind is gate, author, router or reviewer.
	Kind    string
	RepoKey string
	// Repo is owner/name, from the issue or pull request annotation, or from another Agent with
	// the same repo-key.
	Repo        string
	Issue       *int
	PR          *int
	Head        string
	Phase       string
	PhaseSince  string
	Attempt     string
	Round       string
	LastError   string
	SessionID   string
	TaskID      string
	Created     string
	ModelConfig string
}

// Definition is the stages of the definition as the controller publishes it in the
// kfactory-definition ConfigMap.
type Definition struct {
	Gate   string
	Author string
	Route  string
	Review []string
}

// Repo is one repository with its Agents and definition.
type Repo struct {
	// Name is owner/name, or "repo-key <key>" when no Agent or install names it.
	Name string
	// installs are the namespaces with a controller for this repository.
	installs []string
	// Agents are indexes into State.Agents.
	Agents []int
	// Definition is nil when none was published or it could not be parsed.
	Definition *Definition
}

// State is the repositories and Agents of one snapshot.
type State struct {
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
		Namespace:  str(v, "metadata", "namespace"),
		Name:       str(v, "metadata", "name"),
		Role:       label("kfactory.dev/role"),
		Kind:       label("kfactory.dev/kind"),
		RepoKey:    label("kfactory.dev/repo-key"),
		Head:       label("kfactory.dev/head"),
		Phase:      ann("kfactory.dev/phase"),
		PhaseSince: ann("kfactory.dev/phase-since"),
		Attempt:    ann("kfactory.dev/attempt"),
		Round:      ann("kfactory.dev/round"),
		LastError:  ann("kfactory.dev/last-error"),
		SessionID:  label("kfactory.dev/session-id"),
		TaskID:     ann("kfactory.dev/task-id"),
		Created:    str(v, "metadata", "creationTimestamp"),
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
	a.ModelConfig = str(v, "spec", "template", "inline", "modelConfig", "name")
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
	return &Definition{
		Gate:   str(v, "stages", "gate"),
		Author: str(v, "stages", "author"),
		Route:  str(v, "stages", "route"),
		Review: strs(get(v, "stages", "review")),
	}, nil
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
func build(rawAgents, deployments []map[string]any, definitions []namespacedText) State {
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
	namespaces := map[string][]string{} // where each repository's Agents live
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
		r.installs = append(r.installs, in.Namespace)
	}
	for i, a := range agents {
		r := repo(repoOf(a))
		r.Agents = append(r.Agents, i)
		if !slices.Contains(namespaces[r.Name], a.Namespace) {
			namespaces[r.Name] = append(namespaces[r.Name], a.Namespace)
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
		sort.SliceStable(r.installs, func(i, j int) bool {
			return hasDefinition(r.installs[i], r.Name) && !hasDefinition(r.installs[j], r.Name)
		})
		// The install's namespace first; else a namespace of its Agents that no other
		// repository's install owns.
		candidates := append([]string{}, r.installs...)
		for _, ns := range namespaces[r.Name] {
			if !ownedByInstall(ns) {
				candidates = append(candidates, ns)
			}
		}
	search:
		for _, ns := range candidates {
			for _, d := range definitions {
				if d.Namespace == ns && d.Repo == r.Name {
					// A definition that cannot be parsed still ends the search: it is this repository's.
					if def, err := parseDefinition(d.Text); err == nil {
						r.Definition = def
					}
					break search
				}
			}
		}
	}
	names := make([]string, 0, len(repos))
	for n := range repos {
		names = append(names, n)
	}
	sort.Strings(names)
	out := State{Agents: agents}
	for _, n := range names {
		out.Repos = append(out.Repos, *repos[n])
	}
	return out
}
