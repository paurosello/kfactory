package merge

// Decide and Execute. TestReasonTexts pins the reason texts of representative heads.

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/policy"
)

var head = strings.Repeat("a", 40)

func view(change func(*View)) View {
	v := View{Class: "low", Head: head, Statuses: map[string]string{"ci": "success", "security-scan": "success"},
		Required: []string{"ci", "security-scan"}, Verdicts: Verdicts{{"acceptance-tester", "pass"}, {"security", "pass"}},
		SecurityReviewers: []string{"security"}, Rounds: 1, MaxRounds: 3}
	if change != nil {
		change(&v)
	}
	return v
}

func TestLowListedIsAutomatic(t *testing.T) {
	d := Decide(view(nil), []string{"low"})
	if d.Route != "automatic" || !d.Ready {
		t.Fatalf("%+v", d)
	}
}

func TestLowNotListedIsShadow(t *testing.T) {
	d := Decide(view(nil), nil)
	if d.Route != "automatic (shadow)" || !d.Ready {
		t.Fatalf("%+v", d)
	}
}

func TestNormalAndSensitiveFollowTheSwitch(t *testing.T) {
	for _, cls := range []string{"normal", "sensitive"} {
		v := view(func(v *View) { v.Class = cls })
		if d := Decide(v, []string{cls}); d.Route != "automatic" || !d.Ready {
			t.Errorf("%s listed: %+v", cls, d)
		}
		if d := Decide(v, []string{"low", "security-patch"}); d.Route != "automatic (shadow)" || !d.Ready {
			t.Errorf("%s not listed: %+v", cls, d)
		}
	}
}

func TestPersonOnlyIsHuman(t *testing.T) {
	for _, auto := range [][]string{nil, policy.Classes} {
		d := Decide(view(func(v *View) { v.Class, v.PersonOnly = "sensitive", "why" }), auto)
		if d.Route != "human" || !d.Ready || !slices.Contains(d.Reasons, "why") {
			t.Errorf("%v: %+v", auto, d)
		}
	}
}

func TestSecurityPatchNeedsItsCheck(t *testing.T) {
	sp := func(check *policy.SecurityCheck) View {
		return view(func(v *View) { v.Class = "security-patch"; v.SecurityPatch = check })
	}
	ok := &policy.SecurityCheck{OK: true, Reasons: []string{}}
	if d := Decide(sp(ok), []string{"security-patch"}); d.Route != "automatic" {
		t.Errorf("%+v", d)
	}
	d := Decide(sp(&policy.SecurityCheck{OK: false, Reasons: []string{"CVE not fixed"}}), []string{"security-patch"})
	if d.Route != "human" || !strings.Contains(d.Reasons[0], "CVE not fixed") {
		t.Errorf("%+v", d)
	}
	if d := Decide(sp(nil), []string{"security-patch"}); d.Route != "human" {
		t.Errorf("%+v", d)
	}
	if d := Decide(sp(ok), nil); d.Route != "automatic (shadow)" {
		t.Errorf("%+v", d)
	}
}

func TestLowIgnoresSecurityPatchField(t *testing.T) {
	v := view(func(v *View) { v.SecurityPatch = &policy.SecurityCheck{OK: false, Reasons: []string{"x"}} })
	if d := Decide(v, []string{"low"}); d.Route != "automatic" {
		t.Fatalf("%+v", d)
	}
}

func TestNotReadyFirstReason(t *testing.T) {
	d := Decide(view(func(v *View) { v.Statuses = map[string]string{"ci": "failure", "security-scan": "success"} }), []string{"low"})
	if d.Ready || d.Route != "human" || d.Reasons[0] != "ci is failure" {
		t.Errorf("%+v", d)
	}
	d = Decide(view(func(v *View) { v.Statuses = map[string]string{"ci": "success"} }), []string{"low"})
	if d.Reasons[0] != "security-scan is missing" {
		t.Errorf("%+v", d)
	}
	d = Decide(view(func(v *View) { v.Verdicts = Verdicts{{"acceptance-tester", "changes"}, {"security", ""}} }), []string{"low"})
	if want := []string{"acceptance-tester review is changes", "security review is missing"}; !reflect.DeepEqual(d.Reasons, want) {
		t.Errorf("%+v", d)
	}
	d = Decide(view(func(v *View) { v.Class = "" }), []string{"low"})
	if d.Reasons[0] != "no route class on the head" {
		t.Errorf("%+v", d)
	}
}

func TestEachBlockerAlone(t *testing.T) {
	cases := []struct {
		change func(*View)
		text   string
	}{
		{func(v *View) { v.Behind = true }, "behind"},
		{func(v *View) { v.SecurityFindings = 2 }, "2 finding"},
		{func(v *View) { v.Rounds = 4 }, "round 4 is over the limit of 3"},
	}
	for _, c := range cases {
		d := Decide(view(c.change), []string{"low"})
		found := false
		for _, r := range d.Reasons {
			if strings.Contains(r, c.text) {
				found = true
			}
		}
		if d.Route != "human" || !d.Ready || !found {
			t.Errorf("%s: %+v", c.text, d)
		}
	}
}

func TestNoReviewersIsReadyButHuman(t *testing.T) {
	d := Decide(view(func(v *View) { v.Verdicts = Verdicts{}; v.SecurityReviewers = nil }), []string{"low"})
	if !d.Ready || d.Route != "human" || !slices.Contains(d.Reasons, "no security reviewer in the definition") {
		t.Fatalf("%+v", d)
	}
}

func TestReviewersWithoutSecurityAreHuman(t *testing.T) {
	d := Decide(view(func(v *View) {
		v.Verdicts = Verdicts{{"acceptance-tester", "pass"}, {"docs", "pass"}}
		v.SecurityReviewers = []string{}
	}), []string{"low"})
	if !d.Ready || d.Route != "human" {
		t.Fatalf("%+v", d)
	}
}

func TestThreeReviewers(t *testing.T) {
	with := func(vs Verdicts) View {
		return view(func(v *View) { v.Verdicts = vs; v.SecurityReviewers = []string{"appsec"} })
	}
	d := Decide(with(Verdicts{{"acceptance-tester", "pass"}, {"appsec", "pass"}, {"docs-style", "pass"}}), []string{"low"})
	if d.Route != "automatic" || !strings.Contains(d.Reasons[0], "every review pass") {
		t.Errorf("%+v", d)
	}
	d = Decide(with(Verdicts{{"acceptance-tester", "pass"}, {"appsec", "pass"}, {"docs-style", "changes"}}), []string{"low"})
	if d.Ready || d.Reasons[0] != "docs-style review is changes" {
		t.Errorf("%+v", d)
	}
	d = Decide(with(Verdicts{{"acceptance-tester", "pass"}, {"appsec", ""}, {"docs-style", "pass"}}), []string{"low"})
	if d.Reasons[0] != "appsec review is missing" {
		t.Errorf("%+v", d)
	}
}

func TestRoundsEqualToMax(t *testing.T) {
	if d := Decide(view(func(v *View) { v.Rounds = 3 }), []string{"low"}); d.Route != "automatic" {
		t.Fatalf("%+v", d)
	}
}

// TestReasonTexts pins the full reasons of representative heads: these texts are what the
// kfactory/decision status and the proof comment show.
func TestReasonTexts(t *testing.T) {
	spOK := &policy.SecurityCheck{OK: true, Reasons: []string{"bumps lib 1.2.3 to 1.2.4"}}
	cases := []struct {
		name  string
		view  View
		auto  []string
		route string
		want  []string
	}{
		{"automatic", view(nil), []string{"low"}, RouteAutomatic, []string{
			"class low, every required check success, every review pass, up to date, no security finding, round 1 of 3"}},
		{"shadow", view(nil), nil, RouteShadow, []string{
			"class low, every required check success, every review pass, up to date, no security finding, round 1 of 3",
			"class low is not switched on for automatic merges"}},
		{"security patch automatic", view(func(v *View) { v.Class = "security-patch"; v.SecurityPatch = spOK }),
			[]string{"security-patch"}, RouteAutomatic, []string{
				"class security-patch, every required check success, every review pass, up to date, no security finding, round 1 of 3",
				"the security patch check passed", "bumps lib 1.2.3 to 1.2.4"}},
		{"class not listed", view(func(v *View) { v.Class = "normal" }), []string{"low"}, RouteShadow, []string{
			"class normal, every required check success, every review pass, up to date, no security finding, round 1 of 3",
			"class normal is not switched on for automatic merges"}},
		{"behind", view(func(v *View) { v.Behind = true }), []string{"low"}, RouteHuman,
			[]string{"the branch is behind its base"}},
		{"security patch failing", view(func(v *View) {
			v.Class = "security-patch"
			v.SecurityPatch = &policy.SecurityCheck{OK: false, Reasons: []string{"a", "b"}}
		}), []string{"security-patch"}, RouteHuman, []string{"the security patch check failed: a; b"}},
		{"security patch failing without reason", view(func(v *View) {
			v.Class = "security-patch"
			v.SecurityPatch = &policy.SecurityCheck{OK: false}
		}), []string{"security-patch"}, RouteHuman, []string{"the security patch check failed: no reason given"}},
		{"security patch not run", view(func(v *View) { v.Class = "security-patch" }), []string{"security-patch"}, RouteHuman,
			[]string{"the security patch check did not run"}},
		{"rounds exceeded", view(func(v *View) { v.Rounds = 4 }), []string{"low"}, RouteHuman,
			[]string{"round 4 is over the limit of 3"}},
		{"findings", view(func(v *View) { v.SecurityFindings = 2 }), []string{"low"}, RouteHuman,
			[]string{"the security review has 2 finding(s)"}},
		{"missing then blockers", view(func(v *View) {
			v.Statuses = map[string]string{"ci": "pending"}
			v.Verdicts = Verdicts{{"acceptance-tester", "pass"}, {"security", ""}}
			v.Behind = true
		}), []string{"low"}, RouteHuman, []string{"ci is pending", "security-scan is missing",
			"security review is missing", "the branch is behind its base"}},
	}
	for _, c := range cases {
		d := Decide(c.view, c.auto)
		if d.Route != c.route || !reflect.DeepEqual(d.Reasons, c.want) {
			t.Errorf("%s: %+v, want route %q reasons %q", c.name, d, c.route, c.want)
		}
	}
}

func TestExhaustive(t *testing.T) {
	classes := []string{"low", "security-patch", "normal", "sensitive", ""}
	states := []string{"success", "failure", "pending", "skipped", ""}
	verdicts := []string{"pass", "changes", ""}
	patches := []*policy.SecurityCheck{nil, {OK: true, Reasons: []string{}}, {OK: false, Reasons: []string{"no"}}}
	n := 0
	for _, cls := range classes {
		for _, ci := range states {
			for _, tester := range verdicts {
				for _, sec := range verdicts {
					for _, behind := range []bool{false, true} {
						for _, findings := range []int{0, 1} {
							for _, rounds := range []int{1, 3, 4} {
								for _, sp := range patches {
									for _, isListed := range []bool{false, true} {
										statuses := map[string]string{"security-scan": "success"}
										if ci != "" {
											statuses["ci"] = ci
										}
										v := view(func(v *View) {
											v.Class, v.Statuses = cls, statuses
											v.Verdicts = Verdicts{{"acceptance-tester", tester}, {"security", sec}}
											v.Behind, v.SecurityFindings, v.Rounds, v.SecurityPatch = behind, findings, rounds, sp
										})
										var auto []string
										if isListed && cls != "" {
											auto = []string{cls}
										}
										d := Decide(v, auto)
										ready := ci == "success" && tester == "pass" && sec == "pass" && cls != ""
										qualifies := ready && !behind && findings == 0 &&
											rounds <= 3 && (cls != "security-patch" || (sp != nil && sp.OK))
										want := "human"
										if qualifies {
											want = "automatic (shadow)"
											if isListed {
												want = "automatic"
											}
										}
										if d.Ready != ready || d.Route != want || len(d.Reasons) == 0 {
											t.Fatalf("%+v auto %v: %+v", v, auto, d)
										}
										n++
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if n != 5*5*3*3*2*2*3*3*2 {
		t.Fatalf("%d combinations", n)
	}
}

type call struct {
	method, path string
	body         any
}

type answer struct {
	status int
	body   map[string]any
}

var squash = Commit{Title: "Add a greeting (#7)", Body: "Issue: #1"}

type fakeGitHub struct {
	answers []answer
	calls   []call
}

func (f *fakeGitHub) call(method, path string, body any) (int, map[string]any, error) {
	f.calls = append(f.calls, call{method, path, body})
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a.status, a.body, nil
}

func TestApprovesThenMerges(t *testing.T) {
	gh := &fakeGitHub{answers: []answer{{200, map[string]any{"id": 1}},
		{200, map[string]any{"sha": strings.Repeat("m", 40), "merged": true, "message": "Pull Request successfully merged"}}}}
	r, err := Execute(gh.call, "o/r", 7, head, squash)
	if err != nil || r != (Result{Merged: true, Status: 200, Message: "Pull Request successfully merged"}) {
		t.Fatalf("%+v %v", r, err)
	}
	c0 := gh.calls[0]
	body := c0.body.(map[string]any)
	if c0.method != "POST" || c0.path != "/repos/o/r/pulls/7/reviews" || body["event"] != "APPROVE" || body["commit_id"] != head {
		t.Errorf("%+v", c0)
	}
	if want := (call{"PUT", "/repos/o/r/pulls/7/merge", map[string]any{"sha": head, "merge_method": "squash", "commit_title": "Add a greeting (#7)", "commit_message": "Issue: #1"}}); !reflect.DeepEqual(gh.calls[1], want) {
		t.Errorf("%+v", gh.calls[1])
	}
}

func TestRefusalsReportedOnce(t *testing.T) {
	for _, c := range []struct {
		status  int
		message string
	}{{405, "Required status check is expected"}, {409, "Head branch was modified"},
		{403, "Resource not accessible by integration"}, {422, "Validation failed"}} {
		gh := &fakeGitHub{answers: []answer{{200, map[string]any{}}, {c.status, map[string]any{"message": c.message}}}}
		r, err := Execute(gh.call, "o/r", 7, head, squash)
		if err != nil || r.Merged || r.Status != c.status || !strings.Contains(r.Message, c.message) || len(gh.calls) != 2 {
			t.Errorf("%d: %+v %v", c.status, r, err)
		}
	}
}

func TestRefusedApprovalSkipsMerge(t *testing.T) {
	gh := &fakeGitHub{answers: []answer{{422, map[string]any{"message": "Can not approve your own pull request"}}}}
	r, err := Execute(gh.call, "o/r", 7, head, squash)
	if err != nil || r.Status != 422 || r.Merged || !strings.Contains(r.Message, "approval refused") || len(gh.calls) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func Test200WithoutMergedTrue(t *testing.T) {
	gh := &fakeGitHub{answers: []answer{{200, map[string]any{}}, {200, map[string]any{"merged": false, "message": "odd"}}}}
	if r, _ := Execute(gh.call, "o/r", 7, head, squash); r.Merged {
		t.Fatalf("%+v", r)
	}
}

// TestExecuteCallError: an error of the GitHub function is returned and stops the step.
func TestExecuteCallError(t *testing.T) {
	boom := errors.New("connection reset")
	n := 0
	gh := func(method, path string, body any) (int, map[string]any, error) { n++; return 0, nil, boom }
	if _, err := Execute(gh, "o/r", 7, head, squash); !errors.Is(err, boom) || n != 1 {
		t.Fatalf("%v after %d calls", err, n)
	}
}
