package controller

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Outages of kagent, GitHub and Kubernetes while turns run: what a transient error may cost.

var errRefused = errors.New("dial tcp: connection refused")

// kagentVia puts answer in front of the fake kagent. A nil response and nil error pass through.
type kagentVia struct {
	world  *world
	answer func(method string, pass func() *http.Response) (*http.Response, error)
}

func (k kagentVia) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	for _, m := range []string{"SendMessage", "GetTask"} {
		if bytes.Contains(raw, []byte(`"method":"`+m+`"`)) {
			method = m
		}
	}
	pass := func() *http.Response { resp, _ := k.world.RoundTrip(r); return resp }
	if resp, err := k.answer(method, pass); resp != nil || err != nil {
		return resp, err
	}
	return pass(), nil
}

func (h *harness) kagentAnswers(f func(method string, pass func() *http.Response) (*http.Response, error)) {
	h.ctrl.kagent.Client = &http.Client{Transport: kagentVia{h.world, f}}
}

func (h *harness) kagentDown() {
	h.kagentAnswers(func(string, func() *http.Response) (*http.Response, error) { return nil, errRefused })
}

func (h *harness) kagentUp() { h.ctrl.kagent.Client = &http.Client{Transport: h.world} }

func answer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// flakyKube fails a patch with an API server error, before or after applying it.
type flakyKube struct {
	Kube
	fails func(annotations, spec map[string]any) (fail, applied bool)
}

func (k flakyKube) PatchAgent(name string, labels, annotations, spec map[string]any) (map[string]any, error) {
	fail, applied := k.fails(annotations, spec)
	if !fail {
		return k.Kube.PatchAgent(name, labels, annotations, spec)
	}
	if applied {
		_, _ = k.Kube.PatchAgent(name, labels, annotations, spec)
	}
	return nil, kubeError("patching Agent "+name, apierrors.NewServiceUnavailable("etcd leader changed"))
}

// authorRunning is a world with the author turns of issues issues running.
func authorRunning(t *testing.T, issues int) (*harness, []int) {
	h := newHarness(t)
	w := h.world
	var ns []int
	for range issues {
		ns = append(ns, w.newIssue("", "", ""))
	}
	w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "author-") }
	h.pollUntil(func() bool { return len(w.turns("author")) == issues }, 15)
	h.poll(2, 15)
	return h, ns
}

func (h *harness) note(role, key string) string {
	return str(notesOf(h.world.agentsBy(lRole, role)[0])[key])
}

func TestOutage(t *testing.T) {
	t.Run("short_outage_costs_no_issue_its_turn", func(t *testing.T) {
		h, ns := authorRunning(t, 3)
		w := h.world
		sessions := len(w.sessions)
		h.kagentDown()
		h.poll(40, 15) // ten minutes
		for _, a := range w.agentsBy(lRole, "author") {
			notes := notesOf(a)
			if notes[aPhase] != phaseTurnSent || notes[aAttempt] != "1" || str(notes[aTask]) == "" {
				t.Error(notes)
			}
			if e := str(notes[aError]); !strings.HasPrefix(e, waiting) || !strings.Contains(e, "connection refused") {
				t.Errorf("the outage is not shown: %q", e)
			}
		}
		h.kagentUp()
		h.poll(1, 15)
		if e := h.note("author", aError); e != "" {
			t.Errorf("shown after recovery: %q", e)
		}
		if len(w.sessions) != sessions {
			t.Error("a new session for a running turn")
		}
		w.release(true)
		h.pollUntil(func() bool { return w.gateOn(ns[0]) && w.gateOn(ns[1]) && w.gateOn(ns[2]) }, 15)
		for _, n := range ns {
			if w.hasLabel(n, "kfactory:needs-human") {
				t.Errorf("#%d went to a person", n)
			}
		}
		if len(w.turns("author")) != 3 {
			t.Error(len(w.turns("author")))
		}
		h.assertNoTurnTwice()
	})

	t.Run("one_failed_poll_keeps_the_session", func(t *testing.T) {
		for name, f := range map[string]func() (*http.Response, error){
			"refused":   func() (*http.Response, error) { return nil, errRefused },
			"503":       func() (*http.Response, error) { return answer(503, "no healthy upstream"), nil },
			"503 JSON":  func() (*http.Response, error) { return answer(503, `{"error":"no healthy upstream"}`), nil },
			"429":       func() (*http.Response, error) { return answer(429, ""), nil },
			"rpc error": func() (*http.Response, error) { return answer(200, `{"error":{"code":-32603}}`), nil },
		} {
			h, ns := authorRunning(t, 1)
			w := h.world
			h.kagentAnswers(func(string, func() *http.Response) (*http.Response, error) { return f() })
			h.poll(1, 15)
			h.kagentUp()
			h.poll(20, 15)
			if len(w.turns("author")) != 1 || h.note("author", aAttempt) != "1" || h.note("author", aPhase) != phaseTurnSent {
				t.Errorf("%s: %d turns, %v", name, len(w.turns("author")), notesOf(w.agentsBy(lRole, "author")[0]))
			}
			w.release(true)
			h.pollUntil(func() bool { return w.gateOn(ns[0]) }, 15)
			h.assertNoTurnTwice()
		}
	})

	t.Run("permanent_outage_gives_up", func(t *testing.T) {
		h, ns := authorRunning(t, 1)
		w := h.world
		h.kagentDown()
		start := h.clock.t
		h.pollUntil(func() bool { return w.hasLabel(ns[0], "kfactory:needs-human") }, 120)
		took := h.clock.t - start
		// Each attempt gets the turn's time limit, and the backoffs come between them.
		limit := float64(h.cfg.MaxAttempts * h.cfg.TurnTimeout)
		if took < limit-120 || took > limit+1200 {
			t.Errorf("gave up after %.0fs", took)
		}
		if h.note("author", aPhase) != phaseFailed || h.note("author", aAttempt) != "3" || len(w.turns("author")) != 1 {
			t.Error(notesOf(w.agentsBy(lRole, "author")[0]))
		}
	})

	t.Run("work_done_during_an_outage_past_the_limit_counts", func(t *testing.T) {
		h, ns := authorRunning(t, 1)
		w := h.world
		h.kagentAnswers(func(method string, _ func() *http.Response) (*http.Response, error) {
			if method == "GetTask" {
				return nil, errRefused
			}
			return nil, nil
		})
		h.poll(2, 15)
		w.release(true)
		h.clock.t += float64(h.cfg.TurnTimeout)
		h.poll(1, 15)
		if h.note("author", aPhase) != phaseIdle || h.note("author", aError) != "" || len(w.turns("author")) != 1 {
			t.Error(notesOf(w.agentsBy(lRole, "author")[0]))
		}
		if w.hasLabel(ns[0], "kfactory:needs-human") {
			t.Error("needs-human")
		}
	})

	t.Run("definite_error_consumes_an_attempt", func(t *testing.T) {
		for _, resp := range []func() *http.Response{
			func() *http.Response { return answer(404, "") },
			func() *http.Response { return answer(200, `{"error":{"code":-32001,"message":"task not found"}}`) },
		} {
			h, _ := authorRunning(t, 1)
			h.kagentAnswers(func(string, func() *http.Response) (*http.Response, error) { return resp(), nil })
			h.poll(1, 15)
			if h.note("author", aPhase) != phaseReady || h.note("author", aAttempt) != "2" || h.note("author", aTask) != "" {
				t.Error(notesOf(h.world.agentsBy(lRole, "author")[0]))
			}
			if strings.HasPrefix(h.note("author", aError), waiting) {
				t.Error(h.note("author", aError))
			}
		}
	})

	t.Run("internal_error_of_a_send_is_not_repeated_every_pass", func(t *testing.T) {
		for _, status := range []int{200, 500} {
			h := newHarness(t)
			w := h.world
			n := w.newIssue("", "", "")
			sends := 0
			h.kagentAnswers(func(method string, _ func() *http.Response) (*http.Response, error) {
				if method != "SendMessage" {
					return nil, nil
				}
				sends++
				return answer(status, `{"error":{"code":-32603,"message":"internal error"}}`), nil
			})
			h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-human") }, 15)
			if sends != h.cfg.MaxAttempts {
				t.Errorf("HTTP %d: %d sends, want one per attempt (%d)", status, sends, h.cfg.MaxAttempts)
			}
		}
	})

	// The answers of accepted calls get lost: the call is made again without a second effect.
	for _, held := range []bool{true, false} {
		for _, kubeToo := range []bool{true, false} {
			name := map[bool]string{true: "running", false: "ended"}[held] + map[bool]string{true: "_and_kubernetes_down"}[kubeToo]
			t.Run("lost_answers_are_not_sent_twice_"+name, func(t *testing.T) {
				h := newHarness(t)
				w := h.world
				n := w.newIssue("", "", "")
				if held {
					w.hold = func(agent, _ string) bool { return strings.HasPrefix(agent, "author-") }
				}
				lost := map[string]int{}
				down := false
				h.kagentAnswers(func(method string, pass func() *http.Response) (*http.Response, error) {
					if method != "GetTask" && lost[method] < 2 {
						lost[method]++
						down = method == "SendMessage" && kubeToo
						pass()
						return nil, errors.New("read: connection reset by peer")
					}
					return nil, nil
				})
				h.ctrl.kube = flakyKube{w, func(map[string]any, map[string]any) (bool, bool) { fail := down; down = false; return fail, false }}
				h.poll(20, 15)
				w.release(true)
				h.pollUntil(func() bool { return w.gateOn(n) }, 15)
				if lost["SendMessage"] != 2 || lost["CreateSession"] != 2 {
					t.Error(lost)
				}
				if len(w.sessions) != len(w.sends) {
					t.Errorf("%d sessions for %d turns", len(w.sessions), len(w.sends))
				}
				for _, a := range w.agentsBy(lName, "kfactory") {
					if notesOf(a)[aAttempt] != "1" {
						t.Error(nameOf(a), notesOf(a))
					}
				}
				h.assertNoTurnTwice()
			})
		}
	}

	t.Run("kubernetes_failing_a_phase_patch_starts_nothing_twice", func(t *testing.T) {
		for _, applied := range []bool{false, true} {
			h := newHarness(t)
			w := h.world
			n := w.newIssue("", "", "")
			w.verdicts[[2]string{"security", "1"}] = "changes"
			failed := map[string]bool{}
			h.ctrl.kube = flakyKube{w, func(annotations, _ map[string]any) (bool, bool) {
				phase := str(annotations[aPhase]) // the first patch to each phase
				fail := phase != "" && !failed[phase]
				failed[phase] = true
				return fail, applied
			}}
			h.pollUntil(func() bool { return w.gateOn(n) && w.prForIssue(n) != nil && len(w.turns("author")) == 2 }, 15)
			if len(failed) < 5 || w.hasLabel(n, "kfactory:needs-human") {
				t.Error(failed, h.tail(10))
			}
			for _, a := range w.agentsBy(lName, "kfactory") {
				if notesOf(a)[aAttempt] != "1" {
					t.Error(nameOf(a), notesOf(a))
				}
			}
			h.assertNoTurnTwice()
		}
	})

	t.Run("lost_answer_of_a_workspace_patch_still_waits_for_kagent", func(t *testing.T) {
		h := newHarness(t)
		w := h.world
		n := w.newIssue("", "", "")
		w.verdicts[[2]string{"security", "1"}] = "changes"
		w.authorScript[2] = []string{"same", "commit"}
		w.lag = true
		h.ctrl.kube = flakyKube{w, func(_, spec map[string]any) (bool, bool) {
			return spec != nil && len(w.agentSpecPatches) == 0, true
		}}
		h.pollUntil(func() bool { return len(w.agentSpecPatches) > 0 }, 60)
		h.poll(3, 60)
		if len(w.turns("author")) != 2 || h.note("author", aPhase) != phasePending {
			t.Error("a session before kagent prepared the workspace")
		}
		w.observe()
		h.pollUntil(func() bool { return w.gateOn(n) }, 60)
		if len(w.turns("author")) != 3 || h.note("author", aAttempt) != "2" {
			t.Error(h.tail(10))
		}
	})

	t.Run("github_failing_the_outcome_check", func(t *testing.T) {
		for message, want := range map[string]string{"You have exceeded a secondary rate limit": "1", "Resource not accessible by integration": "2"} {
			h := newHarness(t)
			w := h.world
			n := w.newIssue("", "", "")
			h.pollUntil(func() bool { return len(w.turns("spec-gate")) == 1 }, 15)
			w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
				return 403, map[string]any{"message": message}, method == "GET" && strings.HasSuffix(p, "/issues/1")
			}
			if err := h.ctrl.tick(); err != nil {
				t.Fatal(err)
			}
			if got := h.note("spec-gate", aAttempt); got != want {
				t.Errorf("%s: attempt %s, want %s", message, got, want)
			}
			w.githubHook = nil
			h.pollUntil(func() bool { return w.gateOn(n) }, 60)
			if len(w.turns("spec-gate")) != 1 {
				t.Error("the turn's work was on GitHub")
			}
		}
	})

	t.Run("last_attempt_waits_for_github_once_more", func(t *testing.T) {
		for _, recovers := range []bool{true, false} {
			h := newHarness(t)
			h.cfg.MaxAttempts = 1
			w := h.world
			w.newIssue("", "", "")
			h.pollUntil(func() bool { return h.ctrl.heads != nil && len(w.turns("spec-gate")) == 1 }, 15)
			w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
				return 502, map[string]any{}, method == "GET" && strings.HasSuffix(p, "/issues/1")
			}
			tick := func(seconds int) {
				h.clock.t += float64(seconds)
				if err := h.ctrl.tick(); err != nil {
					t.Fatal(err)
				}
			}
			tick(h.cfg.TurnTimeout + 1)
			if got := h.note("spec-gate", aPhase); got != phaseTurnSent {
				t.Fatal(got)
			}
			want := phaseFailed
			if recovers {
				w.githubHook, want = nil, phaseIdle
				tick(15)
			} else {
				tick(h.cfg.TurnTimeout)
			}
			if got := h.note("spec-gate", aPhase); got != want {
				t.Errorf("recovers %v: %s", recovers, got)
			}
		}
	})
}
