package cluster

import (
	"slices"
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
)

func TestRetainedRunsAddTheirRepositoryAndSortNewestFirst(t *testing.T) {
	run := func(repo, name, at string) runs.Run {
		r := runs.Run{Spec: runs.Spec{Repository: repo}, Status: runs.Status{LastTransitionAt: at}}
		r.Name = name
		return r
	}
	snap := Snapshot{State: State{Repos: []Repo{{Name: "example/shop", Agents: []int{0}}}}}
	snap.setRuns([]runs.Run{
		run("example/shop", "old", "2026-03-01T00:00:00Z"),
		run("example/gone", "new", "2026-03-02T00:00:00Z"),
		run("example/gone", "also-old", "2026-03-01T00:00:00Z"),
	})
	var repos, names []string
	for _, r := range snap.State.Repos {
		repos = append(repos, r.Name)
	}
	for _, r := range snap.Runs {
		names = append(names, r.Name)
	}
	if !slices.Equal(repos, []string{"example/gone", "example/shop"}) || len(snap.State.Repos[1].Agents) != 1 {
		t.Fatalf("repos %+v", snap.State.Repos)
	}
	if !slices.Equal(names, []string{"new", "also-old", "old"}) {
		t.Fatalf("runs %v", names)
	}
}
