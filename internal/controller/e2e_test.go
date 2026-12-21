package controller

import (
	"encoding/json"
	"fmt"
	"github.com/paurosello/kfactory/internal/definition"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// End to end against the fake world.

func TestEndToEnd(t *testing.T) {
	t.Run("test_tokens_and_secrets", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		if got := slices.Sorted(maps.Keys(w.secrets)); !reflect.DeepEqual(got, []string{"kfactory-author-token", "kfactory-git-read", "kfactory-review-token"}) {
			t.Error(got)
		}
		if _, ok := w.secrets["kfactory-git-read"]["authorization"]; !ok {
			t.Error("no authorization key")
		}
		count := map[string]int{}
		var reviewerPerms map[string]any
		for _, m := range w.minted {
			count[m.app]++
			if m.app == "reviewer" {
				reviewerPerms = m.perms
			}
		}
		if count["reviewer"] != 1 || count["merger"] != 1 {
			t.Error(count)
		}
		want := map[string]any{"contents": "read", "issues": "read", "pull_requests": "write", "statuses": "write"}
		if !reflect.DeepEqual(reviewerPerms, want) {
			t.Error(reviewerPerms)
		}
		// a refresh patches in place: same Secrets, new values
		before := w.secrets["kfactory-author-token"]["token"]
		if err := h.ctrl.refreshTokens(); err != nil {
			t.Fatal(err)
		}
		if len(w.secrets) != 3 || w.secrets["kfactory-author-token"]["token"] == before {
			t.Error("not refreshed in place")
		}
	})

	t.Run("test_issue_to_ready_for_human_with_one_fix_round", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") || w.gateOn(n) }, 15)
		pr := w.prForIssue(n)
		head := pr.Head.SHA
		gate := w.latest(head)[cDecision]
		if gate.State != "success" || gate.Description != "ready: low, automatic (shadow)" {
			t.Errorf("%+v", gate)
		}
		if pr.Draft || !reflect.DeepEqual(w.requested[pr.Number], []string{"alice"}) || len(w.merges) != 0 || w.hasLabel(n, "kfactory:needs-human") {
			t.Errorf("draft %v requested %v merges %v", pr.Draft, w.requested, w.merges)
		}
		// turns: one spec, two author rounds on one session, reviewers per head
		if len(w.turns("spec-gate")) != 1 {
			t.Error(len(w.turns("spec-gate")))
		}
		if len(w.commentsWhere(n, strings.HasPrefix, criteriaHeading)) != 0 {
			t.Error("with a gate stage the gate posts the criteria, not the controller")
		}
		authorTurns := w.turns("author")
		if len(authorTurns) != 2 || authorTurns[0].session != authorTurns[1].session || !strings.Contains(authorTurns[1].text, "Round 2") {
			t.Errorf("%v", authorTurns)
		}
		for _, role := range []string{"acceptance-tester", "security"} {
			if len(w.turns(role)) != 2 {
				t.Errorf("%s turns %d", role, len(w.turns(role)))
			}
		}
		// proof bundle: one, on the final head
		bundles := w.commentsWhere(pr.Number, strings.Contains, "kfactory proof bundle")
		if len(bundles) != 1 {
			t.Fatalf("%d bundles", len(bundles))
		}
		body := bundles[0].Body
		firstHead := w.prCommits[pr.Number][0][:7]
		for _, want := range []string{fmt.Sprintf("<!-- kfactory:proof %s -->", head), "Round 1: Round 1 change", "Round 2: Round 2 change",
			"- acceptance-tester: pass on this head, [review](https://github.com/o/r/pull/",
			fmt.Sprintf("- acceptance-tester: changes on `%s`, [review](https://github.com/o/r/pull/", firstHead),
			fmt.Sprintf("- security: pass on `%s`", firstHead), "| ci | success |", "Class: low, preview: no",
			fmt.Sprintf("https://github.com/%s/issues/%d", repoName, n),
			fmt.Sprintf("Definition: repository (.kfactory/ at `%s`)", w.branches["main"])} {
			if !strings.Contains(body, want) {
				t.Errorf("bundle lacks %q:\n%s", want, body)
			}
		}
		if strings.Contains(body, "preview.example") {
			t.Error("no preview")
		}
		spec := w.agentsBy(lRole, "spec-gate")[0]
		if notesOf(spec)[aDefinition] != w.branches["main"] || labelsOf(spec)[lKind] != "gate" {
			t.Error(notesOf(spec), labelsOf(spec))
		}
		// per-head Agents of the first head were deleted; the long-lived ones stay
		var roles []string
		for _, a := range w.agents {
			roles = append(roles, labelsOf(a)[lRole].(string))
			if hd, ok := labelsOf(a)[lHead]; ok && hd != head {
				t.Errorf("Agent of an old head: %s", nameOf(a))
			}
		}
		sort.Strings(roles)
		if !reflect.DeepEqual(roles, []string{"acceptance-tester", "author", "router", "security", "spec-gate"}) {
			t.Error(roles)
		}
		// nothing more happens on later polls
		sends := len(w.sends)
		h.poll(5, 15)
		if len(w.sends) != sends || len(w.commentsWhere(pr.Number, strings.Contains, "proof bundle")) != 1 {
			t.Error("something happened after the gate")
		}
		h.assertNoTurnTwice()
		h.assertMergerTokenOnlyForGateApprovalMerge()
	})

	t.Run("test_needs_info_reply_then_accept", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.specScript = []string{"ask", "accept"}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-info") }, 15)
		h.poll(3, 15)
		if len(w.turns("spec-gate")) != 1 {
			t.Error(len(w.turns("spec-gate")))
		}
		w.comment(n, "English, please.", "alice", false)
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:ready") }, 15)
		if w.hasLabel(n, "kfactory:needs-info") {
			t.Error("needs-info kept")
		}
		turns := w.turns("spec-gate")
		if len(turns) != 2 || turns[0].session != turns[1].session || !strings.Contains(turns[1].text, "replied") {
			t.Errorf("%v", turns)
		}
		h.assertNoTurnTwice()
	})

	t.Run("other_bots_neither_reply_nor_hide_a_reply", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.specScript = []string{"ask", "ask", "accept"}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-info") }, 15)
		// a bot's comment alone answers nothing
		w.comment(n, "Please sign the CLA.", "cla-check[bot]", true)
		h.poll(20, 15)
		if got := len(w.turns("spec-gate")); got != 1 || !w.hasLabel(n, "kfactory:needs-info") {
			t.Fatalf("a bot's comment was taken for a reply: %d gate turns", got)
		}
		// a bot's comment right after the reply does not hide it
		reply := w.comment(n, "English, please.", "alice", false)
		w.comment(n, "Synced to TRACKER-12", "tracker-sync[bot]", true)
		h.pollUntil(func() bool { return len(w.turns("spec-gate")) == 2 }, 15)
		if text := w.turns("spec-gate")[1].text; !strings.Contains(text, fmt.Sprintf("comment %d", reply.ID)) {
			t.Error(text)
		}
		// the gate asked again: the old reply does not answer the new questions, bot or no bot
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-info") }, 15)
		w.comment(n, "Synced to TRACKER-12", "tracker-sync[bot]", true)
		h.poll(20, 15)
		if got := len(w.turns("spec-gate")); got != 2 || w.hasLabel(n, "kfactory:ready") {
			t.Fatalf("an old reply was read again: %d gate turns", got)
		}
		w.comment(n, "British English.", "alice", false)
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:ready") }, 15)
		h.assertNoTurnTwice()
	})

	previewLabelled := func(w *world, n int) func() bool {
		return func() bool {
			p := w.prForIssue(n)
			return p != nil && slices.Contains(labelNames(p.Labels), "preview")
		}
	}

	t.Run("test_preview_route", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		h.pollUntil(previewLabelled(w, n), 15)
		head := w.prForIssue(n).Head.SHA
		if s := w.latest(head)["kfactory/security"].State; s != "success" {
			t.Errorf("preview label before the security review passed: %q", s)
		}
		h.poll(3, 15)
		if w.gateOn(n) {
			t.Error("waits for the preview context")
		}
		w.setStatus(head, "argocd/preview", "success", "")
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if g := w.latest(head)[cDecision].Description; g != "ready: normal, human" {
			t.Error(g)
		}
		if b := w.bundle(w.prForIssue(n).Number); !strings.Contains(b, fmt.Sprintf("Preview: https://pr-%d.preview.example", w.prForIssue(n).Number)) {
			t.Error(b)
		}
	})

	t.Run("test_preview_url_names_the_repository", func(t *testing.T) {
		h := newHarness(t)
		h.cfg.PreviewURL = "https://pr-{number}-{repo}.{owner}.preview.example"
		w := h.world
		n := w.newIssue("", "", "")
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		h.pollUntil(previewLabelled(w, n), 15)
		w.setStatus(w.prForIssue(n).Head.SHA, "argocd/preview", "success", "")
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		pr := w.prForIssue(n).Number
		if b := w.bundle(pr); !strings.Contains(b, fmt.Sprintf("Preview: https://pr-%d-r.o.preview.example", pr)) {
			t.Error(b)
		}
	})

	t.Run("test_no_preview_when_security_asks_for_changes", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"security", "1"}] = "changes"
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		if h.hasLog("step add_preview_label") {
			t.Error("the round-1 head was previewed")
		}
		h.pollUntil(previewLabelled(w, n), 15)
	})

	t.Run("test_preview_label_off_before_the_next_round_can_push", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		w.hold = func(agent, text string) bool {
			return strings.HasPrefix(agent, "author-") && len(w.turns("author")) == 2
		}
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		if !h.hasLog("step add_preview_label") {
			t.Fatal("the round-1 head passed its security review and was not previewed")
		}
		if previewLabelled(w, n)() {
			t.Error("the round-2 turn was sent while the pull request carried the round-1 preview label")
		}
		// the author submits inside its turn and keeps the turn open
		w.authorCommit(n, 2)
		h.poll(4, 15)
		if previewLabelled(w, n)() {
			t.Error("an unreviewed head carries the preview label while the author's turn runs")
		}
	})

	t.Run("test_preview_failure_then_success_is_not_a_round", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		h.pollUntil(previewLabelled(w, n), 15)
		head := w.prForIssue(n).Head.SHA
		w.setStatus(head, "argocd/preview", "failure", "")
		h.poll(10, 90)
		if len(w.turns("author")) != 1 || w.gateOn(n) {
			t.Error("a preview failure within the limit is not a round")
		}
		w.setStatus(head, "argocd/preview", "success", "")
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if w.prForIssue(n).Head.SHA != head || len(w.turns("author")) != 1 || w.latest(head)[cDecision].Description != "ready: normal, human" {
			t.Error("not finished on the same head")
		}
	})

	t.Run("test_preview_failure_after_the_limit_is_a_round", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.route = "class=normal preview=yes"
		w.files = []map[string]any{{"filename": "deploy/service.yaml", "status": "modified", "additions": 1, "deletions": 1}}
		h.pollUntil(previewLabelled(w, n), 15)
		head := w.prForIssue(n).Head.SHA
		w.setStatus(head, "argocd/preview", "failure", "")
		h.poll(3, 15)
		if len(w.turns("author")) != 1 {
			t.Error(len(w.turns("author")))
		}
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 120)
		if !h.hasLog("step author_turn (failed: argocd/preview)") {
			t.Error(h.tail(10))
		}
		// The new head is not deployed before its own security review: the label came off with
		// the round, before the author could push.
		h.pollUntil(func() bool { return w.prForIssue(n).Head.SHA != head }, 15)
		if previewLabelled(w, n)() && w.latest(w.prForIssue(n).Head.SHA)["kfactory/security"] == nil {
			t.Error(h.tail(10))
		}
	})

	t.Run("test_round_limit_ends_in_needs_human", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		for _, r := range []string{"1", "2", "3"} {
			w.verdicts[[2]string{"security", r}] = "changes"
		}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") }, 15)
		pr := w.prForIssue(n)
		gate := w.latest(pr.Head.SHA)[cDecision]
		if gate.State != "failure" || !strings.HasPrefix(gate.Description, "round limit 3 reached") {
			t.Errorf("%+v", gate)
		}
		if len(w.turns("author")) != 3 || pr.Draft || !reflect.DeepEqual(w.requested[pr.Number], []string{"alice"}) {
			t.Error("round limit")
		}
		body := w.bundle(pr.Number)
		if !strings.Contains(body, "security: changes") || !strings.Contains(body, "kfactory:needs-human") {
			t.Error(body)
		}
		sends := len(w.sends)
		h.poll(5, 15)
		if len(w.sends) != sends {
			t.Error("sent after the limit")
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_missing_check_needs_a_person", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.ci[1] = map[string]string{"ci": "success", "security-scan": ""}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") }, 120)
		if len(w.turns("author")) != 1 || !strings.Contains(w.bundle(w.prForIssue(n).Number), "security-scan never reported") {
			t.Error("expected a missing check hand-off after one round")
		}
	})

	t.Run("test_failed_check_is_a_round", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.ci[1] = map[string]string{"ci": "failure", "security-scan": "success"}
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		if len(w.turns("acceptance-tester")) != 0 {
			t.Error("reviewed a failed head")
		}
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	})

	t.Run("test_restart_in_the_middle_sends_no_turn_twice", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		// several restarts: each a new Controller over the same fakes, no memory carried over
		for i := 0; i < 6; i++ {
			h.ctrl = h.newController()
			h.poll(1, 15)
		}
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.turns("spec-gate")) != 1 || len(w.turns("author")) != 2 || len(w.commentsWhere(w.prForIssue(n).Number, strings.Contains, "proof bundle")) != 1 {
			t.Error("restarts repeated something")
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_restart_during_a_running_turn", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
		w.hold = func(agent, text string) bool {
			return strings.HasPrefix(agent, "author-") && strings.Contains(text, "Round 2")
		}
		h.pollUntil(func() bool { return len(w.turns("author")) == 2 }, 15)
		sends, sessions := len(w.sends), len(w.sessions)
		for i := 0; i < 8; i++ { // restarts while round 2 is still running
			h.ctrl = h.newController()
			h.poll(1, 15)
		}
		if len(w.sends) != sends || len(w.sessions) != sessions {
			t.Error("nothing is sent to an Agent in TurnSent")
		}
		author := w.agentsBy(lRole, "author")[0]
		if notesOf(author)[aPhase] != "TurnSent" || notesOf(author)[aTurnFor] != "round-2" {
			t.Error(notesOf(author))
		}
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.turns("author")) != 2 {
			t.Error(len(w.turns("author")))
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_refused_send_waits_on_the_same_session", func(t *testing.T) {
		// The send was accepted but its TurnSent patch was lost: the next send meets a running turn.
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "author-") }
		h.pollUntil(func() bool { return len(w.turns("author")) == 1 }, 15)
		notes := notesOf(w.agentsBy(lRole, "author")[0])
		notes[aPhase] = "SessionOpen"
		delete(notes, aTask)
		sends, sessions := len(w.sends), len(w.sessions)
		h.poll(4, 15)
		if len(w.refused) < 2 {
			t.Error("it sends again to the same session")
		}
		if len(w.sessions) != sessions || len(w.sends) != sends {
			t.Error("no new session while the turn runs")
		}
		if notes[aPhase] != "SessionOpen" || (notes[aAttempt] != nil && notes[aAttempt] != "1") {
			t.Error(notes)
		}
		e, _ := notes[aError].(string)
		if !strings.HasPrefix(e, waiting) || !strings.Contains(e, "KAGENT_TURN_ACTIVE") {
			t.Error(e)
		}
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.turns("author")) != 1 {
			t.Error("the running turn was the one wanted: not sent twice")
		}
		if len(w.sessions)-sessions != len(w.turns("router"))+len(w.turns("acceptance-tester"))+len(w.turns("security")) {
			t.Error("extra sessions")
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_turn_timeout_retries_on_a_new_session", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "spec-") }
		h.pollUntil(func() bool { return len(w.turns("spec-gate")) == 1 }, 15)
		h.poll(3, 15)
		if len(w.turns("spec-gate")) != 1 {
			t.Error(len(w.turns("spec-gate")))
		}
		h.clock.t += float64(h.cfg.TurnTimeout + 1)
		w.hold = nil // the retry's turn completes
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:ready") }, 30)
		spec := w.turns("spec-gate")
		if len(spec) != 2 || spec[0].session == spec[1].session {
			t.Errorf("%v", spec)
		}
		if a := notesOf(w.agentsBy(lRole, "spec-gate")[0])[aAttempt]; a != "2" {
			t.Error(a)
		}
	})

	t.Run("test_restart_after_every_poll", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"security", "1"}] = "changes"
		for i := 0; i < 80; i++ {
			h.ctrl = h.newController()
			h.poll(1, 15)
			if w.gateOn(n) {
				break
			}
		}
		if !w.gateOn(n) || len(w.turns("author")) != 2 {
			t.Error(h.tail(20))
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_turn_without_effect_is_retried_then_needs_human", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.specScript = []string{"nothing", "accept"}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:ready") }, 60)
		spec := w.turns("spec-gate")
		if len(spec) != 2 || spec[0].session == spec[1].session {
			t.Error("a retry is a new session")
		}
		h2 := newHarness(t) // a fresh world where the spec gate never acts
		w2 := h2.world
		m := w2.newIssue("", "", "")
		w2.specScript = []string{"nothing", "nothing", "nothing", "nothing", "nothing"}
		h2.pollUntil(func() bool { return w2.hasLabel(m, "kfactory:needs-human") }, 200)
		if len(w2.turns("spec-gate")) != h2.cfg.MaxAttempts {
			t.Error(len(w2.turns("spec-gate")))
		}
	})

	t.Run("test_recreated_agent_opens_new_sessions", func(t *testing.T) {
		// A person deletes a failed Agent and removes needs-human. The Agent created again under
		// the same name must not get the sessions, and so the template, of the one it replaces.
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.specScript = []string{"nothing", "nothing", "nothing", "accept"}
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") }, 200)
		old := map[string]bool{}
		for _, s := range w.turns("spec-gate") {
			old[s.session] = true
		}
		gates := w.agentsBy(lKind, "gate")
		if len(gates) != 1 {
			t.Fatalf("%d gate Agents", len(gates))
		}
		if err := w.DeleteAgent(nameOf(gates[0])); err != nil {
			t.Fatal(err)
		}
		w.removeLabel(n, "kfactory:needs-human")
		h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:ready") }, 60)
		spec := w.turns("spec-gate")
		last := spec[len(spec)-1]
		if old[last.session] {
			t.Errorf("the recreated Agent reused session %s of the deleted one", last.session)
		}
	})

	t.Run("test_cleanup_on_close", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return w.prForIssue(n) != nil && len(w.agents) >= 4 }, 15)
		sessions := map[string]bool{}
		for _, a := range w.agents {
			if s, ok := labelsOf(a)[lSession].(string); ok {
				sessions[s] = true
			}
		}
		if len(sessions) == 0 {
			t.Fatal("no sessions")
		}
		w.items[n].State = "closed"
		h.poll(1, 15)
		deleted := map[string]bool{}
		for _, s := range w.deletedSessions {
			deleted[s] = true
		}
		if len(w.agents) != 0 || !reflect.DeepEqual(deleted, sessions) {
			t.Errorf("agents %d deleted %v sessions %v", len(w.agents), deleted, sessions)
		}
	})

	t.Run("test_cleanup_on_closed_pull_request", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return w.prForIssue(n) != nil && len(w.agents) >= 3 }, 15)
		w.prForIssue(n).State = "closed"
		h.poll(1, 15)
		if len(w.agents) != 0 {
			t.Error(len(w.agents))
		}
		sends := len(w.sends)
		h.poll(3, 15)
		if len(w.sends) != sends {
			t.Error("a closed pull request is not started again")
		}
	})

	t.Run("test_agent_of_an_earlier_release_is_a_failed_step", func(t *testing.T) {
		// An Agent with the name the controller wants but without the kind label: the create gets
		// a 409, and the pass says so instead of passing on silently. The Agent is not deleted.
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		name := agentName("spec-gate", repoName, n, "")
		w.agents[name] = map[string]any{"metadata": map[string]any{"name": name, "labels": map[string]any{lName: "kfactory", lRole: "spec-gate"},
			"annotations": map[string]any{}}, "spec": map[string]any{}, "status": map[string]any{}}
		w.agentOrder = append(w.agentOrder, name)
		h.poll(3, 15)
		msg := fmt.Sprintf("%s#%d: step failed: an Agent named %s exists but is not one of this release's: delete it", repoName, n, name)
		count := 0
		for _, l := range h.logs {
			if strings.HasPrefix(l, msg+"; retry in ") {
				count++
			}
		}
		if count != 3 || len(w.agents) != 1 || len(w.sends) != 0 {
			t.Errorf("count %d agents %d sends %d\n%s", count, len(w.agents), len(w.sends), h.tail(5))
		}
	})
}

func labelNames(ls []fLabel) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Name)
	}
	return out
}

// ---- the Definition class

const minimal = "version: 1\nstages:\n  - author: author\n  - checks\n  - decide\n"
const three = "version: 1\nstages:\n  - gate: spec-gate\n  - author: author\n  - route: router\n  - checks\n" +
	"  - review: [acceptance-tester, appsec, docs-style]\n  - decide\n"
const appsec = "kind: reviewer\ndescription: Security review.\nmodel: security\nsecurity: true\nprompt: |\n  Look for security problems.\n"
const docsRole = "kind: reviewer\nprompt: Check the docs.\n"

// chartFile reads one of the starter definition's files (rel under .kfactory/).
func chartFile(t *testing.T, rel string) string {
	t.Helper()
	text, ok := starterFiles(t)[".kfactory/"+rel]
	if !ok {
		t.Fatalf("the starter has no %s", rel)
	}
	return text
}

// repoFiles are the .kfactory/ files of a repository definition: factory.yaml text, and role
// files taken from the starter unless given as text ("" takes the chart's).
func repoFiles(t *testing.T, factory string, roles map[string]string, pol *string) map[string]*string {
	files := map[string]*string{".kfactory/factory.yaml": sp(factory)}
	for name, text := range roles {
		if text == "" {
			text = chartFile(t, "roles/"+name+".yaml")
		}
		files[".kfactory/roles/"+name+".yaml"] = sp(text)
	}
	if pol != nil {
		files[".kfactory/policy.yaml"] = pol
	}
	return files
}

func (h *harness) published() map[string]any {
	var d map[string]any
	if err := json.Unmarshal([]byte(h.world.configmaps["kfactory-definition"][definition.Key(repoName)]), &d); err != nil {
		h.t.Fatal(err)
	}
	return d
}

func source(d map[string]any) map[string]any { return d["source"].(map[string]any) }

func TestDefinition(t *testing.T) {
	t.Run("test_starter_is_published_once_with_a_success_status", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		h.poll(3, 15)
		if !reflect.DeepEqual(w.configmapWrites, [][2]string{{"POST", "kfactory-definition"}}) {
			t.Error(w.configmapWrites)
		}
		d := h.published()
		if !reflect.DeepEqual(source(d), map[string]any{"kind": "repository", "sha": w.branches["main"]}) {
			t.Error(source(d))
		}
		// with the sha left out, it is the starter definition
		text := w.configmaps["kfactory-definition"][definition.Key(repoName)]
		got, err := loadsDefinition(text)
		if err != nil {
			t.Fatal(err)
		}
		got.Source.SHA = nil
		a, _ := dumpDefinition(got)
		b, _ := dumpDefinition(starterDef(t))
		if a != b {
			t.Error("published definition differs from the starter")
		}
		status := w.latest(w.branches["main"])[cDefinition]
		if status.State != "success" || status.Description != "valid: repository" || len(w.statuses[w.branches["main"]]) != 1 {
			t.Error("set once, not every pass")
		}
		// a restarted controller finds the same text and writes nothing
		h.ctrl = h.newController()
		h.poll(2, 15)
		if len(w.configmapWrites) != 1 || len(w.statuses[w.branches["main"]]) != 1 {
			t.Error("rewritten after a restart")
		}
		h.assertMergerTokenOnlyForGateApprovalMerge()
	})

	t.Run("test_repository_definition_is_published_and_patched", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		h.poll(1, 15)
		main := w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		h.poll(1, 15)
		if !reflect.DeepEqual(w.configmapWrites, [][2]string{{"POST", "kfactory-definition"}, {"PATCH", "kfactory-definition"}}) {
			t.Error(w.configmapWrites)
		}
		d := h.published()
		if !reflect.DeepEqual(source(d), map[string]any{"kind": "repository", "sha": main}) {
			t.Error(source(d))
		}
		if !reflect.DeepEqual(d["stages"], map[string]any{"gate": nil, "author": "author", "route": nil, "review": []any{}}) {
			t.Error(d["stages"])
		}
		if w.latest(main)[cDefinition].Description != "valid: repository" {
			t.Error(w.latest(main)[cDefinition])
		}
	})

	t.Run("test_no_gate_no_route_no_reviewers", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		main := w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		pr := w.prForIssue(n)
		head := pr.Head.SHA
		if len(w.turns("spec-gate")) != 0 || len(w.turns("author")) != 1 || len(w.turns("router")) != 0 || w.hasLabel(n, "kfactory:ready") {
			t.Error("stages")
		}
		if r := w.latest(head)[cRoute].Description; r != "class=low preview=no" {
			t.Error(r)
		}
		if g := w.latest(head)[cDecision].Description; g != "ready: low, human" {
			t.Error(g)
		}
		if !reflect.DeepEqual(w.requested[pr.Number], []string{"alice"}) {
			t.Error(w.requested)
		}
		// the Agent is made from the role file, inline
		author := w.agentsBy(lRole, "author")[0]
		if nameOf(author) != fmt.Sprintf("author-r-%d", n) || labelsOf(author)[lKind] != "author" || notesOf(author)[aDefinition] != main {
			t.Error(author["metadata"])
		}
		inline := inlineOf(author)
		if _, ok := author["spec"].(map[string]any)["template"].(map[string]any)["ref"]; ok {
			t.Error("a template ref")
		}
		if inline["systemPrompt"] != starterDef(t).Roles["author"].Prompt {
			t.Error("prompt")
		}
		if !reflect.DeepEqual(inline["modelConfig"], map[string]any{"name": "kfactory-model"}) {
			t.Error(inline["modelConfig"])
		}
		tools, _ := json.Marshal(inline["tools"])
		if string(tools) != `[{"mcp":{"server":{"name":"kfactory-author"}}}]` {
			t.Error(string(tools))
		}
		bundle := w.bundle(pr.Number)
		for _, want := range []string{fmt.Sprintf("Definition: repository (.kfactory/ at `%s`)", main), "- the definition has no review stage",
			"no security reviewer in the definition"} {
			if !strings.Contains(bundle, want) {
				t.Errorf("bundle lacks %q", want)
			}
		}
		h.assertMergerTokenOnlyForGateApprovalMerge()
	})

	t.Run("test_gateway_placeholder_in_a_prompt", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		author := "kind: author\nprompt: |\n  Submit with wget \"${KFACTORY_GATEWAY}/author/submit.sh\" and never $KFACTORY_GATEWAY_URL.\n"
		w.pushMain(repoFiles(t, minimal, map[string]string{"author": author}, nil))
		w.newIssue("", "", "")
		h.pollUntil(func() bool { return len(w.agentsBy(lRole, "author")) > 0 }, 15)
		inline := inlineOf(w.agentsBy(lRole, "author")[0])
		if inline["systemPrompt"] != "Submit with wget \"http://gw.test/author/submit.sh\" and never $KFACTORY_GATEWAY_URL.\n" {
			t.Error(inline["systemPrompt"])
		}
		if _, ok := inline["description"]; ok {
			t.Error("a description")
		}
	})

	t.Run("test_three_reviewers_with_a_custom_name", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		w.pushMain(repoFiles(t, three, map[string]string{"spec-gate": "", "author": "", "router": "", "acceptance-tester": "",
			"appsec": appsec, "docs-style": docsRole}, nil))
		w.verdicts[[2]string{"docs-style", "1"}] = "changes"
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		pr := w.prForIssue(n)
		head := pr.Head.SHA
		for _, role := range []string{"acceptance-tester", "appsec", "docs-style"} {
			if len(w.turns(role)) != 2 || w.latest(head)["kfactory/"+role].State != "success" {
				t.Errorf("%s: %d turns", role, len(w.turns(role)))
			}
		}
		if len(w.turns("security")) != 0 || len(w.turns("author")) != 2 || !strings.Contains(w.turns("docs-style")[0].text, "as the docs-style reviewer") {
			t.Error("turns")
		}
		a := w.agentsBy(lRole, "appsec")[0]
		if nameOf(a) != fmt.Sprintf("appsec-r-%d-%s", pr.Number, head[:7]) {
			t.Error(nameOf(a))
		}
		inline := inlineOf(a)
		if !reflect.DeepEqual(inline["modelConfig"], map[string]any{"name": "kfactory-security-model"}) {
			t.Error(inline["modelConfig"])
		}
		tools, _ := json.Marshal(inline["tools"])
		if string(tools) != `[{"mcp":{"server":{"name":"kfactory-review"}}}]` {
			t.Error(string(tools))
		}
		repo0 := a["spec"].(map[string]any)["workspace"].(map[string]any)["repositories"].([]any)[0].(map[string]any)
		if repo0["ref"] != head {
			t.Error(repo0)
		}
		if g := w.latest(head)[cDecision].Description; g != "ready: low, automatic (shadow)" {
			t.Error(g)
		}
		bundle := w.bundle(pr.Number)
		if !strings.Contains(bundle, "- docs-style: pass on this head") || !strings.Contains(bundle, "- appsec: pass on this head") {
			t.Error(bundle)
		}
	})

	t.Run("test_a_role_that_leaves_the_definition", func(t *testing.T) {
		// A reviewer removed while its turn runs: its Agent goes and its status stops counting.
		h := newHarness(t)
		w := h.world
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "security-") }
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return len(w.turns("security")) == 1 }, 15)
		if len(w.agentsBy(lRole, "security")) == 0 {
			t.Fatal("no security Agent")
		}
		factory := strings.Replace(chartFile(t, "factory.yaml"), "[acceptance-tester, security]", "[acceptance-tester]", 1)
		w.pushMain(repoFiles(t, factory, map[string]string{"router": "", "spec-gate": "", "author": "", "acceptance-tester": ""}, nil))
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.agentsBy(lRole, "security")) != 0 {
			t.Error("security Agent kept")
		}
		if g := w.latest(w.prForIssue(n).Head.SHA)[cDecision].Description; g != "ready: low, human" {
			t.Error(g)
		}
	})

	t.Run("test_renamed_author_keeps_the_issue_agent", func(t *testing.T) {
		// The author role renamed while its turn runs: no second author Agent; the one there (with
		// the prompt it was made with) answers the later rounds too.
		h := newHarness(t)
		w := h.world
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "author-") }
		w.verdicts[[2]string{"acceptance-tester", "1"}] = "changes"
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return len(w.turns("author")) == 1 }, 15)
		factory := strings.Replace(chartFile(t, "factory.yaml"), "author: author", "author: builder", 1)
		w.pushMain(repoFiles(t, factory, map[string]string{"router": "", "spec-gate": "", "builder": "kind: author\nprompt: Build it.\n",
			"acceptance-tester": "", "security": ""}, nil))
		h.poll(3, 15)
		if len(w.agentsBy(lKind, "author")) != 1 {
			t.Error(len(w.agentsBy(lKind, "author")))
		}
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		authors := w.agentsBy(lKind, "author")
		if len(authors) != 1 || len(w.turns("author")) != 2 || len(w.turns("builder")) != 0 {
			t.Error("round 2 went to the Agent made for the old name")
		}
		if inlineOf(authors[0])["systemPrompt"] != starterDef(t).Roles["author"].Prompt {
			t.Error("prompt changed")
		}
	})

	t.Run("test_gate_removed_while_its_turn_runs", func(t *testing.T) {
		// The gate stage removed while the gate turn runs: the author waits for that turn to end,
		// then the gate Agent is deleted.
		h := newHarness(t)
		w := h.world
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "spec-gate-") }
		n := w.newIssue("", "", "")
		h.pollUntil(func() bool { return len(w.turns("spec-gate")) == 1 }, 15)
		factory := strings.Replace(chartFile(t, "factory.yaml"), "  - gate: spec-gate\n", "", 1)
		w.pushMain(repoFiles(t, factory, map[string]string{"router": "", "author": "", "acceptance-tester": "", "security": ""}, nil))
		h.poll(3, 15)
		if h.ctrl.definition.Stages.Gate != nil || len(w.agentsBy(lRole, "author")) != 0 || len(w.agentsBy(lRole, "spec-gate")) != 1 {
			t.Error("the author must wait for the gate turn")
		}
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.agentsBy(lRole, "spec-gate")) != 0 || len(w.turns("spec-gate")) != 1 || len(w.turns("author")) != 1 {
			t.Error("gate Agent kept or turns repeated")
		}
	})

	t.Run("test_failed_publish_keeps_the_definition_in_force", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		h.poll(1, 15)
		first := w.branches["main"]
		w.failConfigMapPut = true
		main := w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		h.poll(2, 15)
		if h.ctrl.definition.sourceSHA() != first {
			t.Error("not adopted without the ConfigMap")
		}
		if source(h.published())["sha"] != first {
			t.Error(source(h.published()))
		}
		if _, ok := w.latest(main)[cDefinition]; ok {
			t.Error("status set")
		}
		if !h.hasLog(fmt.Sprintf("definition at %s is valid but publishing it to ConfigMap kfactory-definition failed, "+
			"so it is not adopted; the one in force is kept (repository (.kfactory/ at `%s`)", main[:8], first)) {
			t.Error(h.tail(5))
		}
		w.failConfigMapPut = false
		h.poll(1, 15)
		if h.ctrl.definition.Source.Kind != "repository" || h.ctrl.definition.sourceSHA() != main {
			t.Error(h.ctrl.definition.Source)
		}
		if !reflect.DeepEqual(source(h.published()), map[string]any{"kind": "repository", "sha": main}) || w.latest(main)[cDefinition].State != "success" {
			t.Error("not published after the fix")
		}
	})

	t.Run("test_no_gate_posts_the_issue_body_as_criteria_once", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		w.ci[1] = map[string]string{"ci": "failure", "security-scan": "success"} // a second author round
		n := w.newIssue("", "Please add a greeting.\n<!-- from the issue template -->", "")
		criteria := func() []*fComment { return w.commentsWhere(n, strings.HasPrefix, "## Acceptance criteria\n") }
		h.pollUntil(func() bool { return len(w.agentsBy(lRole, "author")) > 0 }, 15)
		if len(criteria()) != 1 {
			t.Fatal("posted before the first author turn")
		}
		c := criteria()[0]
		if c.User.Login != "kfactory-author[bot]" ||
			!strings.HasPrefix(c.Body, "## Acceptance criteria\n\nPlease add a greeting.\n&lt;!-- from the issue template -->\n\n## Summary\n\n") {
			t.Error(c.Body)
		}
		w.items[n].Body = "Something else entirely."
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if len(w.turns("author")) != 2 || len(criteria()) != 1 || !strings.Contains(criteria()[0].Body, "Please add a greeting.") {
			t.Error("once")
		}
	})

	t.Run("test_invalid_mid_flight", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		first := w.newIssue("", "", "")
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "acceptance-tester-") }
		h.pollUntil(func() bool { return len(w.turns("acceptance-tester")) == 1 }, 15)
		before := w.configmaps["kfactory-definition"][definition.Key(repoName)]
		bad := w.pushMain(repoFiles(t, strings.Replace(minimal, "version: 1", "version: 1\nlimts: {}", 1), map[string]string{"author": ""}, nil))
		second := w.newIssue("Another", "", "")
		h.poll(3, 15)
		status := w.latest(bad)[cDefinition]
		if status.State != "failure" || !strings.Contains(status.Description, ".kfactory/factory.yaml") || !strings.Contains(status.Description, "limts") {
			t.Errorf("%+v", status)
		}
		if !h.hasLog("is invalid, no new issue starts") {
			t.Error(h.tail(5))
		}
		if w.configmaps["kfactory-definition"][definition.Key(repoName)] != before {
			t.Error("an invalid definition is never published")
		}
		hasAgents := func(n int) bool {
			for _, a := range w.agents {
				if labelsOf(a)[lIssue] == fmt.Sprint(n) {
					return true
				}
			}
			return false
		}
		if hasAgents(second) {
			t.Error("the second issue started")
		}
		// after a restart the last valid one comes from the ConfigMap
		h.ctrl = h.newController()
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(first) }, 15)
		if g := w.latest(w.prForIssue(first).Head.SHA)[cDecision].Description; g != "ready: low, automatic (shadow)" {
			t.Error(g)
		}
		if hasAgents(second) {
			t.Error("the second issue started")
		}
		count := 0
		for _, s := range w.statuses[bad] {
			if s.Context == cDefinition {
				count++
			}
		}
		if count != 1 {
			t.Error(count)
		}
		// fixed: the waiting issue starts
		w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		h.pollUntil(func() bool { return w.gateOn(second) }, 15)
	})

	t.Run("test_missing_definition_is_invalid", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		main := w.pushMain(map[string]*string{".kfactory/factory.yaml": nil})
		n := w.newIssue("", "", "")
		h.poll(3, 15)
		status := w.latest(main)[cDefinition]
		if status.State != "failure" || status.Description != ".kfactory/factory.yaml: missing; run kfactory init to create the definition" {
			t.Errorf("%+v", status)
		}
		if len(w.agents) != 0 || len(w.configmapWrites) != 0 {
			t.Error("the issue started or a definition was published")
		}
		if !h.hasLog("is invalid, no new issue starts") {
			t.Error(h.tail(5))
		}
		// kfactory init: the issue starts on the repository's definition
		fixed := w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		h.pollUntil(func() bool { return w.gateOn(n) }, 15)
		if !reflect.DeepEqual(source(h.published()), map[string]any{"kind": "repository", "sha": fixed}) {
			t.Error(source(h.published()))
		}
	})

	t.Run("test_github_error_is_not_an_absent_definition", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		h.poll(1, 15)
		first := w.branches["main"]
		main := w.pushMain(repoFiles(t, minimal, map[string]string{"author": ""}, nil))
		w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
			if strings.Contains(p, "/contents/") {
				return 502, map[string]any{"message": "Bad Gateway"}, true
			}
			return 0, nil, false
		}
		h.poll(1, 15)
		if _, ok := w.latest(main)[cDefinition]; ok || source(h.published())["sha"] != first {
			t.Error("a GitHub error switched the definition")
		}
		w.githubHook = nil
		h.poll(1, 15)
		if source(h.published())["sha"] != main {
			t.Error(source(h.published()))
		}
	})
}
