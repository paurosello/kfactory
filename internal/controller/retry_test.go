package controller

import (
	"strconv"
	"testing"
)

// A person retries a failed step by deleting its Agent and then removing the needsHuman label.
func TestDeletingAFailedAgentRetriesItsStep(t *testing.T) {
	cases := []struct {
		name, role, round string // round: of the author's turn or of the reviewed head, "" for any
		prepare           func(w *world)
	}{
		{"gate", "spec-gate", "", nil},
		{"author, round 1", "author", "1", nil},
		{"author, round 2", "author", "2", func(w *world) { w.verdicts[[2]string{"security", "1"}] = "changes" }},
		{"author, conflict round", "author", "2", func(w *world) { w.baseConflict, w.behindBy = true, 1 }},
		{"router", "router", "", nil},
		{"reviewer", "security", "", nil},
		{"both reviewers", "reviewers", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "low") // conflict rounds need a class that can merge automatically
			w := h.world
			broken := true
			act := w.act
			w.act = func(agent, text string) {
				a := w.agents[agent]
				role := str(labelsOf(a)[lRole])
				is := role == tc.role || tc.role == "reviewers" && labelsOf(a)[lKind] == "reviewer"
				if broken && is && (tc.round == "" || str(notesOf(a)[aRound]) == tc.round) {
					return // the turn ends with no effect
				}
				act(agent, text)
			}
			if tc.prepare != nil {
				tc.prepare(w)
			}
			n := w.newIssue("", "", "")
			h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") }, 200)
			var failed []string
			for name, a := range w.agents {
				if notesOf(a)[aPhase] == phaseFailed {
					failed = append(failed, name)
				}
			}
			if want := map[bool]int{true: 2, false: 1}[tc.role == "reviewers"]; len(failed) != want {
				t.Fatalf("failed Agents: %v, want %d", failed, want)
			}
			broken = false
			for _, name := range failed {
				if err := w.DeleteAgent(name); err != nil {
					t.Fatal(err)
				}
			}
			h.poll(3, 15)
			for _, name := range failed {
				if w.agents[name] != nil {
					t.Fatal("the label still holds the issue")
				}
			}
			w.removeLabel(n, "kfactory:needs-human")
			h.pollUntil(func() bool {
				if pr := w.prForIssue(n); pr != nil {
					if s := w.latest(pr.Head.SHA)[cDecision]; s != nil && s.State == "success" {
						return true
					}
				}
				return w.hasLabel(n, "kfactory:needs-human")
			}, 200)
			if w.hasLabel(n, "kfactory:needs-human") {
				t.Fatal("handed to a person again")
			}
			if got := prRound(w.prCommitsOf(w.prForIssue(n).Number)); tc.round != "" && strconv.Itoa(got) != tc.round {
				t.Errorf("the retry changed the round: %d, want %s", got, tc.round)
			}
		})
	}
}
