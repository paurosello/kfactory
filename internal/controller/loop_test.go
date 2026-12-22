package controller

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Webhook mode as the loop runs it, with the clock moved by hand: which passes run, and the loop
// itself.

type passKind struct {
	kind  string
	calls [][3]string
}

// drive runs passes until until() holds, or nothing is left that moves without a delivery. It
// returns the kind of every pass and the GitHub calls each one made.
func (h *harness) drive(until func() bool, resync int) []passKind {
	h.t.Helper()
	c, w := h.ctrl, h.world
	c.cfg.Poll, c.cfg.Resync = 15, resync
	var kinds []passKind
	full, lastFull := true, h.clock.t
	for i := 0; i < 600; i++ {
		before := len(w.ghCalls)
		var err error
		if full {
			lastFull = h.clock.t
			err = c.reconcile()
		} else {
			err = c.tick()
		}
		if err != nil {
			h.logs = append(h.logs, "tick error: "+err.Error())
		}
		kind := "tick"
		if full {
			kind = "full"
		}
		kinds = append(kinds, passKind{kind, append([][3]string{}, w.ghCalls[before:]...)})
		if until != nil && until() {
			return kinds
		}
		var dueIn *float64
		if c.due != 0 {
			d := c.due - h.clock.t
			dueIn = &d
		}
		p := plan(c.cfg.Poll, c.cfg.Resync, true, c.again, c.active, h.clock.t-lastFull, dueIn)
		if p.Unlimited {
			return kinds
		}
		full = p.Full
		h.clock.t += p.Wait
	}
	h.t.Fatalf("still moving after 600 passes; log tail:\n%s", h.tail(30))
	return nil
}

func kindsOf(ks []passKind) []string {
	out := []string{}
	for _, k := range ks {
		out = append(out, k.kind)
	}
	return out
}

func TestWebhookPasses(t *testing.T) {
	t.Run("test_idle_repository_waits_for_a_delivery", func(t *testing.T) {
		h := newHarness(t)
		if got := kindsOf(h.drive(nil, 0)); !reflect.DeepEqual(got, []string{"full"}) {
			t.Error("one pass at the start, then nothing:", got)
		}
		if h.ctrl.busy() {
			t.Error("busy")
		}
	})

	t.Run("test_resync_is_the_only_pass_of_an_idle_repository", func(t *testing.T) {
		h := newHarness(t)
		start := h.clock.t
		got := kindsOf(h.drive(func() bool { return h.clock.t-start >= 900 }, 300))
		if !reflect.DeepEqual(got, []string{"full", "full", "full", "full"}) {
			t.Error(got)
		}
	})

	t.Run("test_issue_reaches_the_gate_with_no_delivery_and_no_resync", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		h.drive(nil, 0)
		pr := w.prForIssue(n)
		if pr == nil {
			t.Fatal(h.tail(20))
		}
		if _, ok := w.latest(pr.Head.SHA)[cDecision]; !ok {
			t.Error("no gate")
		}
		if h.ctrl.busy() {
			t.Error("at the gate nothing moves without a delivery")
		}
		h.assertNoTurnTwice()
	})

	t.Run("test_running_turn_costs_no_github_call", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.hold = func(agent, text string) bool { return strings.HasPrefix(agent, "author-") }
		h.drive(func() bool {
			for _, task := range w.tasks {
				if task.state == "TASK_STATE_WORKING" {
					return true
				}
			}
			return false
		}, 0)
		author := nameOf(w.agentsBy(lRole, "author")[0])
		phase := func() any { return notesOf(w.agents[author])[aPhase] }
		h.drive(func() bool { return phase() == phaseTurnSent && !h.ctrl.again }, 0)
		// The turn runs for half an hour's worth of ticks: the Agents are looked at, GitHub is not.
		start := h.clock.t
		kinds := h.drive(func() bool { return h.clock.t-start >= 1200 }, 0)
		if len(kinds) <= 50 {
			t.Error(len(kinds))
		}
		for _, k := range kinds[1:] {
			if k.kind != "tick" || len(k.calls) != 0 {
				t.Fatalf("a tick made a GitHub call, or a full pass ran: %+v", k)
			}
		}
		// The turn ends: the tick asks GitHub for its effect, and the next pass is a full one.
		w.release(true)
		h.drive(func() bool { return phase() == phaseIdle }, 0)
		if !h.ctrl.again {
			t.Error("again")
		}
		h.drive(nil, 0)
		if _, ok := w.latest(w.prForIssue(n).Head.SHA)[cDecision]; !ok {
			t.Error("no gate")
		}
	})

	t.Run("test_checks_timeout_fires_with_no_delivery_and_no_resync", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.ci = map[int]map[string]string{1: {"ci": "pending", "security-scan": "success"}}
		h.drive(func() bool { return h.ctrl.due != 0 }, 0)
		waiting := h.clock.t
		if h.ctrl.busy() {
			t.Error("nothing but the clock is left")
		}
		kinds := h.drive(func() bool { return len(w.turns("author")) == 2 }, 0)
		// One wait as long as what is left of the limit, with no pass in between; then the round.
		if got := kindsOf(kinds[:2]); !reflect.DeepEqual(got, []string{"full", "full"}) || h.clock.t-waiting <= 1000 || len(kinds) >= 10 {
			t.Errorf("%v %v %d", got, h.clock.t-waiting, len(kinds))
		}
		if !h.hasLog("no result within") {
			t.Error(h.tail(10))
		}
		h.drive(nil, 0)
		if _, ok := w.latest(w.prForIssue(n).Head.SHA)[cDecision]; !ok {
			t.Error("no gate")
		}
	})

	t.Run("test_failed_agent_reaches_a_person_with_no_delivery_and_no_resync", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		act := w.act
		w.act = func(agent, text string) {
			if !strings.HasPrefix(agent, "spec-gate-") {
				act(agent, text)
			}
		}
		h.drive(nil, 0)
		if !w.hasLabel(n, "kfactory:needs-human") {
			t.Fatal(h.tail(20))
		}
		if len(w.turns("spec-gate")) != h.cfg.MaxAttempts || h.ctrl.busy() {
			t.Error(len(w.turns("spec-gate")))
		}
	})

	t.Run("test_tick_leaves_alone_what_the_full_pass_left_alone", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		h.drive(func() bool { return len(w.agentsBy(lRole, "acceptance-tester")) > 0 }, 0)
		var reviewers []string
		for _, role := range []string{"acceptance-tester", "security"} {
			for _, a := range w.agentsBy(lRole, role) {
				reviewers = append(reviewers, nameOf(a))
			}
		}
		allPending := func() bool {
			for _, r := range reviewers {
				if notesOf(w.agents[r])[aPhase] != phasePending {
					return false
				}
			}
			return len(reviewers) == 2
		}
		if !allPending() {
			t.Fatal("reviewers not Pending")
		}
		sends := len(w.sends)
		// The pull request moved to another head since the reviewers were made: they are not started.
		h.ctrl.heads[n] = strings.Repeat("f", 40)
		for i := 0; i < 5; i++ {
			h.clock.t += 15
			if err := h.ctrl.tick(); err != nil {
				t.Fatal(err)
			}
		}
		if !allPending() {
			t.Error("started on a moved head")
		}
		// An issue the last full pass did not handle (not listed, or its pass failed): nothing at all.
		h.ctrl.heads = map[int]string{}
		for i := 0; i < 5; i++ {
			h.clock.t += 15
			if err := h.ctrl.tick(); err != nil {
				t.Fatal(err)
			}
		}
		if !allPending() || len(w.sends) != sends || !h.ctrl.active {
			t.Error("still ticking: they are unfinished")
		}
	})

	t.Run("test_delivery_finds_a_reply", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.specScript = []string{"ask", "accept"}
		h.drive(nil, 0)
		if !w.hasLabel(n, "kfactory:needs-info") || len(w.turns("spec-gate")) != 1 {
			t.Fatal(h.tail(10))
		}
		w.comment(n, "English, please.", "alice", false)
		h.drive(nil, 0) // the delivery's full pass
		if len(w.turns("spec-gate")) != 2 {
			t.Error(len(w.turns("spec-gate")))
		}
	})

	t.Run("test_error_asks_for_a_full_pass", func(t *testing.T) {
		h := newHarness(t)
		h.drive(nil, 0)
		if h.ctrl.again {
			t.Fatal("again")
		}
		// GitHub answers 502 to the issue list.
		h.world.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
			if method == "GET" && p == "/repos/o/r/issues" {
				return 502, map[string]any{"message": "GitHub 502"}, true
			}
			return 0, nil, false
		}
		if err := h.ctrl.reconcile(); err == nil {
			t.Error("no error")
		}
		if !h.ctrl.again {
			t.Error("again")
		}
	})
}

// loopWake is the RunLoop tests' wake event: Wait records the wait (-1 for none) and answers
// from deliveries.
type loopWake struct {
	cleared int
	waits   []float64
	answer  func(n int) bool
}

func (l *loopWake) Set()   {}
func (l *loopWake) Clear() { l.cleared++ }
func (l *loopWake) Wait(seconds float64, unlimited bool) bool {
	if unlimited {
		seconds = -1
	}
	l.waits = append(l.waits, seconds)
	return l.answer(len(l.waits))
}

type loopResult struct {
	waits   []int
	sleeps  []float64
	started int
	passes  []string
}

// runPasses runs the real loop for len(after) passes; after is what each pass leaves (again,
// active), and deliveries says per pass whether a delivery ends the wait.
func runPasses(t *testing.T, h *harness, port int, after [][2]bool, deliveries []bool) loopResult {
	c := h.ctrl
	var res loopResult
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wake := &loopWake{answer: func(n int) bool { return deliveries[n-1] }}
	c.wake = wake
	aPass := func(kind string) func() error {
		return func() error {
			if len(res.passes) == len(after) {
				cancel() // the loop ends at its next check of ctx
				return nil
			}
			if wake.cleared != len(res.passes)+1 {
				t.Errorf("cleared before the pass, once: %d", wake.cleared)
			}
			c.again, c.active = after[len(res.passes)][0], after[len(res.passes)][1]
			res.passes = append(res.passes, kind)
			return nil
		}
	}
	c.cfg.WebhookPort, c.cfg.Poll, c.cfg.Resync = port, 15, 300
	c.reconcileFn, c.tickFn = aPass("full"), aPass("tick")
	c.startWebhookFn = func() error { res.started++; return nil }
	c.sleepFn = func(s float64) { res.sleeps = append(res.sleeps, s) }
	if err := c.run(ctx); err != nil {
		t.Fatal(err)
	}
	for _, w := range wake.waits {
		res.waits = append(res.waits, int(math.Round(w)))
	}
	return res
}

func TestRunLoop(t *testing.T) {
	t.Run("test_polling", func(t *testing.T) {
		h := newHarness(t)
		r := runPasses(t, h, 0, [][2]bool{{true, false}, {false, false}, {false, true}}, []bool{false, false, false})
		if !reflect.DeepEqual(r.waits, []int{15, 15, 15}) || len(r.sleeps) != 0 || r.started != 0 {
			t.Errorf("%+v", r)
		}
		if h.hasLog("full pass (") {
			t.Error("polling logs no line per pass:", h.tail(5))
		}
		if !reflect.DeepEqual(r.passes, []string{"full", "full", "full"}) {
			t.Error("polling never ticks:", r.passes)
		}
	})

	t.Run("test_webhook", func(t *testing.T) {
		h := newHarness(t)
		r := runPasses(t, h, 8090, [][2]bool{{true, false}, {false, false}, {false, false}, {false, true}, {false, true}},
			[]bool{false, true, false, false, false})
		// Each full pass is logged with what started it; a tick is not.
		var said []string
		for _, l := range h.logs {
			if why, ok := strings.CutPrefix(l, "full pass ("); ok {
				said = append(said, why[:strings.Index(why, ")")])
			}
		}
		if !reflect.DeepEqual(said, []string{"start", "follow-up", "delivery", "follow-up"}) {
			t.Error(said, h.tail(10))
		}
		// A step is followed by a full pass; the idle pass waits for the resync; the pass the
		// delivery asked for is followed by one more full pass, though it found nothing; with only
		// an unfinished Agent left, the passes after that are ticks.
		if !reflect.DeepEqual(r.waits, []int{15, 300, 15, 15, 15}) {
			t.Error(r.waits)
		}
		if !reflect.DeepEqual(r.passes, []string{"full", "full", "full", "full", "tick"}) {
			t.Error(r.passes)
		}
		if len(r.sleeps) != 1 {
			t.Fatal("only a delivery is followed by the settle time:", r.sleeps)
		}
		// The fake delivery came right after a full pass started, so its pass waits out the minimum gap.
		if !(minGap-1 < r.sleeps[0] && r.sleeps[0] <= minGap) || r.started != 1 {
			t.Errorf("%+v", r)
		}
	})

	t.Run("test_tick_that_ends_a_turn_is_followed_by_a_full_pass", func(t *testing.T) {
		r := runPasses(t, newHarness(t), 8090, [][2]bool{{false, true}, {false, true}, {true, false}, {false, false}}, []bool{false, false, false, false})
		if !reflect.DeepEqual(r.passes, []string{"full", "tick", "tick", "full"}) || !reflect.DeepEqual(r.waits[:3], []int{15, 15, 15}) {
			t.Errorf("%+v", r)
		}
	})

	t.Run("test_settle", testSettle)
	t.Run("test_large_body_is_checked_in_pieces", testLargeBodyIsCheckedInPieces)

	// Shutdown: the production waker, woken by Set from another
	// goroutine, and a cancelled context that ends an unlimited wait.
	t.Run("shutdown_ends_an_unlimited_wait", func(t *testing.T) {
		h := newHarness(t)
		c := h.ctrl
		if _, ok := c.wake.(*waker); !ok {
			t.Fatalf("wake is %T", c.wake)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		passes := make(chan struct{}, 10)
		c.cfg.WebhookPort, c.cfg.Poll, c.cfg.Resync = 8090, 15, 0
		c.startWebhookFn = func() error { return nil }
		c.sleepFn = func(float64) {}
		c.reconcileFn = func() error {
			c.again, c.active = false, false
			passes <- struct{}{}
			return nil
		}
		done := make(chan error, 1)
		go func() { done <- c.run(ctx) }()
		waitFor := func(ch <-chan struct{}, what string) {
			select {
			case <-ch:
			case <-time.After(5 * time.Second):
				t.Fatal(what)
			}
		}
		waitFor(passes, "no first pass")
		c.wake.Set() // a delivery
		waitFor(passes, "a delivery did not start a pass")
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("run did not return after the context was cancelled")
		}
		if h.logs[len(h.logs)-1] != "kfactory controller stopped" {
			t.Error(h.tail(3))
		}
	})

	t.Run("test_failed_pass_is_retried_after_the_poll_interval", func(t *testing.T) {
		h := newHarness(t)
		c := h.ctrl
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		wake := &loopWake{}
		wake.answer = func(n int) bool {
			if n == 2 {
				cancel()
			}
			return false
		}
		c.wake, c.again = wake, false
		c.cfg.WebhookPort, c.cfg.Poll, c.cfg.Resync = 8090, 15, 300
		c.startWebhookFn = func() error { return nil }
		c.reconcileFn = func() error { return errors.New("kube down") }
		if err := c.run(ctx); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(wake.waits); got != "[15 15]" {
			t.Error(got)
		}
		if !h.hasLog("tick error: kube down") {
			t.Error(h.tail(5))
		}
	})
}

// busy says whether the last pass left anything that moves without a delivery.
func (c *Controller) busy() bool { return c.again || c.active }
