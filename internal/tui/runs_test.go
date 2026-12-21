package tui

import (
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
)

func TestRetainedRunWithoutAgents(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	snap := Snapshot{Context: "one"}
	snap.setRuns([]runs.Run{{Spec: runs.Spec{Repository: "example/shop", Issue: 42}, Status: runs.Status{Phase: "Merged", PullRequest: 57, Round: 2, Title: "title\ncontrol\x1b[2J"}}})
	m.apply(snap)
	press(m, "3")
	mustContain(t, view(m), "[3 Runs]", "Issue #42", "PR #57", "Merged", "round 2", "title control [2J")
	snap.RunsError = runWarning
	m.apply(snap)
	mustContain(t, view(m), "Run history unavailable")
}
