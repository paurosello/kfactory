package controller

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Interrupt a real finish step on either side of the review request. guard
// catches the simulated stop. Restart with only the fake services retained.
func TestDeliveryRestart(t *testing.T) {
	for _, tc := range []struct {
		name         string
		kind         string
		afterRequest bool
		reviewed     bool
	}{
		{"before request", reviewDelivery, false, false},
		{"after request", reviewDelivery, true, false},
		{"review completed while down", reviewDelivery, true, true},
		{"before handoff label", handoffDelivery, false, false},
		{"after handoff label and request", handoffDelivery, true, false},
		{"interrupted automatic merge", mergeDelivery, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			w := h.world
			n := w.newIssue("", "", "")
			if tc.kind == mergeDelivery {
				h.cfg.AutoClasses = []string{"low"}
			}
			if tc.kind == handoffDelivery {
				for _, rnd := range []string{"1", "2", "3"} {
					w.verdicts[[2]string{"acceptance-tester", rnd}] = "changes"
				}
			}
			stopped := false
			w.setStatus = func(head, context, state, desc string) {
				if context == cDecision && tc.afterRequest && !strings.HasPrefix(desc, "[") {
					stopped = true
					panic("stop before final status")
				}
				w.defaultSetStatus(head, context, state, desc)
				if context == cDecision && !tc.afterRequest {
					stopped = true
					panic("stop after publishing gate")
				}
			}
			h.pollUntil(func() bool { return stopped }, 15)
			pr := w.prForIssue(n)
			head := pr.Head.SHA
			if desc := w.latest(head)[cDecision].Description; !strings.HasPrefix(desc, deliveryPrefix(pr.Number, tc.kind)) {
				t.Fatalf("unexpected checkpoint %s", desc)
			}
			if tc.reviewed {
				w.requested[pr.Number] = nil
				w.reviews[pr.Number] = append(w.reviews[pr.Number], &fReview{ID: w.nid(), User: fUser{"alice", "User"}, State: "APPROVED", CommitID: head})
			}
			w.setStatus = w.defaultSetStatus
			h.ctrl = h.newController()
			h.poll(5, 15)
			gate := w.latest(head)[cDecision]
			if strings.HasPrefix(gate.Description, "[") || (tc.kind == mergeDelivery && !strings.Contains(gate.Description, "interrupted")) {
				t.Errorf("gate %+v", gate)
			}
			if got := w.requested[pr.Number]; (!tc.reviewed && !reflect.DeepEqual(got, []string{"alice"})) || (tc.reviewed && len(got) != 0) {
				t.Errorf("requested %v", got)
			}
			if len(w.merges) != 0 || len(w.commentsWhere(pr.Number, strings.Contains, "kfactory proof bundle")) != 1 {
				t.Error("unexpected merge or duplicate proof")
			}
			if w.hasLabel(n, "kfactory:needs-human") != (tc.kind == handoffDelivery) {
				t.Error("wrong handoff label")
			}
		})
	}
}

func TestRestartAfterApproval(t *testing.T) {
	h := newHarness(t, "low")
	w := h.world
	n := w.newIssue("", "", "")
	w.githubHook = func(method, path string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if method == "PUT" && strings.HasSuffix(path, "/merge") {
			panic("stop after approval")
		}
		return 0, nil, false
	}
	runToEnd(h, n)
	w.githubHook = nil
	h.ctrl = h.newController()
	h.poll(5, 15)
	pr := w.prForIssue(n)
	approvals := 0
	for _, review := range w.reviews[pr.Number] {
		if review.State == "APPROVED" {
			approvals++
		}
	}
	if approvals != 1 || len(w.merges) != 0 || !reflect.DeepEqual(w.requested[pr.Number], []string{"alice"}) {
		t.Errorf("approvals %d merges %d requested %v", approvals, len(w.merges), w.requested)
	}
}

func TestReviewDeliveryErrors(t *testing.T) {
	for _, status := range []int{422, 503} {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		posts := 0
		w.githubHook = func(method, path string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
			if method == "POST" && strings.HasSuffix(path, "/requested_reviewers") {
				posts++
				if posts == 1 {
					return status, map[string]any{}, true
				}
			}
			return 0, nil, false
		}
		runToEnd(h, n)
		h.poll(5, 15)
		pr := w.prForIssue(n)
		desc := w.latest(pr.Head.SHA)[cDecision].Description
		if status == 422 && (posts != 1 || !strings.Contains(desc, "422")) || status == 503 && (posts != 2 || len(w.requested[pr.Number]) != 1) {
			t.Errorf("status %d posts %d description %s", status, posts, desc)
		}
	}
}
