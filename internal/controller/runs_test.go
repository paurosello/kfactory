package controller

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
)

type memoryRuns struct {
	Kube
	records map[string]runs.Run
	writes  int
	fail    bool
}

func (m *memoryRuns) ListRuns(repo string) ([]runs.Run, error) {
	return slices.Collect(maps.Values(m.records)), nil
}
func (m *memoryRuns) CreateRun(r runs.Run) (runs.Run, error) { m.records[r.Name] = r; return r, nil }
func (m *memoryRuns) UpdateRunStatus(r runs.Run) (runs.Run, error) {
	if m.fail {
		return r, errors.New("conflict")
	}
	m.writes++
	m.records[r.Name] = r
	return r, nil
}
func (m *memoryRuns) DeleteRun(r runs.Run) error { delete(m.records, r.Name); return nil }

func (m *memoryRuns) only(t *testing.T) runs.Run {
	t.Helper()
	if len(m.records) != 1 {
		t.Fatalf("expected one record: %+v", m.records)
	}
	return slices.Collect(maps.Values(m.records))[0]
}

func withRuns(h *harness) *memoryRuns {
	h.cfg.RunsEnabled = true
	h.cfg.RunsRetentionDays = 30
	m := &memoryRuns{Kube: h.world, records: map[string]runs.Run{}}
	h.ctrl.kube = m
	return m
}

func TestRunLifecycle(t *testing.T) {
	h := newHarness(t)
	m := withRuns(h)
	w := h.world
	n := w.newIssue("private title", "private details", "")
	w.verdicts[[2]string{"security", "1"}] = "changes"
	h.poll(1, 15)
	first := m.only(t)
	if first.Spec.Repository != repoName || first.Spec.Issue != n || first.Status.Stage != "gate" || first.Status.Title != "" {
		t.Fatal(first)
	}
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	pr := w.prForIssue(n)
	s := m.only(t).Status
	if s.Phase != "Ready" || s.Round != 2 || s.PullRequest != pr.Number || s.Head != pr.Head.SHA || s.Classification != "low" || s.Checks == nil || s.Checks.Passed == 0 || s.Reviews["security"] != "pass" || s.Decision == nil || s.Decision.Route != "shadow" || !s.Decision.Ready {
		t.Fatalf("ready: %+v", s)
	}
	writes := m.writes
	h.poll(2, 15)
	if m.writes != writes {
		t.Fatal("repeated status update for unchanged run")
	}
	// A merge closes the issue, then the status write fails. The next
	// controller has neither an open issue nor any Agents to guide it.
	stamp := iso(h.clock.t)
	pr.State, pr.MergedAt, w.items[n].State = "closed", &stamp, "closed"
	m.fail = true
	h.poll(1, 15)
	if len(w.agents) != 0 || m.only(t).Status.Phase != "Ready" {
		t.Fatal("observer failure changed cleanup")
	}
	m.fail = false
	h.ctrl = h.newController()
	h.ctrl.kube = m
	h.poll(1, 15)
	final := m.only(t)
	if final.Name != first.Name || final.Status.Phase != "Merged" || final.Status.CompletedAt == "" || final.Status.StartedAt != first.Status.StartedAt || final.Status.Reviews["security"] != "pass" {
		t.Fatal(final)
	}
	h.poll(1, 31*86400)
	if len(m.records) != 0 {
		t.Fatal("expired run remains")
	}
}

func TestRunPauseAndRecovery(t *testing.T) {
	h := newHarness(t)
	m := withRuns(h)
	h.cfg.RunsIncludeTitles = true
	w := h.world
	n := w.newIssue("short title", "", "")
	w.specScript = []string{"ask", "accept"}
	h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-info") }, 15)
	h.poll(2, 15)
	if s := m.only(t).Status; s.Phase != "NeedsInput" || s.Title != "short title" {
		t.Fatal(s)
	}
	w.removeLabel(n, "kfactory")
	h.poll(1, 31*86400)
	if s := m.only(t).Status; s.Phase != "Paused" || s.CompletedAt != "" {
		t.Fatal(s)
	}
	w.items[n].State = "closed"
	h.poll(1, 15)
	if s := m.only(t).Status; s.Phase != "Closed" || s.CompletedAt == "" {
		t.Fatal(s)
	}
}

func TestRunNewHead(t *testing.T) {
	d := routedDef(t)
	v := baseView(d)
	v.PR = prv()
	old := runs.Status{Phase: "NeedsHuman", FirstHandoffAt: iso(now0), Head: "old", Reviews: map[string]string{"security": "pass"}, Classification: "low", Decision: &runs.Decision{Route: "automatic", Ready: true}}
	s := observedStatus(old, v, nextStep(v))
	if s.Head != v.PR.Head || s.Classification != "" || s.Decision != nil || s.Reviews != nil || s.Phase != "Running" || s.Stage != "route" || s.FirstHandoffAt == "" {
		t.Fatal(s)
	}
}

func TestRunSuccessfulAutomaticMerge(t *testing.T) {
	h := newHarness(t, "low")
	m := withRuns(h)
	n := h.world.newIssue("", "", "")
	h.pollUntil(func() bool { return len(h.world.merges) > 0 }, 15)
	h.poll(3, 15)
	s := m.only(t).Status
	if s.Phase != "Merged" || s.Decision == nil || s.Decision.Route != "automatic" {
		t.Fatalf("issue %d %+v", n, s)
	}
}

func TestRunMergeRefusalAndCleanup(t *testing.T) {
	h := newHarness(t, "low")
	m := withRuns(h)
	w := h.world
	n := w.newIssue("", "", "")
	w.mergeAnswer = &struct {
		status int
		body   map[string]any
	}{405, map[string]any{"message": "refused"}}
	h.pollUntil(func() bool { return len(w.merges) > 0 }, 15)
	h.poll(3, 15)
	s := m.only(t).Status
	if s.Decision == nil || s.Decision.Route != "automatic" || s.Phase != "Ready" || len(w.merges) != 1 {
		t.Fatal(s)
	}
	pr := w.prForIssue(n)
	pr.State = "closed"
	h.poll(3, 15)
	if m.only(t).Status.Phase != "Closed" || len(w.merges) != 1 {
		t.Fatal(m.records)
	}
	p := h.ctrl.startRuns()
	// Repeated cleanup attempts may still see Agents after finalization.
	p.observe(ghIssue{Number: n}, View{PR: &PRView{Number: pr.Number, State: "closed"}, AgentCount: 1}, Step{Action: actionCleanup}, errors.New("cleanup"))
	p.observe(ghIssue{Number: n}, View{}, Step{}, errors.New("lookup"))
	m.only(t)
	h.poll(2, 31*86400)
	if len(m.records) != 0 {
		t.Fatal("expired run recreated")
	}
}

func TestRunOptions(t *testing.T) {
	env := map[string]string{"KFACTORY_NAMESPACE": "kf", "KFACTORY_REPOS": "example/shop", "KFACTORY_KAGENT_URL": "http://k", "KFACTORY_REVIEW_BOT_LOGIN": "review", "KFACTORY_AUTHOR_APP_ID": "1", "KFACTORY_REVIEWER_APP_ID": "2", "KFACTORY_MERGER_APP_ID": "3"}
	read := func() (*Config, error) {
		return LoadConfig(func(key string) (string, bool) { v, ok := env[key]; return v, ok }, nil)
	}
	cfg, err := read()
	if err != nil || cfg.RunsEnabled || cfg.RunsIncludeTitles || cfg.RunsRetentionDays != 30 {
		t.Fatal("unexpected defaults", err)
	}
	for key, value := range map[string]string{"KFACTORY_RUNS_ENABLED": "sometimes", "KFACTORY_RUNS_RETENTION_DAYS": "3651", "KFACTORY_RUNS_INCLUDE_TITLES": "1"} {
		env[key] = value
		if _, err := read(); err == nil {
			t.Errorf("accepted invalid %s", key)
		}
		delete(env, key)
	}
}
