package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/cluster"
	"github.com/paurosello/kfactory/internal/runs"
)

func TestSubIssueProjection(t *testing.T) {
	run := runs.Run{Spec: runs.Spec{Repository: "example/shop", Issue: 14}, Status: runs.Status{
		Phase: "Waiting", Reason: "WaitingForDependencies", Parent: 12, WaitsFor: []int{13, 15}}}
	run.Name = "shop-14"
	d := dashboard{}
	d.update(cluster.Snapshot{Runs: []runs.Run{run}}, "")
	data, err := json.Marshal(d)
	if err != nil || !strings.Contains(string(data), `"parent":12,"waitsFor":[13,15]`) {
		t.Fatalf("sub-issue fields: %s %v", data, err)
	}
}

func TestRunProjection(t *testing.T) {
	const repo = "example/shop"
	active := runs.Run{Spec: runs.Spec{Repository: repo, Issue: 12}, Status: runs.Status{Phase: "NeedsHuman", Head: "abcdef1", PullRequest: 16, Round: 3, LastTransitionAt: "2026-03-03T11:00:00Z"}}
	active.Name = "shop-active"
	active.Annotations = map[string]string{"debug": "private-annotation"}
	merged := runs.Run{Spec: active.Spec, Status: runs.Status{Phase: "Merged", PullRequest: 13, LastTransitionAt: "2026-03-02T18:00:00Z"}}
	merged.Name = "shop-merged"
	archived := merged
	archived.Name = "old-merged"
	archived.Spec.Repository = "example/old"
	s := cluster.Snapshot{Runs: []runs.Run{merged, active, archived}, State: cluster.State{
		Repos:  []cluster.Repo{{Name: repo, Agents: []int{0}}},
		Agents: []cluster.Agent{{Issue: &active.Spec.Issue, Name: "old-reviewer", Head: "1234567"}},
	}}
	d := dashboard{}
	d.update(s, "")
	if len(d.Repos) != 2 || len(d.Repos[1].Issues) != 0 || len(d.Repos[1].Runs) != 1 {
		t.Fatalf("retained records: %+v", d.Repos)
	}
	r := d.Repos[0]
	if len(r.Runs) != 2 || r.Runs[0].ID != active.Name || len(r.Issues) != 1 {
		t.Fatalf("unexpected runs: %+v", r)
	}
	i := r.Issues[0]
	if i.RunID != active.Name || i.PRURL != "https://github.com/example/shop/pull/16" || i.Head != "abcdef1" || i.Round != "3" {
		t.Fatalf("live issue: %+v", i)
	}
	data, err := json.Marshal(d)
	if err != nil || strings.Contains(string(data), "private-annotation") {
		t.Fatal("unexpected dashboard data", err)
	}
	s.State = cluster.State{}
	d.update(s, "")
	if len(d.Repos) != 2 || len(d.Repos[1].Issues) != 1 || d.Repos[1].Issues[0].RunID != active.Name {
		t.Fatal("lost active run without Agent")
	}
	s.Runs = nil
	s.RunsError = "private-error"
	s.State.Repos = []cluster.Repo{{Name: repo}}
	d.update(s, "")
	data, _ = json.Marshal(d)
	if d.Status != "live" || !d.RunsUnavailable || strings.Contains(string(data), "private-error") {
		t.Fatal("unavailable runs should not block live data or expose errors")
	}
}
