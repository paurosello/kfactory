package controller

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestHeadStatusesAllPages(t *testing.T) {
	h := newHarness(t)
	w := h.world
	w.setStatus("head", "older-context", "success", "")
	w.setStatus("head", "retry", "failure", "")
	for i := 0; i < page; i++ {
		w.setStatus("head", "retry", "success", "")
	}
	w.setStatus("head", "ci", "success", "")
	w.setStatus("head", "build", "success", "")
	w.githubHook = func(method, p string, q url.Values, body map[string]any, app string) (int, any, bool) {
		if !strings.HasSuffix(p, "/check-runs") {
			return 0, nil, false
		}
		runs := []ghCheckRun{}
		switch q.Get("page") {
		case "1":
			runs = append(runs, ghCheckRun{Name: "ci", Status: "completed", Conclusion: "success"}, ghCheckRun{Name: "build", Status: "in_progress"})
			for len(runs) < page {
				runs = append(runs, ghCheckRun{Name: fmt.Sprint(len(runs)), Status: "completed", Conclusion: "success"})
			}
		case "2":
			runs = append(runs, ghCheckRun{Name: "ci", Status: "completed", Conclusion: "failure", HTMLURL: "failed-run"}, ghCheckRun{Name: "ci", Status: "completed", Conclusion: "success"})
		default:
			t.Fatalf("unexpected page %v", q)
		}
		return 200, map[string]any{"check_runs": runs, "total_count": page + 2}, true
	}
	got, err := h.ctrl.headStatuses("head")
	if err != nil {
		t.Fatal(err)
	}
	for name, state := range map[string]string{"ci": "failure", "build": "pending", "retry": "success", "older-context": "success"} {
		if got[name].State != state {
			t.Errorf("%s: got %+v, want %s", name, got[name], state)
		}
	}
	if got["ci"].URL != "failed-run" {
		t.Error(got["ci"])
	}
}

func TestFactoryStatusProducer(t *testing.T) {
	for _, context := range []string{cDecision, cRoute, "kfactory/security"} {
		t.Run(context, func(t *testing.T) {
			h := newHarness(t)
			if err := h.ctrl.loadDefinition(); err != nil {
				t.Fatal(err)
			}
			w := h.world
			w.setStatus("head", context, "success", "")
			w.setStatus("head", context, "success", "")
			w.latest("head")[context].Creator = fUser{"someone", "User"}
			if _, err := h.ctrl.headStatuses("head"); err == nil || !strings.Contains(err.Error(), context) {
				t.Fatalf("expected producer error: %v", err)
			}
			w.githubHook = func(method, p string, q url.Values, body map[string]any, app string) (int, any, bool) {
				if !strings.HasSuffix(p, "/check-runs") {
					return 0, nil, false
				}
				return 200, map[string]any{"check_runs": []ghCheckRun{{Name: context, Status: "completed", Conclusion: "success"}}}, true
			}
			if _, err := h.ctrl.headStatuses("other"); err == nil || !strings.Contains(err.Error(), context) {
				t.Fatalf("expected check collision: %v", err)
			}
		})
	}
}

func TestAutomaticNeedsMatchingReview(t *testing.T) {
	for _, scenario := range []string{"missing", "wrong head", "wrong author", "dismissed", "conflict", "duplicate"} {
		t.Run(scenario, func(t *testing.T) {
			h := newHarness(t, "low")
			w := h.world
			n := w.newIssue("", "", "")
			w.setStatus = func(head, context, state, description string) {
				w.defaultSetStatus(head, context, state, description)
				if context != "kfactory/security" {
					return
				}
				number := w.prForIssue(n).Number
				rs := w.reviews[number]
				review := rs[len(rs)-1]
				switch scenario {
				case "missing":
					w.reviews[number] = rs[:len(rs)-1]
				case "wrong head":
					review.CommitID = "older"
				case "wrong author":
					review.User = fUser{"someone", "User"}
				case "dismissed":
					review.State = "DISMISSED"
				case "conflict":
					review.Body = "**kfactory security review: changes**"
				case "duplicate":
					w.reviews[number] = append(rs, review)
				}
			}
			h.poll(25, 15)
			if w.gateOn(n) || len(w.merges) > 0 || !h.hasLog("expected one matching pass review for security") {
				t.Fatalf("unexpected decision: %s", h.tail(8))
			}
		})
	}
}
