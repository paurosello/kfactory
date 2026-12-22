package cluster

import (
	"cmp"
	"slices"

	"github.com/paurosello/kfactory/internal/runs"
)

const runWarning = "Run history unavailable. Check the KFactoryRun CRD and read permissions."

// A retained run can outlive the last Agent and even the repository registration.
func (s *Snapshot) setRuns(records []runs.Run) {
	known := map[string]bool{}
	for _, repo := range s.State.Repos {
		known[repo.Name] = true
	}
	for _, r := range records {
		if !known[r.Spec.Repository] {
			known[r.Spec.Repository] = true
			s.State.Repos = append(s.State.Repos, Repo{Name: r.Spec.Repository})
		}
	}
	slices.SortFunc(s.State.Repos, func(a, b Repo) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(records, func(a, b runs.Run) int {
		return cmp.Or(cmp.Compare(b.Status.LastTransitionAt, a.Status.LastTransitionAt), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	s.Runs = records
}
