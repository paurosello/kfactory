package controller

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
	"github.com/paurosello/kfactory/internal/writepath"
)

func TestPlanFeature(t *testing.T) {
	open := func(n int, blocked ...int) PlanSub {
		s := PlanSub{Number: n, Open: true, Ready: true}
		for _, b := range blocked {
			s.Blocked = append(s.Blocked, PlanBlocker{Number: b, Open: true})
		}
		return s
	}
	with := func(s PlanSub, change func(*PlanSub)) PlanSub { change(&s); return s }
	merged := func(s PlanSub) PlanSub { return with(s, func(s *PlanSub) { s.Merged = true }) }
	working := func(s PlanSub) PlanSub { return with(s, func(s *PlanSub) { s.Working = true }) }
	person := func(s PlanSub) PlanSub { return with(s, func(s *PlanSub) { s.Person = true }) }
	closed := PlanSub{Number: 2, Ready: true}
	dropped := PlanSub{Number: 2, Dropped: true}
	for _, tc := range []struct {
		name     string
		subs     []PlanSub
		parallel int
		start    []int
		remains  []int
		invalid  string
	}{
		{"free places go by number", []PlanSub{open(4), open(2), open(3)}, 2, []int{2, 3}, []int{2, 3, 4}, ""},
		{"a place in use", []PlanSub{working(open(2)), open(3), open(4)}, 2, []int{3}, []int{2, 3, 4}, ""},
		{"with a person gives its place back", []PlanSub{person(working(open(2))), open(3), open(4)}, 1, []int{3}, []int{2, 3, 4}, ""},
		{"only what waits for it stops", []PlanSub{person(open(2)), open(3, 2), open(4)}, 3, []int{4}, []int{2, 3, 4}, ""},
		{"not ready takes no place", []PlanSub{with(open(2), func(s *PlanSub) { s.Ready = false }), open(3)}, 1, []int{3}, []int{2, 3}, ""},
		{"blocked", []PlanSub{open(2), open(3, 2)}, 3, []int{2}, []int{2, 3}, ""},
		{"blocker merged", []PlanSub{merged(open(2)), open(3, 2)}, 3, []int{3}, []int{3}, ""},
		{"blocker closed as completed", []PlanSub{closed, open(3, 2)}, 3, []int{3}, []int{3}, ""},
		{"open blocker outside the plan", []PlanSub{open(3, 9)}, 3, nil, []int{3}, ""},
		{"closed blocker outside the plan", []PlanSub{with(open(3), func(s *PlanSub) { s.Blocked = []PlanBlocker{{Number: 9}} })}, 3, []int{3}, []int{3}, ""},
		{"dropped", []PlanSub{dropped, open(3)}, 3, []int{3}, []int{3}, ""},
		{"dropped and still needed", []PlanSub{dropped, open(3, 2), open(4)}, 3, nil, []int{3, 4}, "#2 was closed without being done, and the sub-issue #3 is blocked by it"},
		{"dropped after its merge", []PlanSub{with(dropped, func(s *PlanSub) { s.Merged = true }), open(3, 2)}, 3, []int{3}, []int{3}, ""},
		{"cycle", []PlanSub{open(2, 4), open(3, 2), open(4, 3), open(5)}, 3, nil, []int{2, 3, 4, 5}, "sub-issues block each other: #2, #4, #3"},
		{"blocked by the parent", []PlanSub{open(2, 1)}, 3, nil, []int{2}, "blocked by its own parent"},
		{"sub-issue of a sub-issue", []PlanSub{with(open(2), func(s *PlanSub) { s.Subs = 1 })}, 3, nil, []int{2}, "#2 has sub-issues of its own"},
		{"in another repository", []PlanSub{open(2), with(open(3), func(s *PlanSub) { s.Repo = "o/else" })}, 3, nil, []int{2}, "o/else#3 is in another repository"},
		{"blocker in another repository", []PlanSub{with(open(2), func(s *PlanSub) { s.Blocked = []PlanBlocker{{Number: 9, Repo: "o/else"}} })}, 3, nil, []int{2}, "blocked by o/else#9"},
		{"all done", []PlanSub{merged(open(2)), merged(PlanSub{Number: 3})}, 3, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := planFeature(1, tc.subs, tc.parallel)
			var start []int
			for _, s := range tc.subs {
				if p.Start[s.Number] {
					start = append(start, s.Number)
				}
			}
			slices.Sort(start)
			if !reflect.DeepEqual(start, tc.start) || !reflect.DeepEqual(p.Remaining, tc.remains) {
				t.Errorf("start %v, remaining %v", start, p.Remaining)
			}
			if (tc.invalid == "") != (p.Invalid == "") || !strings.Contains(p.Invalid, tc.invalid) {
				t.Errorf("invalid %q, want %q", p.Invalid, tc.invalid)
			}
		})
	}
}

// featureOn is a harness with feature branches on, in the install and in the repository.
func featureOn(t *testing.T, parallel int, auto ...string) *harness {
	h := newHarness(t, auto...)
	h.cfg.FeaturesEnabled = true
	key := [2]string{".kfactory/factory.yaml", h.world.branches["main"]}
	h.world.contents[key] += fmt.Sprintf("\nfeatures:\n  parallel: %d\n", parallel)
	h.ctrl = h.newController()
	return h
}

// lockedWorld lets several issue workers use the one world: one call at a time.
type lockedWorld struct {
	*world
	mu sync.Mutex
}

func (h *harness) concurrent(workers int) {
	h.cfg.IssueWorkers = workers
	h.locked = &lockedWorld{world: h.world}
	h.ctrl = h.newController()
}

func (l *lockedWorld) RoundTrip(req *http.Request) (*http.Response, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.world.RoundTrip(req)
}

func (l *lockedWorld) ListAgents() ([]map[string]any, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.world.ListAgents()
}

func (l *lockedWorld) CreateAgent(body map[string]any) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.world.CreateAgent(body)
}

func (l *lockedWorld) PatchAgent(name string, labels, notes, spec map[string]any) (map[string]any, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.world.PatchAgent(name, labels, notes, spec)
}

func (l *lockedWorld) DeleteAgent(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.world.DeleteAgent(name)
}

func (w *world) closed(n int) bool { return w.items[n].State == "closed" }

func (w *world) agentOf(kind string, n int) map[string]any {
	for _, a := range w.agentsBy(lKind, kind) {
		if labelsOf(a)[lIssue] == fmt.Sprint(n) {
			return a
		}
	}
	return nil
}

func checkoutOf(a map[string]any) string { return deref(firstWorkspaceRef(a)) }

func (h *harness) noTurnErrors() {
	h.t.Helper()
	for _, l := range h.logs {
		if strings.Contains(l, "step failed") || strings.Contains(l, "tick error") {
			h.t.Error(l)
		}
	}
}

// A -> B, C -> D -> the feature's own pull request, with the controller restarted in the middle.
func TestFeatureEndToEnd(t *testing.T) {
	for _, workers := range []int{1, 4} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) { featureEndToEnd(t, workers) })
	}
}

func featureEndToEnd(t *testing.T, workers int) {
	h := featureOn(t, 2)
	if workers > 1 {
		h.concurrent(workers)
	}
	w := h.world
	parent := w.newIssue("Greet everyone", "", "")
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B", a)
	cc := w.newSub(parent, "C", a)
	d := w.newSub(parent, "D", b, cc)
	w.routes[b] = "class=normal"
	branch := issueBranch(parent)
	made := map[string]map[string]any{}
	restarted := false
	h.pollUntil(func() bool {
		for name, agent := range w.agents {
			made[name] = agent
			// nothing starts before what it is blocked by is done
			if labelsOf(agent)[lKind] == "author" {
				switch labelsOf(agent)[lIssue] {
				case fmt.Sprint(b), fmt.Sprint(cc):
					if !w.closed(a) {
						t.Fatal("B or C started before A was closed")
					}
				case fmt.Sprint(d):
					if !w.closed(b) || !w.closed(cc) {
						t.Fatal("D started before B and C were closed")
					}
				case fmt.Sprint(parent):
					t.Fatal("the parent got an author")
				}
			}
		}
		if w.closed(a) && !restarted {
			restarted = true
			h.ctrl = h.newController()
		}
		return w.gateOn(parent)
	}, 15)
	if !restarted {
		t.Fatal("no restart")
	}
	for _, s := range []int{a, b, cc, d} {
		if !w.closed(s) || w.items[s].Reason != "completed" || w.hasLabel(s, "kfactory") {
			t.Errorf("#%d: %+v", s, w.items[s])
		}
		pr := w.prForIssue(s)
		if pr.Base.Ref != branch || pr.MergedAt == nil {
			t.Errorf("#%d: %+v", s, pr)
		}
	}
	if w.closed(parent) {
		t.Error("the parent closed without its pull request")
	}
	final := w.prForIssue(parent)
	head := w.prCommits[final.Number][len(w.prCommits[final.Number])-1]
	if final.Base.Ref != "main" || final.Title != "Greet everyone" || !strings.HasSuffix(final.Body, fmt.Sprintf("Closes #%d", parent)) ||
		writepath.FeatureHead(final.Body) != head || final.Draft {
		t.Errorf("%+v", final)
	}
	for _, s := range []int{a, b, cc, d} {
		if !strings.Contains(final.Body, fmt.Sprintf("\n- #%d\n", s)) {
			t.Errorf("#%d is not listed: %s", s, final.Body)
		}
	}
	if len(w.prCommits[final.Number]) != 4 {
		t.Errorf("%d commits", len(w.prCommits[final.Number]))
	}
	for _, sha := range w.prCommits[final.Number] {
		if m := w.commits[sha].Commit.Message; commitRound(m) != 0 || !strings.Contains(m, fmt.Sprintf("Part of: #%d", parent)) {
			t.Errorf("%q", m)
		}
	}
	// the router said low; B was normal, so a person merges
	if got := w.latest(final.Head.SHA)[cDecision].Description; got != "ready: normal, automatic (shadow)" {
		t.Error(got)
	}
	if !strings.Contains(w.bundle(final.Number), "Raised from low") {
		t.Error("the bundle does not say why the class is normal")
	}
	if !reflect.DeepEqual(w.requested[final.Number], []string{"alice"}) {
		t.Error(w.requested)
	}
	// every Agent says where it belongs, and a sub-issue's work starts from the feature branch
	for name, agent := range made {
		if labelsOf(agent)[lIssue] == fmt.Sprint(parent) {
			if notesOf(agent)[aFeature] != "true" || notesOf(agent)[aBase] != nil {
				t.Errorf("%s: %v", name, notesOf(agent))
			}
		} else if notesOf(agent)[aBase] != branch || notesOf(agent)[aFeature] != nil {
			t.Errorf("%s: %v", name, notesOf(agent))
		}
		if labelsOf(agent)[lKind] == "author" && labelsOf(agent)[lIssue] != fmt.Sprint(a) && checkoutOf(agent) == w.branches["main"] {
			t.Errorf("%s started from the default branch", name)
		}
	}
	h.noTurnErrors()
	h.assertNoTurnTwice()
	h.assertMergerTokenOnlyForGateApprovalMerge()
}

func TestFeatureSubIssueWithAPerson(t *testing.T) {
	h := featureOn(t, 1)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B", a)
	other := w.newSub(parent, "C")
	w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
	w.authorScript[2] = []string{"decline"}
	h.pollUntil(func() bool { return w.hasLabel(a, "kfactory:needs-human") }, 15)
	w.verdicts = map[[2]string]string{}
	h.pollUntil(func() bool { return w.closed(other) }, 15)
	h.poll(5, 15)
	if w.agentOf("author", b) != nil || w.prForIssue(b) != nil {
		t.Error("B started although A is not done")
	}
	notes := w.commentsWhere(parent, strings.HasPrefix, subNoteHeading)
	if len(notes) != 1 || !strings.Contains(notes[0].Body, fmt.Sprintf("#%d is with a person", a)) ||
		!strings.Contains(notes[0].Body, fmt.Sprintf("What waits for it stops: #%d.", b)) {
		t.Fatalf("%+v", notes)
	}
	if w.hasLabel(parent, "kfactory:needs-human") {
		t.Error("the parent went to a person too")
	}
	if !reflect.DeepEqual(w.requested[w.prForIssue(a).Number], []string{"alice"}) {
		t.Error("no review asked of the person who labelled the parent")
	}
	// The person merges by hand, with GitHub's message: that is done too, and rounds do not carry over.
	w.mergeInto(w.prForIssue(a), "A (#9)\n\n* Round 3\n\nKfactory-Round: 3")
	h.ctrl = h.newController()
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if !w.closed(a) || !w.closed(b) || len(w.commentsWhere(parent, strings.HasPrefix, subNoteHeading)) != 1 {
		t.Error("A was not taken as done")
	}
	if got := w.bundle(w.prForIssue(parent).Number); !strings.Contains(got, "Sub-issues, merged before this pull request: 3 commit(s)") {
		t.Error(got)
	}
}

func TestFeatureDroppedSubIssue(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B", a)
	w.newSub(parent, "C")
	w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "author-") }
	h.pollUntil(func() bool { return w.agentOf("author", a) != nil }, 15)
	w.items[a].State, w.items[a].Reason = "closed", "not_planned"
	h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-human") }, 15)
	if len(w.commentsWhere(parent, strings.Contains, fmt.Sprintf("the sub-issue #%d is blocked by it", b))) != 1 {
		t.Error("no reason on the parent")
	}
	// the person drops the dependency
	w.release(true)
	w.blockedBy[b] = nil
	w.removeLabel(parent, "kfactory:needs-human")
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if body := w.prForIssue(parent).Body; strings.Contains(body, fmt.Sprintf("- #%d\n", a)) || !strings.Contains(body, fmt.Sprintf("- #%d\n", b)) {
		t.Error(body)
	}
}

func TestFeatureLateSubIssues(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.prForIssue(a) != nil }, 15)
	b := w.newSub(parent, "B") // joins: the feature has no pull request yet
	h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
	if !w.closed(b) {
		t.Fatal("a sub-issue added in time was left out")
	}
	late := w.newSub(parent, "Late")
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	h.poll(5, 15)
	if w.agentOf("gate", late) != nil || w.closed(late) {
		t.Error("a sub-issue added after the feature's pull request was started")
	}
}

func TestFeatureInvalidPlans(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(w *world, a, b int)
		reason string
	}{
		"cycle":      {func(w *world, a, b int) { w.blockedBy[a] = []int{b} }, "block each other"},
		"nested":     {func(w *world, a, b int) { w.newSub(a, "deeper") }, "sub-issues of its own"},
		"other repo": {func(w *world, a, b int) { w.elsewhere[b] = "o/else" }, "in another repository"},
		"blocker repo": {func(w *world, a, b int) {
			w.elsewhere[w.newSub(0, "x")] = "o/else"
			w.blockedBy[a] = []int{w.nextNumber - 1}
		}, "blocked by o/else#"},
	} {
		t.Run(name, func(t *testing.T) {
			h := featureOn(t, 2)
			w := h.world
			parent := w.newIssue("P", "", "")
			a := w.newSub(parent, "A")
			b := w.newSub(parent, "B", a)
			tc.change(w, a, b)
			h.poll(20, 15)
			if !w.hasLabel(parent, "kfactory:needs-human") || len(w.commentsWhere(parent, strings.Contains, tc.reason)) != 1 {
				t.Errorf("%v", w.comments[parent])
			}
			if len(w.sends) != 0 {
				t.Errorf("something started: %v", w.sends)
			}
			if _, ok := w.branches[issueBranch(parent)]; ok {
				t.Error("a branch was made")
			}
		})
	}
}

// Two sub-issues in the same file: the second to finish gets the existing conflict round, against
// the feature branch.
func TestFeatureSubIssuesConflict(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a, b := w.newSub(parent, "A"), w.newSub(parent, "B")
	w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if pa := w.prForIssue(a); method == "PUT" && pa != nil && strings.HasSuffix(p, fmt.Sprintf("/pulls/%d/merge", pa.Number)) {
			w.prForIssue(b).conflict = true
		}
		return 0, nil, false
	}
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	pb := w.prForIssue(b)
	resolved := false
	for _, s := range w.turns("author") {
		resolved = resolved || strings.Contains(s.text, "Resolve base branch conflicts")
	}
	if !resolved || prRound(w.prCommitsOf(pb.Number)) != 2 || len(w.updates) != 0 {
		t.Errorf("no conflict round: %v", w.turns("author"))
	}
	h.noTurnErrors()
}

func TestFeatureSubIssueBehindIsUpdated(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	w.newSub(parent, "A")
	b := w.newSub(parent, "B")
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if len(w.updates) != 1 || prRound(w.prCommitsOf(w.prForIssue(b).Number)) != 1 {
		t.Errorf("%v", w.updates)
	}
	if len(w.branchLog[issueBranch(parent)]) != 2 {
		t.Error(w.branchLog)
	}
}

func TestFeatureDefaultBranchMoves(t *testing.T) {
	setup := func(t *testing.T) (*harness, *world, int, *fItem) {
		h := featureOn(t, 2)
		w := h.world
		parent := w.newIssue("P", "", "")
		w.newSub(parent, "A")
		w.behindBy = 3 // from the start: nothing is brought in before the feature's pull request
		h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
		if len(w.updates) != 0 {
			t.Fatal("the default branch came in too early")
		}
		return h, w, parent, w.prForIssue(parent)
	}
	t.Run("brought in before the review", func(t *testing.T) {
		h, w, parent, pr := setup(t)
		first := pr.Head.SHA
		h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
		if len(w.updates) != 1 || w.latest(first)[cRoute] != nil || len(w.reviews[pr.Number]) != 2 {
			t.Errorf("%v %v", w.updates, w.latest(first))
		}
		// a person merges this one: it is not updated again when the default branch moves on
		w.behindBy = 1
		h.poll(5, 15)
		if len(w.updates) != 1 {
			t.Error("updated after its decision")
		}
	})
	t.Run("conflict", func(t *testing.T) {
		h, w, parent, pr := setup(t)
		pr.conflict = true
		h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
		agent := w.agentOf("author", parent)
		if prRound(ownCommits(w.prCommitsOf(pr.Number), writepath.FeatureHead(pr.Body))) != 2 || agent == nil || notesOf(agent)[aFeature] != "true" ||
			!strings.HasPrefix(str(notesOf(agent)[aTurnFor]), "resolve-2-") || len(w.updates) != 0 {
			t.Errorf("%v %v", w.updates, agent)
		}
	})
	t.Run("conflict declined", func(t *testing.T) {
		h, w, parent, pr := setup(t)
		pr.conflict = true
		w.authorScript[2] = []string{"decline"}
		h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-human") && w.gateOn(parent) }, 15)
		if len(w.commentsWhere(pr.Number, strings.Contains, "the author declined round 2")) == 0 {
			t.Errorf("%v", w.comments[pr.Number])
		}
	})
	t.Run("conflict over the round limit", func(t *testing.T) {
		h, w, parent, pr := setup(t)
		pr.conflict = true
		w.authorScript[2] = []string{"commit"}
		act := w.act
		w.act = func(agent, text string) { // every resolution is overtaken by another conflict
			act(agent, text)
			if strings.HasPrefix(agent, "author-") {
				pr.conflict, w.behindBy = true, 1
			}
		}
		h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-human") }, 15)
		if len(w.commentsWhere(pr.Number, strings.Contains, "round limit 3 reached (merge conflicts")) == 0 || w.gateOn(parent) == false {
			t.Errorf("%v", w.comments[pr.Number])
		}
	})
	t.Run("conflict at the finish", func(t *testing.T) {
		h, w, parent, pr := setup(t)
		w.behindBy = 0
		w.routes[parent] = "class=sensitive" // a person merges, and still gets a branch that merges
		act, once := w.act, true
		w.act = func(agent, text string) {
			act(agent, text)
			if once && strings.HasPrefix(agent, "security-") {
				once, pr.conflict, w.behindBy = false, true, 1
			}
		}
		h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
		if prRound(ownCommits(w.prCommitsOf(pr.Number), writepath.FeatureHead(pr.Body))) != 2 {
			t.Error("no conflict round")
		}
	})
}

// The rounds of the feature's own pull request start at 1 whatever the merged commits carry.
func TestFeatureFinalRounds(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "acceptance-tester-") }
	h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 1 }, 15)
	w.release(true)
	w.mergeInto(w.prForIssue(a), "A\n\nKfactory-Round: 3")
	w.ci[2] = map[string]string{"ci": "success", "security-scan": "success"}
	h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
	pr := w.prForIssue(parent)
	w.setStatus(pr.Head.SHA, "ci", "failure", "")
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	turns := w.turns("author")
	if last := turns[len(turns)-1]; !strings.HasPrefix(last.text, "Round 2.") {
		t.Errorf("%+v", last)
	}
	// a person merged A with its route low: the class stays the router's
	if got := w.latest(pr.Head.SHA)[cDecision].Description; got != "ready: low, automatic (shadow)" {
		t.Error(got)
	}
}

func TestFeatureFinalClass(t *testing.T) {
	run := func(t *testing.T, sub, final string, unreadable bool, auto ...string) (*world, int) {
		h := featureOn(t, 2, auto...)
		w := h.world
		parent := w.newIssue("P", "", "")
		a := w.newSub(parent, "A")
		w.routes[a], w.routes[parent] = "class="+sub, "class="+final
		h.pollUntil(func() bool { return w.closed(a) }, 15)
		if unreadable {
			w.latest(w.prForIssue(a).Head.SHA)[cRoute].Creator = fUser{"mallory", "User"}
		}
		h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
		return w, parent
	}
	for _, tc := range []struct {
		sub, final string
		unreadable bool
		want       string
	}{
		{"low", "low", false, "ready: low, automatic"},
		{"low", "low", true, "ready: normal, automatic (shadow)"},
		{"sensitive", "low", false, "ready: sensitive, automatic (shadow)"},
		{"normal", "sensitive", false, "ready: sensitive, automatic (shadow)"},
		{"low", "security-patch", false, "ready: security-patch, human"}, // no attestation
	} {
		w, parent := run(t, tc.sub, tc.final, tc.unreadable, "low")
		pr := w.prForIssue(parent)
		if got := w.latest(pr.Head.SHA)[cDecision].Description; got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
		if tc.want == "ready: low, automatic" && (pr.MergedAt == nil || !w.closed(parent)) {
			t.Error("not merged")
		}
	}
}

// Without a security reviewer a sub-issue goes to a person, as an automatic merge would.
func TestFeatureNeedsASecurityReviewer(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	key := [2]string{".kfactory/roles/security.yaml", w.branches["main"]}
	w.contents[key] = strings.Replace(w.contents[key], "security: true", "security: false", 1)
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.gateOn(a) }, 15)
	h.poll(5, 15)
	if len(w.merges) != 0 || len(w.commentsWhere(parent, strings.HasPrefix, subNoteHeading)) != 1 {
		t.Errorf("%v %v", w.merges, w.comments[parent])
	}
}

func TestFeaturePausesWithItsLabel(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B")
	w.addLabel(b, "kfactory") // labelled on its own too
	h.pollUntil(func() bool { return w.prForIssue(a) != nil && w.prForIssue(b) != nil }, 15)
	w.removeLabel(parent, "kfactory")
	sends := len(w.sends)
	h.poll(20, 15)
	if len(w.sends) != sends || len(w.merges) != 0 {
		t.Errorf("work went on: %d sends, %d merges", len(w.sends)-sends, len(w.merges))
	}
	w.addLabel(parent, "kfactory")
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if !w.closed(a) || !w.closed(b) {
		t.Error("not taken up again")
	}
}

func TestFeatureParentClosed(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.prForIssue(a) != nil }, 15)
	w.items[parent].State = "closed"
	h.poll(2, 15)
	if len(w.agents) != 0 {
		t.Error("Agents of a closed feature left")
	}
}

// An error reading one feature stays with it: neither its parent nor its sub-issues are taken for
// ordinary issues, and other issues go on.
func TestFeatureReadError(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	w.addLabel(a, "kfactory")
	plain := w.newIssue("Plain", "", "")
	down := true
	w.githubHook = func(_, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if down && strings.HasSuffix(p, "/sub_issues") {
			return 502, map[string]any{"message": "bad gateway"}, true
		}
		return 0, nil, false
	}
	h.pollUntil(func() bool { return w.gateOn(plain) }, 15)
	for _, kind := range []string{"gate", "author"} {
		if w.agentOf(kind, parent) != nil || w.agentOf(kind, a) != nil {
			t.Error("a feature that could not be read was started")
		}
	}
	if !h.hasLog("reading the sub-issues failed") {
		t.Error("nothing logged")
	}
	down = false
	h.clock.t += 600
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if !w.closed(a) || w.prForIssue(a).Base.Ref != issueBranch(parent) {
		t.Error("A was built as an ordinary issue")
	}
}

// The merge reached GitHub, and the controller stopped before it closed the sub-issue.
func TestFeatureRestartAfterMerge(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	fail := true
	w.githubHook = func(method, _ string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if fail && method == "PATCH" {
			return 500, map[string]any{"message": "down"}, true
		}
		return 0, nil, false
	}
	h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15) // merged, so it is done
	if w.closed(a) {
		t.Fatal("closed although GitHub failed")
	}
	fail = false
	h.ctrl = h.newController()
	h.pollUntil(func() bool { return w.closed(a) }, 15)
	if len(w.merges) != 1 {
		t.Errorf("%d merges", len(w.merges))
	}
	// a person opens it again: that is theirs, not closed a second time
	h.clock.t += 60
	w.items[a].State, w.items[a].Reason = "open", "reopened"
	w.events[a] = append(w.events[a], fEvent{Event: "reopened", At: w.stamp()})
	h.poll(5, 15)
	if w.closed(a) {
		t.Error("closed again")
	}
}

// A merge that was interrupted is never sent again: a person finishes it.
func TestFeatureInterruptedMerge(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	w.newSub(parent, "B", a)
	tried := 0
	w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if method == "PUT" && strings.HasSuffix(p, "/merge") {
			tried++
			return 502, map[string]any{"message": "bad gateway"}, true
		}
		return 0, nil, false
	}
	w.setStatus = func(sha, context, state, description string) {
		w.defaultSetStatus(sha, context, state, description)
	}
	h.pollUntil(func() bool { return tried == 1 }, 15)
	h.poll(20, 15)
	if tried != 1 || len(w.commentsWhere(parent, strings.HasPrefix, subNoteHeading)) != 1 {
		t.Errorf("%d attempts, %v", tried, w.comments[parent])
	}
	if !reflect.DeepEqual(w.requested[w.prForIssue(a).Number], []string{"alice"}) {
		t.Error("no review requested")
	}
}

func TestFeatureNothingMerged(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.agentOf("author", a) != nil }, 15)
	w.items[a].State, w.items[a].Reason = "closed", "completed"
	h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-human") }, 15)
	if len(w.commentsWhere(parent, strings.Contains, "none was merged")) != 1 || w.agentOf("author", parent) != nil {
		t.Error("no reason, or an author on the parent")
	}
}

// An issue whose sub-issues are all closed otherwise, or whose own work came first, is ordinary.
func TestFeatureOrdinaryParents(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	done := w.newIssue("Done elsewhere", "", "")
	w.items[w.newSub(done, "A")].State = "closed"
	started := w.newIssue("Started before", "", "")
	h.pollUntil(func() bool { return w.agentOf("author", started) != nil }, 15)
	late := w.newSub(started, "Late")
	h.pollUntil(func() bool { return w.gateOn(done) && w.gateOn(started) }, 15)
	for _, n := range []int{done, started} {
		if pr := w.prForIssue(n); writepath.FeatureHead(pr.Body) != "" || w.agentOf("author", n) == nil {
			t.Errorf("#%d was built as a feature", n)
		}
	}
	if w.agentOf("gate", late) != nil {
		t.Error("the late sub-issue was started")
	}
}

// With either setting off, sub-issues mean nothing and nothing about them is read.
func TestFeatureSettingsOff(t *testing.T) {
	calls := func(h *harness) ([][3]string, []string) {
		w := h.world
		parent := w.newIssue("P", "", "")
		w.newSub(parent, "A")
		h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
		h.poll(2, 15)
		var turns []string
		for _, s := range w.sends {
			turns = append(turns, s.agent+": "+s.text)
		}
		for _, a := range w.agents {
			if notesOf(a)[aBase] != nil || notesOf(a)[aFeature] != nil {
				t.Errorf("%v", notesOf(a))
			}
		}
		return w.ghCalls, turns
	}
	plain := newHarness(t)
	want, wantTurns := calls(plain)
	installOff := featureOn(t, 2)
	installOff.cfg.FeaturesEnabled = false
	repoOff := newHarness(t)
	repoOff.cfg.FeaturesEnabled = true
	for name, h := range map[string]*harness{"install": installOff, "repository": repoOff} {
		got, gotTurns := calls(h)
		if name == "install" { // one more controller was made: its token calls
			got = got[len(got)-len(want):]
		}
		if !reflect.DeepEqual(got[len(got)-40:], want[len(want)-40:]) || !reflect.DeepEqual(gotTurns, wantTurns) || len(got) != len(want) {
			t.Errorf("%s off: other calls or turns than without the setting", name)
		}
	}
	for _, c := range want {
		if strings.Contains(c[1], "sub_issues") || strings.Contains(c[1], "git/ref") {
			t.Error(c)
		}
	}
}

// Switched off in the middle, the parent is not built a second time as an ordinary issue, and a
// feature's open pull request keeps its rounds and at least the class normal.
func TestFeatureSwitchedOff(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.prForIssue(a) != nil }, 15)
	h.cfg.FeaturesEnabled = false
	h.poll(20, 15)
	if w.agentOf("author", parent) != nil || w.prForIssue(parent) != nil {
		t.Fatal("the parent was built as an ordinary issue")
	}
	h.cfg.FeaturesEnabled = true
	h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
	h.cfg.FeaturesEnabled = false
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if got := w.latest(w.prForIssue(parent).Head.SHA)[cDecision].Description; got != "ready: normal, automatic (shadow)" {
		t.Error(got)
	}
}

// A sub-issue whose pull request goes to the default branch is decided as any other one.
func TestFeatureSubIssueIntoTheDefaultBranch(t *testing.T) {
	v := readyView(routedDef(t), merged(green, map[string]StatusView{cRoute: st("success", "class=normal"),
		"kfactory/acceptance-tester": st("success", ""), "kfactory/security": st("success", "")}), withInputs(inputs))
	v.Sub = &SubView{Parent: 9, Base: "kfactory/issue-9"}
	if s := check(t, v, "finish"); s.Decision.Route != "automatic (shadow)" {
		t.Errorf("%+v", s.Decision)
	}
	if v.notes(nil)[aBase] != nil {
		t.Error("its Agents were given the feature branch")
	}
	v.PR.Base = "kfactory/issue-9"
	if s := check(t, v, "finish"); s.Decision.Route != "automatic" {
		t.Errorf("%+v", s.Decision)
	}
	v.Sub = nil // its parent is not in scope
	check(t, v, "wait", func(s Step) bool { return s.WaitCode == "TriggerRemoved" && strings.Contains(s.Reason, "#9") })
}

func TestSubIssueWaits(t *testing.T) {
	d := routedDef(t)
	for _, tc := range []struct {
		sub  SubView
		code string
		on   []int
	}{
		{SubView{Invalid: true}, "WaitingForParent", nil},
		{SubView{Hold: "the parent #9 is not ready yet", WaitsFor: []int{3}}, "WaitingForParent", nil},
		{SubView{WaitsFor: []int{3, 4}}, "WaitingForDependencies", []int{3, 4}},
		{SubView{}, "WaitingForSlot", nil},
	} {
		v := baseView(d, withIssue(ready))
		tc.sub.Parent, tc.sub.Base = 9, "kfactory/issue-9"
		v.Sub = &tc.sub
		s := check(t, v, "wait")
		if s.WaitCode != tc.code || !reflect.DeepEqual(s.WaitsFor, tc.on) {
			t.Errorf("%+v", s)
		}
		status := observedStatus(runs.Status{}, v, s)
		if status.Phase != "Waiting" || status.Reason != tc.code || status.Parent != 9 || !reflect.DeepEqual(status.WaitsFor, tc.on) {
			t.Errorf("%+v", status)
		}
		v.Sub.MayStart, v.Sub.Invalid, v.Sub.Hold, v.Sub.WaitsFor = true, false, "", nil
		check(t, v, "author_turn")
	}
	// the gate asks straight away, whatever the author waits for
	v := baseView(d)
	v.Sub = &SubView{Parent: 9, Base: "kfactory/issue-9", Hold: "not ready", WaitsFor: []int{3}}
	check(t, v, "spec_turn")
	v.Sub.Invalid = true
	check(t, v, "wait", func(s Step) bool { return s.WaitCode == "WaitingForParent" })
}

// Another sub-issue is merged between the view and the merge: this one is not merged unseen.
func TestFeatureMergeRace(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	raced := false
	w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		pr := w.prForIssue(a)
		if pr != nil && !raced && method == "GET" && strings.HasSuffix(p, fmt.Sprintf("/pulls/%d", pr.Number)) {
			raced = true // the read right before the merge
			w.branchLog[pr.Base.Ref] = append(w.branchLog[pr.Base.Ref], shaOf("other"))
			w.commits[shaOf("other")] = newCommit(shaOf("other"), "another one")
			w.branches[pr.Base.Ref] = shaOf("other")
		}
		return 0, nil, false
	}
	h.pollUntil(func() bool { return raced }, 15)
	if len(w.merges) != 0 {
		t.Fatal("merged behind its base")
	}
	h.pollUntil(func() bool { return w.closed(a) }, 15)
	if len(w.updates) != 1 {
		t.Error("not brought up to date")
	}
}

// noGate leaves the gate stage out of the definition.
func (h *harness) noGate() {
	w := h.world
	key := [2]string{".kfactory/factory.yaml", w.branches["main"]}
	w.contents[key] = strings.Replace(w.contents[key], "  - gate: spec-gate\n", "", 1)
	delete(w.contents, [2]string{".kfactory/roles/spec-gate.yaml", w.branches["main"]})
	h.ctrl = h.newController()
}

// A person points a sub-issue's pull request at the default branch. Its head holds a sensitive change that
// only the other sub-issue was reviewed for, so it goes to a person, whatever its own route says.
func TestFeaturePullPointedElsewhere(t *testing.T) {
	for _, mode := range []string{"in its feature", "labelled itself, parent paused", "features off", "at the last moment"} {
		t.Run(mode, func(t *testing.T) {
			h := featureOn(t, 1, "low")
			w := h.world
			parent := w.newIssue("P", "", "")
			a := w.newSub(parent, "A")
			b := w.newSub(parent, "B", a)
			w.routes[a] = "class=sensitive"
			h.pollUntil(func() bool { return w.closed(a) }, 15)
			merges := len(w.merges)
			if mode == "at the last moment" {
				w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
					if pr := w.prForIssue(b); pr != nil && method == "POST" && strings.HasSuffix(p, fmt.Sprintf("/pulls/%d/reviews", pr.Number)) {
						w.retarget(pr, "main") // between the approval and the merge
					}
					return 0, nil, false
				}
			} else {
				w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "acceptance-tester-") }
				h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 2 }, 15)
				w.retarget(w.prForIssue(b), "main")
				switch mode {
				case "labelled itself, parent paused":
					w.addLabel(b, "kfactory")
					w.removeLabel(parent, "kfactory")
				case "features off":
					w.addLabel(b, "kfactory")
					h.cfg.FeaturesEnabled = false
				}
				w.release(true)
			}
			h.poll(30, 15)
			pr := w.prForIssue(b)
			if pr.MergedAt != nil || len(w.merges) != merges || !w.gateOn(b) {
				t.Fatalf("merged into %s: %s", pr.Base.Ref, h.tail(5))
			}
			if mode != "at the last moment" && (!w.hasLabel(b, "kfactory:needs-human") ||
				len(w.commentsWhere(pr.Number, strings.Contains, fmt.Sprintf("the base branch of #%d was changed, now main", pr.Number))) == 0) {
				t.Error("nobody was told why")
			}
		})
	}
}

// A sub-issue is moved to another parent while its pull request into the first one's branch is open.
func TestFeatureSubIssueMoved(t *testing.T) {
	h := featureOn(t, 1, "low")
	w := h.world
	first := w.newIssue("P", "", "")
	a := w.newSub(first, "A")
	w.newSub(first, "B", a)
	w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "acceptance-tester-") }
	h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 1 }, 15)
	second := w.newIssue("Q", "", "")
	w.subs[first], w.subs[second] = w.subs[first][1:], []int{a}
	w.release(true)
	h.poll(30, 15)
	pr := w.prForIssue(a)
	if pr.MergedAt != nil || pr.Base.Ref != issueBranch(first) {
		t.Fatalf("merged into %s: %s", pr.Base.Ref, h.tail(5))
	}
	why := fmt.Sprintf("it is a sub-issue of #%d now, but its pull request goes into %s", second, issueBranch(first))
	if !w.hasLabel(a, "kfactory:needs-human") || len(w.commentsWhere(pr.Number, strings.Contains, why)) != 1 {
		t.Errorf("nobody was told why, or more than once: %s", h.tail(5))
	}
}

// The Agents, the links and the feature branch may all be gone when a sub-issue's pull request reaches the
// default branch, and it may be a second pull request from the same head, or have come back to its base.
func TestFeaturePullElsewhereWithoutATrace(t *testing.T) {
	for _, mode := range []string{"branch there", "branch deleted", "features off", "unlinked", "changed by GitHub",
		"second pull request", "events unreadable"} {
		t.Run(mode, func(t *testing.T) {
			h := featureOn(t, 1, "low")
			w := h.world
			parent := w.newIssue("P", "", "")
			a := w.newSub(parent, "A")
			b := w.newSub(parent, "B", a)
			w.routes[a] = "class=sensitive"
			w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "acceptance-tester-") && w.closed(a) }
			h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 2 }, 15)
			w.items[parent].State = "closed"
			h.poll(3, 15)
			if w.agentOf("author", b) != nil {
				t.Fatal("the Agents are still there")
			}
			pr := w.prForIssue(b)
			switch mode {
			case "second pull request":
				again := *pr
				again.Number, again.Base.Ref = w.nextNumber, "main"
				w.nextNumber++
				w.prCommits[again.Number] = w.prCommits[pr.Number]
				pr.State = "closed"
				w.items[again.Number], w.comments[again.Number] = &again, []*fComment{}
			case "changed by GitHub":
				pr.Base.Ref = "main"
				w.events[pr.Number] = []fEvent{{Event: "automatic_base_change_succeeded"}}
			default:
				w.retarget(pr, "main")
			}
			w.addLabel(b, "kfactory")
			w.hold = nil
			switch mode {
			case "branch deleted":
				delete(w.branches, issueBranch(parent))
			case "features off":
				h.cfg.FeaturesEnabled = false
			case "unlinked":
				w.subs[parent] = []int{a}
			case "events unreadable":
				w.githubHook = func(_, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
					if strings.HasSuffix(p, fmt.Sprintf("/issues/%d/events", pr.Number)) {
						return 500, map[string]any{"message": "no"}, true
					}
					return 0, nil, false
				}
			}
			h.poll(30, 15)
			if len(w.merges) != 1 {
				t.Fatalf("merged: %s", h.tail(5))
			}
			if told := w.hasLabel(b, "kfactory:needs-human"); told == (mode == "events unreadable") {
				t.Errorf("told %v: %s", told, h.tail(5))
			}
		})
	}
}

// The feature branch's pull request is known by what was merged into the branch and by the comment on
// the parent. Opened by hand, or with its text changed, a person merges it at the class of all that is in it.
func TestFeaturePullOpenedByHand(t *testing.T) {
	for _, mode := range []string{"linked", "features off", "unlinked", "text changed", "sub-issue added", "nothing merged", "linked elsewhere",
		"with the marker", "with the marker, opener unknown"} {
		t.Run(mode, func(t *testing.T) {
			h := featureOn(t, 1, "low", "normal", "sensitive")
			w := h.world
			parent := w.newIssue("P", "", "")
			a := w.newSub(parent, "A")
			b := w.newSub(parent, "B", a)
			want := "ready: sensitive, human"
			switch mode {
			case "text changed", "sub-issue added":
				w.hold = func(agent, _ string) bool {
					return strings.HasPrefix(agent, "acceptance-tester-") && w.prForIssue(parent) != nil
				}
				if mode == "text changed" {
					w.routes[a] = "class=sensitive"
				} else {
					want = "ready: low, human"
				}
				h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
				if mode == "text changed" {
					w.prForIssue(parent).Body = "Everything.\n\nCloses #1"
					w.subs[parent] = nil
				} else {
					w.newSub(parent, "C")
				}
				w.release(true)
			case "with the marker", "with the marker, opener unknown":
				want = "ready: low, human"
				opener := fUser{"alice", "User"}
				if mode != "with the marker" {
					opener = fUser{}
				}
				w.githubHook = func(method, p string, _ url.Values, body map[string]any, _ string) (int, any, bool) {
					if method == "POST" && strings.HasSuffix(p, "/pulls") && w.prForIssue(parent) == nil {
						pr := w.openPull(body) // a person is first, with the same text
						pr.User = opener
						return 422, map[string]any{"message": "A pull request already exists"}, true
					}
					return 0, nil, false
				}
				h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
			default:
				w.routes[a] = "class=sensitive"
				done := func() bool { return w.closed(a) }
				if mode == "nothing merged" {
					want, done = "ready: normal, human", func() bool { return w.branches[issueBranch(parent)] != "" }
				}
				h.pollUntil(done, 15)
				w.openPull(map[string]any{"head": issueBranch(parent), "base": "main", "title": "P", "body": "by hand", "draft": true})
			}
			switch mode {
			case "features off":
				h.cfg.FeaturesEnabled = false
			case "unlinked":
				w.subs[parent] = nil
			case "linked elsewhere":
				w.subs[parent] = nil
				outer := w.newIssue("O", "", "")
				w.subs[outer] = []int{parent}
			}
			h.poll(40, 15)
			pr := w.prForIssue(parent)
			if got := w.latest(pr.Head.SHA)[cDecision].Description; pr.MergedAt != nil || got != want {
				t.Errorf("merged %v, %q, B closed %v: %s", pr.MergedAt != nil, got, w.closed(b), h.tail(5))
			}
		})
	}
}

// What was merged into the branch counts for the class, whatever became of the sub-issue since.
func TestFeatureClassOutlivesTheLinks(t *testing.T) {
	for _, mode := range []string{"unlinked", "all unlinked", "second pull request"} {
		t.Run(mode, func(t *testing.T) {
			h := featureOn(t, 2, "low")
			w := h.world
			parent := w.newIssue("P", "", "")
			a := w.newSub(parent, "A")
			b := w.newSub(parent, "B", a)
			w.routes[a] = "class=sensitive"
			h.pollUntil(func() bool { return w.closed(a) && w.closed(b) }, 15)
			switch mode {
			case "unlinked":
				w.subs[parent] = []int{b}
			case "all unlinked":
				h.pollUntil(func() bool { return w.prForIssue(parent) != nil }, 15)
				w.subs[parent] = nil
			case "second pull request":
				again := *w.prForIssue(a)
				again.Number, again.MergedAt = w.nextNumber, nil
				w.items[w.nextNumber] = &again
				w.nextNumber++
			}
			h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
			if got := w.latest(w.prForIssue(parent).Head.SHA)[cDecision].Description; got != "ready: sensitive, automatic (shadow)" {
				t.Error(got)
			}
		})
	}
}

// Once started, the parent is never built as an ordinary issue: not with the setting off, not without
// its sub-issues, and not after a restart that finds no Agents.
func TestFeatureStartedStaysOne(t *testing.T) {
	for _, gate := range []bool{true, false} {
		for _, off := range []bool{true, false} {
			t.Run(fmt.Sprintf("gate=%v off=%v", gate, off), func(t *testing.T) {
				h := featureOn(t, 2, "low")
				if !gate {
					h.noGate()
				}
				w := h.world
				parent := w.newIssue("P", "", "")
				a := w.newSub(parent, "A")
				w.newSub(parent, "B", a)
				h.pollUntil(func() bool { return w.closed(a) }, 15)
				links := w.subs[parent]
				if off {
					h.cfg.FeaturesEnabled = false
				} else {
					w.subs[parent] = nil
				}
				for _, name := range slices.Clone(w.agentOrder) {
					_ = w.DeleteAgent(name)
				}
				h.ctrl = h.newController()
				h.poll(20, 15)
				if w.agentOf("author", parent) != nil || w.prForIssue(parent) != nil {
					t.Fatal("built as an ordinary issue")
				}
				told := len(w.commentsWhere(parent, strings.Contains, "its sub-issues are gone")) == 1 && w.hasLabel(parent, "kfactory:needs-human")
				if told == off { // switched off it only waits
					t.Errorf("told %v: %v", told, w.labelsOf(parent))
				}
				h.cfg.FeaturesEnabled, w.subs[parent] = true, links
				w.removeLabel(parent, "kfactory:needs-human")
				h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
				if len(w.commentsWhere(parent, strings.HasPrefix, featureHeading)) != 1 {
					t.Error("not marked once")
				}
			})
		}
	}
}

// Without its sub-issues before anything was started for them, it is an ordinary issue.
func TestFeatureUnlinkedBeforeTheStart(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	parent := w.newIssue("P", "", "")
	w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.agentOf("gate", parent) != nil }, 15)
	w.subs[parent] = nil
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if len(w.commentsWhere(parent, strings.HasPrefix, featureHeading)) != 0 {
		t.Error("marked as a feature")
	}
}

// A hand-off of the plan after a person's reply does not swallow the reply.
func TestFeatureHandOffKeepsTheReply(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	w.specScript = []string{"ask"}
	parent := w.newIssue("P", "", "")
	h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-info") }, 15)
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B", a)
	w.blockedBy[a] = []int{b}
	w.comment(parent, "English please", "alice", false)
	h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:needs-human") }, 15)
	w.blockedBy[a] = nil
	w.removeLabel(parent, "kfactory:needs-human")
	h.pollUntil(func() bool { return w.hasLabel(parent, "kfactory:ready") }, 15)
}

func TestFeatureCriteriaWithoutAGate(t *testing.T) {
	h := featureOn(t, 2)
	h.noGate()
	w := h.world
	parent := w.newIssue("P", "Greet everyone.", "")
	w.branches[issueBranch(parent)] = w.branches["main"] // a person made the branch
	w.branchLog[issueBranch(parent)] = nil
	a := w.newSub(parent, "A")
	h.pollUntil(func() bool { return w.agentOf("author", a) != nil }, 15)
	criteria := w.commentsWhere(parent, strings.HasPrefix, criteriaHeading)
	if len(criteria) != 1 || !strings.Contains(criteria[0].Body, "Greet everyone.") {
		t.Errorf("%v", w.comments[parent])
	}
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if len(w.commentsWhere(parent, strings.HasPrefix, criteriaHeading)) != 1 {
		t.Error("posted twice")
	}
}

// One hand-off is told once, also after the person removes the label or closes the pull request.
func TestFeatureNoteOnce(t *testing.T) {
	h := featureOn(t, 1)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
	w.authorScript[2] = []string{"decline"}
	h.pollUntil(func() bool { return w.hasLabel(a, "kfactory:needs-human") }, 15)
	h.poll(5, 15)
	w.removeLabel(a, "kfactory:needs-human")
	h.poll(5, 15)
	w.prForIssue(a).State = "closed"
	h.poll(5, 15)
	if notes := w.commentsWhere(parent, strings.HasPrefix, subNoteHeading); len(notes) != 1 {
		t.Errorf("told %d times", len(notes))
	}
}

func TestCreateFeatureBranchAnswers(t *testing.T) {
	h := featureOn(t, 2)
	w := h.world
	v := View{Issue: IssueView{Number: 7}}
	if err := h.ctrl.createFeatureBranch(v); err != nil || w.branches["kfactory/issue-7"] != w.branches["main"] {
		t.Fatal(err)
	}
	w.pushMain(nil)
	if err := h.ctrl.createFeatureBranch(v); err != nil || w.branches["kfactory/issue-7"] == w.branches["main"] {
		t.Errorf("a branch that is there already: %v", err)
	}
	w.githubHook = func(method, _ string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		return 422, map[string]any{"message": "Validation Failed"}, method == "POST"
	}
	if err := h.ctrl.createFeatureBranch(View{Issue: IssueView{Number: 8}}); err == nil {
		t.Error("a refused branch was taken for one that exists")
	}
}

func TestFeatureRuns(t *testing.T) {
	h := featureOn(t, 2)
	m := withRuns(h)
	w := h.world
	parent := w.newIssue("P", "", "")
	a := w.newSub(parent, "A")
	b := w.newSub(parent, "B", a)
	status := func(n int) runs.Status {
		t.Helper()
		for _, r := range m.records {
			if r.Spec.Issue == n {
				return r.Status
			}
		}
		t.Fatalf("no run of #%d", n)
		return runs.Status{}
	}
	h.poll(1, 15)
	for _, n := range []int{parent, a, b} { // every gate at once
		if w.agentOf("gate", n) == nil || status(n).Stage != "gate" {
			t.Errorf("#%d: no gate turn", n)
		}
		if _, tended := h.ctrl.heads[n]; !tended {
			t.Errorf("#%d is not tended between full passes", n)
		}
	}
	h.pollUntil(func() bool { return w.prForIssue(a) != nil }, 15)
	h.poll(1, 15)
	if s := status(b); s.Reason != "WaitingForDependencies" || s.Parent != parent || !reflect.DeepEqual(s.WaitsFor, []int{a}) || s.Phase != "Waiting" {
		t.Errorf("%+v", s)
	}
	if s := status(parent); s.Reason != "WaitingForSubIssues" || s.Parent != 0 || !reflect.DeepEqual(s.WaitsFor, []int{a, b}) {
		t.Errorf("%+v", s)
	}
	// a pass that cannot read the feature leaves its records alone
	h.pollUntil(func() bool { return status(a).PullRequest != 0 }, 15)
	before := map[int]runs.Status{a: status(a), b: status(b), parent: status(parent)}
	down := true
	w.githubHook = func(_, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		return 502, map[string]any{"message": "bad gateway"}, down && strings.HasSuffix(p, "/sub_issues")
	}
	h.poll(1, 15)
	for n, s := range before {
		if !reflect.DeepEqual(status(n), s) {
			t.Errorf("#%d: %+v", n, status(n))
		}
	}
	down = false
	h.clock.t += 600
	h.pollUntil(func() bool { return w.gateOn(parent) }, 15)
	if s := status(a); s.Phase != "Merged" || s.Parent != parent {
		t.Errorf("%+v", s)
	}
	if s := status(b); s.Phase != "Merged" || s.WaitsFor != nil {
		t.Errorf("%+v", s)
	}
}

// A feature merged into another one brings the classes of its own sub-issues along.
func TestFeatureFloorOfAFeatureInside(t *testing.T) {
	h := featureOn(t, 1)
	w := h.world
	inner := w.newIssue("P", "", "")
	a := w.newSub(inner, "A")
	w.routes[a] = "class=sensitive"
	h.pollUntil(func() bool { return w.gateOn(inner) }, 15)
	w.setStatus(w.prForIssue(inner).Head.SHA, cRoute, "success", "class=low")
	pr, at := w.prForIssue(inner), "2026-07-31T10:00:00Z"
	pr.State, pr.MergedAt, pr.Base.Ref = "closed", &at, issueBranch(99)
	if floor, err := h.ctrl.featureFloor(issueBranch(99)); err != nil || floor != "sensitive" {
		t.Errorf("%q, %v", floor, err)
	}
}

// A person's helper branch merged into an ordinary issue's branch does not make the issue a feature.
func TestHelperPullRequestIsNoFeature(t *testing.T) {
	h := newHarness(t, "low")
	w := h.world
	n := w.newIssue("O", "", "")
	w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "acceptance-tester-") }
	h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 1 }, 15)
	helper, at := *w.prForIssue(n), w.stamp()
	helper.Number, helper.State, helper.MergedAt, helper.Body = w.nextNumber, "closed", &at, ""
	helper.Head, helper.Base = fRef{"alice-help", "f" + strings.Repeat("0", 39)}, fRef{issueBranch(n), "x"}
	w.items[helper.Number] = &helper
	w.nextNumber++
	w.release(true)
	h.poll(30, 15)
	if pr := w.prForIssue(n); pr.MergedAt == nil {
		t.Errorf("not merged: %s", w.latest(pr.Head.SHA)[cDecision].Description)
	}
}
