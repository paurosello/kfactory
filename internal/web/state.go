package web

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/runs"
	"github.com/paurosello/kfactory/internal/tui"
)

// Only expose the fields used for display. In particular, keep prompts, errors,
// task IDs, and the rest of the Kubernetes objects out of the browser.
type dashboard struct {
	RunsUnavailable bool         `json:"runsUnavailable"`
	Context         string       `json:"context"`
	Namespace       string       `json:"namespace"`
	Status          string       `json:"status"`
	At              int64        `json:"at"`
	Repos           []repository `json:"repos"`
	Events          []event      `json:"events"`
}
type repository struct {
	Runs   []runSummary `json:"runs"`
	Name   string       `json:"name"`
	URL    string       `json:"url"`
	Roles  []role       `json:"roles"`
	Issues []*issue     `json:"issues"`
}
type runSummary struct {
	ID    string `json:"id"`
	Issue int    `json:"issue"`
	runs.Status
}
type role struct {
	Role string `json:"role"`
	Kind string `json:"kind"`
}
type issue struct {
	Number      int     `json:"number"`
	PR          int     `json:"pr"`
	IssueURL    string  `json:"issueUrl"`
	PRURL       string  `json:"prUrl"`
	Head        string  `json:"head"`
	CommitURL   string  `json:"commitUrl"`
	Round       string  `json:"round"`
	Agents      []agent `json:"agents"`
	RunID       string  `json:"runId,omitempty"`
	headCreated string
}
type agent struct {
	Head     string `json:"head,omitempty"`
	AgentURL string `json:"agentUrl"`
	role
	Name       string `json:"name"`
	Phase      string `json:"phase"`
	Since      string `json:"since"`
	Attempt    string `json:"attempt"`
	Model      string `json:"model"`
	SessionURL string `json:"sessionUrl"`
}
type event struct {
	At         int64  `json:"at"`
	Repo       string `json:"repo"`
	Issue      int    `json:"issue"`
	Role       string `json:"role"`
	Message    string `json:"message"`
	Phase      string `json:"phase"`
	SessionURL string `json:"sessionUrl"`
}

var (
	repoPath   = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
	commitHash = regexp.MustCompile(`^[a-fA-F0-9]{7,64}$`)
	sessionID  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

func project(r tui.Repo, cluster tui.Cluster, base string, history []runSummary) repository {
	out := repository{Name: r.Name, Runs: history, Roles: []role{}, Issues: []*issue{}}
	if repoPath.MatchString(r.Name) {
		out.URL = "https://github.com/" + r.Name
	}
	if r.Definition != nil && r.Definition.Definition != nil {
		d := r.Definition.Definition
		for _, s := range []role{{d.Gate, "gate"}, {d.Author, "author"}, {d.Route, "router"}} {
			if s.Role != "" {
				out.Roles = append(out.Roles, s)
			}
		}
		for _, name := range d.Review {
			out.Roles = append(out.Roles, role{name, "reviewer"})
		}
	}
	groups := map[int]*issue{}
	for _, idx := range r.Agents {
		a := cluster.Agents[idx]
		n := 0
		if a.Issue != nil {
			n = *a.Issue
		}
		i := groups[n]
		if i == nil {
			i = &issue{Number: n}
			groups[n] = i
			out.Issues = append(out.Issues, i)
		}
		if a.PR != nil && *a.PR > 0 && (i.PR == 0 || a.Kind == "author") {
			i.PR = *a.PR
		}
		if a.Kind == "author" {
			i.Round = a.Round
		}
		// A new review can briefly coexist with Agents for a previous head.
		if commitHash.MatchString(a.Head) && (i.Head == "" || a.Created > i.headCreated) {
			i.Head, i.headCreated = a.Head, a.Created
		}
		view := agent{Head: a.Head, role: role{a.Role, a.Kind}, Name: a.Name, Phase: a.Phase, Since: a.PhaseSince, Attempt: a.Attempt, Model: a.ModelConfig}
		if base != "" && sessionID.MatchString(a.Namespace) && sessionID.MatchString(a.Name) {
			view.AgentURL = strings.TrimRight(base, "/") + "/agents/" + a.Namespace + "/" + a.Name
		}
		if base != "" && sessionID.MatchString(a.SessionID) {
			view.SessionURL = strings.TrimRight(base, "/") + "/agents/" + a.SessionID + "/conversation"
		}
		i.Agents = append(i.Agents, view)
	}
	// Include active runs even before the first Agent, and prefer the
	// controller's current head to one inferred from transient Agent objects.
	for _, run := range history {
		if run.CompletedAt != "" || run.Phase == "Closed" || run.Phase == "Merged" {
			continue
		}
		i := groups[run.Issue]
		if i == nil {
			i = &issue{Number: run.Issue, Agents: []agent{}}
			groups[i.Number] = i
			out.Issues = append(out.Issues, i)
		}
		if i.RunID != "" {
			continue
		}
		i.RunID = run.ID
		if run.PullRequest > 0 {
			i.PR = run.PullRequest
		}
		if commitHash.MatchString(run.Head) {
			i.Head = run.Head
		}
		if run.Round > 0 {
			i.Round = fmt.Sprint(run.Round)
		}
	}
	for _, i := range out.Issues {
		if i.Number > 0 && out.URL != "" {
			i.IssueURL = fmt.Sprintf("%s/issues/%d", out.URL, i.Number)
		}
		if out.URL != "" && i.PR > 0 {
			i.PRURL = fmt.Sprintf("%s/pull/%d", out.URL, i.PR)
		}
		if out.URL != "" && i.Head != "" {
			i.CommitURL = out.URL + "/commit/" + i.Head
		}
	}
	slices.SortFunc(out.Issues, func(a, b *issue) int { return cmp.Compare(b.Number, a.Number) })
	return out
}

const eventLimit = 200

type observation struct {
	Agent agent
	Repo  string
	Issue int
}

func (d *dashboard) update(s tui.Snapshot, base string) {
	if s.Err != "" {
		d.Status = "stale"
		return
	}
	first := d.At == 0
	before := map[string]observation{}
	for _, r := range d.Repos {
		for _, i := range r.Issues {
			for _, a := range i.Agents {
				before[a.Name] = observation{a, r.Name, i.Number}
			}
		}
	}
	d.Context, d.At, d.Status = s.Context, s.At, "live"
	d.Repos = []repository{}
	var changes []event
	d.RunsUnavailable = s.RunsError != ""
	grouped := map[string][]runSummary{}
	for _, run := range s.Runs {
		repo := run.Spec.Repository
		if !repoPath.MatchString(repo) || run.Spec.Issue <= 0 {
			continue
		}
		grouped[repo] = append(grouped[repo], runSummary{run.Name, run.Spec.Issue, run.Status})
	}
	for _, history := range grouped {
		slices.SortFunc(history, func(a, b runSummary) int {
			return cmp.Or(cmp.Compare(b.LastTransitionAt, a.LastTransitionAt), cmp.Compare(b.ID, a.ID))
		})
	}
	for _, repo := range s.Cluster.Repos {
		r := project(repo, s.Cluster, base, grouped[repo.Name])
		delete(grouped, repo.Name)
		d.Repos = append(d.Repos, r)
		for _, i := range r.Issues {
			for _, a := range i.Agents {
				prev, ok := before[a.Name]
				delete(before, a.Name)
				old := prev.Agent
				if ok && a.Phase == old.Phase && a.Since == old.Since && a.Attempt == old.Attempt && a.SessionURL == old.SessionURL {
					continue
				}
				at := s.At
				message := phaseMessage(a.Phase)
				if first {
					t, err := time.Parse(time.RFC3339, a.Since)
					if err != nil {
						continue
					}
					at = t.Unix()
				} else if ok && a.Phase == old.Phase && a.Since == old.Since {
					if a.Attempt != old.Attempt {
						message = "Attempt " + a.Attempt
					} else if a.SessionURL != "" {
						message = "Session linked"
					} else {
						message = "Session unlinked"
					}
				}
				changes = append(changes, event{at, r.Name, i.Number, a.Role, message, a.Phase, a.SessionURL})
			}
		}
	}
	// Keep retained records visible even when the installation has gone away.
	for _, name := range slices.Sorted(maps.Keys(grouped)) {
		d.Repos = append(d.Repos, project(tui.Repo{Name: name}, s.Cluster, base, grouped[name]))
	}
	for _, o := range before {
		changes = append(changes, event{s.At, o.Repo, o.Issue, o.Agent.Role, "Agent removed", "Removed", ""})
	}
	if len(changes) > 0 {
		slices.SortStableFunc(changes, func(a, b event) int { return cmp.Compare(b.At, a.At) })
		d.Events = append(changes, d.Events...)
		d.Events = d.Events[:min(eventLimit, len(d.Events))]
	}
}

func phaseMessage(phase string) string {
	switch phase {
	case "Pending":
		return "Waiting for readiness"
	case "Ready":
		return "Agent ready"
	case "SessionOpen":
		return "Session opened"
	case "TurnSent":
		return "Turn dispatched"
	case "Idle":
		return "Agent idle"
	case "Done":
		return "Agent finished"
	case "Failed":
		return "Agent failed"
	case "":
		return "Agent observed"
	default:
		return phase
	}
}
