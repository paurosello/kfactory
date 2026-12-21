package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
)

// A required check that GitHub skipped never ran, so it never counts as passed.

const skipReason = "required check skipped: security-scan; a check that never ran does not count as passed"

// checkRuns makes the fake GitHub answer with runs on every head, and with suites as the status
// of each check suite. Both are read again on every call. CI reports nothing else.
func checkRuns(w *world, list *[]ghCheckRun, suites map[string]string) {
	w.ci = map[int]map[string]string{1: {}, 2: {}, 3: {}}
	w.githubHook = func(method, p string, q url.Values, body map[string]any, app string) (int, any, bool) {
		if strings.HasSuffix(p, "/check-runs") {
			return 200, map[string]any{"check_runs": *list, "total_count": len(*list)}, true
		}
		if _, id, ok := strings.Cut(p, "/check-suites/"); ok {
			return 200, map[string]any{"status": suites[id]}, true
		}
		return 0, nil, false
	}
}

func run(name, conclusion string, suite int64) ghCheckRun {
	r := ghCheckRun{Name: name, Status: "completed", Conclusion: conclusion}
	if conclusion == "" {
		r.Status = "in_progress"
	}
	r.CheckSuite.ID = suite
	return r
}

func TestSkippedRequiredCheck(t *testing.T) {
	t.Run("is not merged automatically and goes to a person", func(t *testing.T) {
		h := newHarness(t, "low")
		m := withRuns(h)
		w := h.world
		checkRuns(w, &[]ghCheckRun{run("ci", "success", 7), run("security-scan", "skipped", 7)}, map[string]string{"7": "completed"})
		n := w.newIssue("", "", "")
		runToEnd(h, n)
		if len(w.merges) != 0 || !w.hasLabel(n, "kfactory:needs-human") || len(w.turns("author")) != 1 || len(w.turns("security")) != 0 {
			t.Fatalf("merges %d, labels %v, author turns %d", len(w.merges), w.labelsOf(n), len(w.turns("author")))
		}
		pr := w.prForIssue(n)
		if s := w.latest(pr.Head.SHA)[cDecision]; s.State != "failure" || !strings.Contains(s.Description, skipReason) {
			t.Errorf("%+v", s)
		}
		if len(w.commentsWhere(pr.Number, strings.Contains, "**kfactory: with a person**\n\n"+skipReason)) != 1 {
			t.Error("no hand-off comment with the reason")
		}
		if b := w.bundle(pr.Number); !strings.Contains(b, "| security-scan | skipped | skipped |") || !strings.Contains(b, "Ready: no.") {
			t.Error(b)
		}
		if s := m.only(t).Status; s.Phase != "NeedsHuman" || *s.Checks != (runs.Checks{Passed: 1, Skipped: 1}) {
			t.Errorf("%+v %+v", s, s.Checks)
		}
	})
	t.Run("a failure on the same head goes back to the author", func(t *testing.T) {
		h := newHarness(t, "low")
		w := h.world
		checkRuns(w, &[]ghCheckRun{run("security-scan", "skipped", 7), run("ci", "failure", 7)}, map[string]string{"7": "completed"})
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		if w.gateOn(n) || w.hasLabel(n, "kfactory:needs-human") {
			t.Fatal("handed off")
		}
	})
	t.Run("a re-run in progress is waited for and its success merges", func(t *testing.T) {
		h := newHarness(t, "low")
		w := h.world
		list := []ghCheckRun{run("ci", "success", 7), run("security-scan", "skipped", 7)}
		suites := map[string]string{"7": "in_progress"}
		checkRuns(w, &list, suites)
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return h.hasLog("waiting for security-scan") }, 15)
		h.poll(5, 15)
		if w.gateOn(n) || len(w.turns("security")) != 0 {
			t.Fatal("moved on while the workflow still ran")
		}
		list[1], suites["7"] = run("security-scan", "success", 7), "completed"
		runToEnd(h, n)
		if len(w.merges) != 1 {
			t.Fatal(h.tail(10))
		}
	})
	t.Run("neutral and skipped checks that are not required do not block", func(t *testing.T) {
		h := newHarness(t, "low")
		w := h.world
		checkRuns(w, &[]ghCheckRun{run("ci", "success", 7), run("security-scan", "neutral", 7), run("docs", "skipped", 8)}, nil)
		n := w.newIssue("", "", "")
		runToEnd(h, n)
		if len(w.merges) != 1 {
			t.Fatal(h.tail(10))
		}
		for _, c := range w.ghCalls {
			if strings.Contains(c[1], "/check-suites/") {
				t.Fatal("read the check suite of a check that is not required")
			}
		}
	})
}

func TestSkippedRunsOfOneName(t *testing.T) {
	for _, c := range []struct{ other, want string }{
		{"success", "success"}, {"neutral", "success"}, {"", "pending"}, {"failure", "failure"}, {"skipped", stateSkipped},
	} {
		for _, list := range [][]ghCheckRun{
			{run("ci", "skipped", 1), run("ci", c.other, 2)},
			{run("ci", c.other, 2), run("ci", "skipped", 1)},
		} {
			h := newHarness(t)
			checkRuns(h.world, &list, map[string]string{"1": "completed", "2": "in_progress"})
			got, err := h.ctrl.headStatuses("head")
			if err != nil {
				t.Fatal(err)
			}
			if err := h.ctrl.settleSkipped(got, []string{"ci"}); err != nil {
				t.Fatal(err)
			}
			// Only when both runs are skipped does the suite that still runs matter.
			if s := got["ci"]; s.State != c.want || s.Unsettled != (c.want == stateSkipped) {
				t.Errorf("%v: %+v", list, s)
			}
		}
	}
	// The commit status of the same name is a result too.
	h := newHarness(t)
	checkRuns(h.world, &[]ghCheckRun{run("ci", "skipped", 1)}, nil)
	h.world.setStatus("head", "ci", "success", "")
	if got, err := h.ctrl.headStatuses("head"); err != nil || got["ci"].State != "success" {
		t.Fatal(got, err)
	}
}

func TestSkippedStep(t *testing.T) {
	d := routedDef(t)
	skipped := st(stateSkipped, "skipped")
	unsettled := skipped
	unsettled.Unsettled = true
	late := map[string]StatusView{cRoute: st("success", "class=low preview=no", now0-1801)}
	view := func(route map[string]StatusView, ci, scan StatusView) View {
		statuses := merged(route, map[string]StatusView{"ci": ci, "security-scan": scan})
		if ci.State == "" {
			delete(statuses, "ci")
		}
		return readyView(d, statuses, withInputs(inputs), withAuto("low"))
	}
	handoff := func(want string) func(Step) bool {
		return func(s Step) bool { return s.NeedsHuman && s.Decision.Route == "human" && s.Handoff == want }
	}
	// The other required check may still fail, which goes to the author first.
	check(t, view(routed, st("pending", ""), skipped), "wait", func(s Step) bool { return s.Reason == "waiting for ci" })
	check(t, view(routed, st("success", ""), unsettled), "wait", func(s Step) bool { return s.Reason == "waiting for security-scan" })
	check(t, view(routed, st("success", ""), skipped), "finish", handoff(skipReason))
	check(t, view(routed, st("failure", ""), skipped), "author_turn", func(s Step) bool { return s.Reason == "failed: ci" })
	// At the time limit a person takes it, whatever else is missing.
	check(t, view(late, st("success", ""), unsettled), "finish", handoff(skipReason))
	check(t, view(late, st("pending", ""), skipped), "finish", handoff(skipReason+"; no result within 1800s: ci"))
	check(t, view(late, StatusView{}, skipped), "finish",
		handoff(skipReason+"; no result within 1800s: ci never reported; check the configured names and CI or preview provider"))
	check(t, view(late, st("failure", ""), skipped), "author_turn")

	// The preview is a required result as well once the route asks for it.
	passed := merged(green, map[string]StatusView{cRoute: st("success", "class=normal preview=yes"), "kfactory/security": st("success", ""),
		"kfactory/acceptance-tester": st("success", ""), "argocd/preview": skipped})
	check(t, readyView(d, passed, withInputs(inputs), withPR(prv(func(p *PRView) { p.Labels = []string{"preview"} }))), "finish",
		handoff(strings.Replace(skipReason, "security-scan", "argocd/preview", 1)))
}
