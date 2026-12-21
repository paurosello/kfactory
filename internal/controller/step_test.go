package controller

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

// nextStep as a table, one subtest per case.

const headH = "hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh"

// starterDef is the starter definition (the files kfactory init writes), as the controller loads it.
func starterDef(t *testing.T) *Def {
	t.Helper()
	rd, err := definition.LoadStarter()
	if err != nil {
		t.Fatal(err)
	}
	d, err := fromRules(rd)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// starterFiles is the starter definition's files, path -> text.
func starterFiles(t *testing.T) map[string]string {
	t.Helper()
	files, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

const routedFactory = `version: 1
stages:
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
`

// Exercise the router throughout the stage table.
func routedDef(t *testing.T) *Def {
	t.Helper()
	files := starterFiles(t)
	files[".kfactory/factory.yaml"] = routedFactory
	d, err := loadRepoDefinition(func(path string) (string, bool, error) {
		text, ok := files[path]
		return text, ok, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// variant is a definition built from the routed definition by editing it, validated again as the
// ConfigMap's reader would.
func variant(t *testing.T, change func(d *Def)) *Def {
	t.Helper()
	d := routedDef(t)
	raw, _ := json.Marshal(d)
	var c Def
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	change(&c)
	text, err := dumpDefinition(&c)
	if err != nil {
		t.Fatal(err)
	}
	out, err := loadsDefinition(text)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func reviewerRole(security bool, model string) DefRole {
	return DefRole{Kind: "reviewer", Description: "", Model: model, Security: security,
		Prompt: "Review the pull request head and post one review."}
}

type viewOpt func(*View)

func baseView(d *Def, opts ...viewOpt) View {
	v := View{Now: now0, Issue: IssueView{Number: 1, State: "open", Labels: []string{"kfactory"}, Title: "t", Body: "b", HTMLURL: "u"},
		Statuses: map[string]StatusView{}, Agents: map[string]AgentSummary{}, Definition: d, DefinitionOK: true,
		AutoClasses: []string{}, AgentCount: 2}
	for _, o := range opts {
		o(&v)
	}
	return v
}

func prv(opts ...func(*PRView)) *PRView {
	p := &PRView{Number: 2, State: "open", Draft: true, Head: headH, Base: "main", Labels: []string{}, NodeID: "PR_2", HTMLURL: "u"}
	for _, o := range opts {
		o(p)
	}
	return p
}

func st(state, description string, since ...float64) StatusView {
	s := now0 - 60
	if len(since) > 0 {
		s = since[0]
	}
	return StatusView{State: state, Description: description, Since: s}
}

func ag(role, phase, turnFor string, rnd int, head string) AgentSummary {
	return AgentSummary{Name: role + "-x", Phase: phase, TurnFor: turnFor, Round: rnd, Head: head, Error: "boom"}
}

func merged(maps ...map[string]StatusView) map[string]StatusView {
	out := map[string]StatusView{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

var (
	green  = map[string]StatusView{"ci": st("success", ""), "security-scan": st("success", "")}
	routed = map[string]StatusView{cRoute: st("success", "class=low preview=no")}
	inputs = &MergeInputs{}
	ready  = []string{"kfactory", "kfactory:ready"}
)

func withIssue(labels []string) viewOpt {
	return func(v *View) { v.Issue = IssueView{Number: 1, State: "open", Labels: labels} }
}
func withAgents(a map[string]AgentSummary) viewOpt { return func(v *View) { v.Agents = a } }
func withPR(p *PRView) viewOpt                     { return func(v *View) { v.PR = p } }
func withInputs(i *MergeInputs) viewOpt            { return func(v *View) { v.MergeInputs = i } }
func withAuto(a ...string) viewOpt                 { return func(v *View) { v.AutoClasses = a } }
func withRound(r int) viewOpt                      { return func(v *View) { v.Round = r } }

// readyView is a view of an issue with the ready label and a pull request, at round 1 unless set.
func readyView(d *Def, statuses map[string]StatusView, opts ...viewOpt) View {
	v := baseView(d, withIssue(ready), withPR(prv()), withRound(1))
	v.Statuses = statuses
	for _, o := range opts {
		o(&v)
	}
	return v
}

func check(t *testing.T, v View, action string, want ...func(Step) bool) Step {
	t.Helper()
	s := nextStep(v)
	if string(s.Action) != action {
		t.Fatalf("action %s, want %s: %+v", s.Action, action, s)
	}
	for i, w := range want {
		if !w(s) {
			t.Errorf("condition %d failed: %+v", i, s)
		}
	}
	return s
}

func TestNextStepTable(t *testing.T) {
	d := routedDef(t)
	active := []string{phasePending, phaseReady, phaseSessionOpen, phaseTurnSent}
	gate := func(phase, turnFor string) viewOpt {
		return withAgents(map[string]AgentSummary{"spec-gate": ag("spec-gate", phase, turnFor, 0, "")})
	}
	needsInfo := withIssue([]string{"kfactory", "kfactory:needs-info"})
	turnFor := func(s string) func(Step) bool { return func(x Step) bool { return x.TurnFor == s } }
	round := func(n int) func(Step) bool { return func(x Step) bool { return x.Round == n } }
	removeNI := func(b bool) func(Step) bool { return func(x Step) bool { return x.RemoveNeedsInfo == b } }
	reasonHas := func(s string) func(Step) bool { return func(x Step) bool { return strings.Contains(x.Reason, s) } }
	reasonIs := func(s string) func(Step) bool { return func(x Step) bool { return x.Reason == s } }
	roles := func(r ...string) func(Step) bool { return func(x Step) bool { return reflect.DeepEqual(x.Roles, r) } }
	head := func(h string) func(Step) bool { return func(x Step) bool { return x.Head == h } }
	human := func(b bool) func(Step) bool { return func(x Step) bool { return x.NeedsHuman == b } }
	routeIs := func(r string) func(Step) bool { return func(x Step) bool { return x.Decision.Route == r } }
	firstReasonHas := func(s string) func(Step) bool {
		return func(x Step) bool { return len(x.Decision.Reasons) > 0 && strings.Contains(x.Decision.Reasons[0], s) }
	}

	t.Run("test_1_spec_gate_first_turn", func(t *testing.T) {
		check(t, baseView(d), "spec_turn", turnFor("issue"), removeNI(false))
	})
	t.Run("test_1_spec_gate_running_waits", func(t *testing.T) {
		for _, phase := range active {
			check(t, baseView(d, gate(phase, "issue")), "wait")
		}
	})
	t.Run("test_1_spec_gate_answered_waits", func(t *testing.T) {
		check(t, baseView(d, gate("Idle", "issue")), "wait")
	})
	t.Run("test_1_needs_info_without_reply_waits", func(t *testing.T) {
		check(t, baseView(d, needsInfo, gate("Idle", "issue")), "wait")
	})
	t.Run("test_1_needs_info_reply_is_a_spec_turn", func(t *testing.T) {
		v := baseView(d, needsInfo, gate("Idle", "issue"))
		v.Reply = "1234"
		check(t, v, "spec_turn", turnFor("1234"), removeNI(true))
	})
	t.Run("test_1_recent_reply_waits_for_more_comments", func(t *testing.T) {
		v := baseView(d, needsInfo, gate("Idle", "issue"))
		v.Reply, v.ReplyAt = "1234", now0-59
		if s := check(t, v, "wait"); s.Until != now0+2 {
			t.Errorf("until %v", s.Until)
		}
		v.ReplyAt = now0 - 60
		check(t, v, "spec_turn", turnFor("1234"), removeNI(true))
		v = baseView(d, gate("Idle", "issue"))
		v.Reply, v.ReplyAt = "1234", now0-10
		check(t, v, "wait")
		// limits.replyWaitSeconds 0: the reply is read at once
		d0 := *d
		d0.Limits.ReplyWaitSeconds = 0
		v.Definition = &d0
		v.ReplyAt = now0
		check(t, v, "spec_turn", turnFor("1234"), removeNI(false))
	})
	t.Run("test_1_reply_already_answered_is_not_sent_again", func(t *testing.T) {
		v := baseView(d, needsInfo, gate("Idle", "1234"))
		v.Reply = "1234"
		check(t, v, "wait")
	})
	t.Run("test_1_restart_between_label_removal_and_turn", func(t *testing.T) {
		// needs-info already removed, turn not recorded yet: the same turn, without the removal
		v := baseView(d, gate("Idle", "issue"))
		v.Reply = "1234"
		check(t, v, "spec_turn", turnFor("1234"), removeNI(false))
	})
	t.Run("test_spec_gate_failed_gives_up", func(t *testing.T) {
		check(t, baseView(d, gate("Failed", "issue")), "give_up")
	})
	t.Run("test_2_ready_without_pr_is_author_round_1", func(t *testing.T) {
		check(t, baseView(d, withIssue(ready)), "author_turn", round(1), turnFor("round-1"))
	})
	t.Run("test_2_round_1_sent_waits", func(t *testing.T) {
		check(t, baseView(d, withIssue(ready), withAgents(map[string]AgentSummary{"author": ag("author", "Idle", "round-1", 1, "")})), "wait")
		check(t, baseView(d, withIssue(ready), withAgents(map[string]AgentSummary{"author": ag("author", "TurnSent", "round-1", 1, "")})), "wait")
	})
	t.Run("test_3_head_without_route_starts_router", func(t *testing.T) {
		check(t, readyView(d, nil), "start_router", head(headH))
	})
	t.Run("test_3_router_running_waits_and_failed_gives_up", func(t *testing.T) {
		check(t, readyView(d, nil, withAgents(map[string]AgentSummary{"router": ag("router", "TurnSent", "", 0, headH)})), "wait")
		check(t, readyView(d, nil, withAgents(map[string]AgentSummary{"router": ag("router", "Failed", "", 0, headH)})), "give_up")
	})
	previewRoute := map[string]StatusView{cRoute: st("success", "class=normal preview=yes")}
	previewPR := withPR(prv(func(p *PRView) { p.Labels = []string{"preview"} }))
	t.Run("test_4_waits_for_checks_without_the_preview", func(t *testing.T) {
		check(t, readyView(d, previewRoute), "wait", reasonIs("waiting for ci, security-scan"))
		check(t, readyView(d, merged(routed, map[string]StatusView{"ci": st("pending", "")})), "wait")
		check(t, readyView(d, merged(previewRoute, green)), "start_reviewers", roles("acceptance-tester", "security"))
	})
	t.Run("test_4_stale_preview_label_removed_before_security_passes", func(t *testing.T) {
		check(t, readyView(d, nil, previewPR), "remove_preview_label")
		check(t, readyView(d, previewRoute, previewPR), "remove_preview_label")
		check(t, readyView(d, merged(previewRoute, green), previewPR), "remove_preview_label")
		check(t, readyView(d, merged(routed, green, map[string]StatusView{"kfactory/security": st("success", "")}), previewPR),
			"remove_preview_label")
	})
	t.Run("test_stale_preview_label_removed_before_anything_else", func(t *testing.T) {
		// a new head from a running author turn, or from a person's push, has no statuses yet
		busy := withAgents(map[string]AgentSummary{"author": ag("author", "TurnSent", "round-2", 2, "")})
		check(t, readyView(d, nil, previewPR, busy), "remove_preview_label")
		check(t, readyView(d, nil, previewPR, withIssue([]string{"kfactory", "kfactory:ready", "kfactory:needs-human"})), "remove_preview_label")
		check(t, readyView(d, nil, previewPR, withIssue([]string{"kfactory:ready"})), "remove_preview_label")
		check(t, readyView(d, map[string]StatusView{cDecision: st("success", "not ready")}, previewPR), "remove_preview_label")
	})
	securityPassed := merged(previewRoute, green, map[string]StatusView{"kfactory/security": st("success", "")})
	running := withAgents(map[string]AgentSummary{"acceptance-tester": ag("acceptance-tester", "TurnSent", "", 0, headH),
		"security": ag("security", "Done", "", 0, headH)})
	t.Run("test_5a_preview_label_added_once_security_passes", func(t *testing.T) {
		check(t, readyView(d, securityPassed, running), "add_preview_label")
		check(t, readyView(d, securityPassed, running, previewPR), "wait", reasonHas("acceptance-tester"))
		changes := merged(previewRoute, green, map[string]StatusView{"kfactory/security": st("failure", ""), "kfactory/acceptance-tester": st("success", "")})
		check(t, readyView(d, changes), "author_turn", round(2), reasonHas("security"))
	})
	t.Run("test_6a_preview_timed_from_the_security_verdict", func(t *testing.T) {
		statuses := merged(securityPassed, map[string]StatusView{"kfactory/acceptance-tester": st("success", ""),
			"kfactory/security": st("success", "", now0-10)})
		s := check(t, readyView(d, statuses, previewPR), "wait", reasonIs("waiting for argocd/preview"))
		if s.Until != now0-10+1800+1 {
			t.Error(s.Until)
		}
		statuses["argocd/preview"] = st("success", "")
		check(t, readyView(d, statuses, previewPR), "gather")
	})
	t.Run("test_4_preview_not_waited_for_without_preview", func(t *testing.T) {
		check(t, readyView(d, merged(routed, green)), "start_reviewers", roles("acceptance-tester", "security"))
	})
	t.Run("test_4_checks_failure_is_next_round", func(t *testing.T) {
		check(t, readyView(d, merged(routed, green, map[string]StatusView{"ci": st("failure", "")})), "author_turn",
			round(2), turnFor("round-2"), reasonHas("ci"))
	})
	reviewed := func(securitySince float64, preview StatusView) map[string]StatusView {
		old := map[string]StatusView{cRoute: st("success", "class=normal preview=yes", now0-4000),
			"ci": st("success", "", now0-4000), "security-scan": st("success", "", now0-4000)}
		return merged(old, map[string]StatusView{"kfactory/acceptance-tester": st("success", ""),
			"kfactory/security": st("success", "", securitySince), "argocd/preview": preview})
	}
	t.Run("test_6a_preview_failure_waits_until_the_time_limit", func(t *testing.T) {
		statuses := reviewed(now0-1799, st("failure", ""))
		check(t, readyView(d, statuses, previewPR), "wait", reasonHas("argocd/preview"))
		statuses["argocd/preview"] = st("error", "")
		check(t, readyView(d, statuses, previewPR), "wait")
		statuses["argocd/preview"] = st("success", "")
		check(t, readyView(d, statuses, previewPR), "gather")
	})
	t.Run("test_6a_preview_failure_after_the_time_limit_is_next_round", func(t *testing.T) {
		statuses := reviewed(now0-1801, st("failure", ""))
		check(t, readyView(d, statuses, previewPR), "author_turn", round(2), reasonHas("failed: argocd/preview"))
		check(t, readyView(d, statuses, withRound(3), withInputs(inputs), previewPR), "finish", human(true), firstReasonHas("argocd/preview"))
	})
	t.Run("test_6a_preview_never_reported_needs_a_person", func(t *testing.T) {
		statuses := reviewed(now0-1801, StatusView{})
		delete(statuses, "argocd/preview")
		check(t, readyView(d, statuses, withInputs(inputs), previewPR), "finish", human(true), firstReasonHas("argocd/preview never reported"))
	})
	t.Run("test_4_ci_failure_never_starts_the_preview", func(t *testing.T) {
		statuses := merged(previewRoute, green, map[string]StatusView{"ci": st("failure", "")})
		check(t, readyView(d, statuses), "author_turn", round(2), reasonIs("failed: ci"))
	})
	t.Run("test_4_checks_timeout_missing_check_needs_a_person", func(t *testing.T) {
		statuses := map[string]StatusView{cRoute: st("success", "class=low preview=no", now0-1801), "ci": st("success", "")}
		check(t, readyView(d, statuses, withInputs(inputs)), "finish", human(true), firstReasonHas("security-scan never reported"))
		statuses[cRoute] = st("success", "class=low preview=no", now0-1799)
		check(t, readyView(d, statuses), "wait")
	})
	t.Run("test_5_green_starts_both_reviewers_or_the_missing_one", func(t *testing.T) {
		check(t, readyView(d, merged(routed, green)), "start_reviewers", roles("acceptance-tester", "security"), head(headH))
		check(t, readyView(d, merged(routed, green), withAgents(map[string]AgentSummary{"acceptance-tester": ag("acceptance-tester", "Done", "", 0, headH)})),
			"start_reviewers", roles("security"))
	})
	t.Run("test_5_reviewers_running_wait", func(t *testing.T) {
		agents := map[string]AgentSummary{"acceptance-tester": ag("acceptance-tester", "TurnSent", "", 0, headH), "security": ag("security", "TurnSent", "", 0, headH)}
		check(t, readyView(d, merged(routed, green), withAgents(agents)), "wait")
	})
	changesTester := merged(routed, green, map[string]StatusView{"kfactory/acceptance-tester": st("failure", ""), "kfactory/security": st("success", "")})
	t.Run("test_6_changes_is_next_round", func(t *testing.T) {
		check(t, readyView(d, changesTester, withRound(2)), "author_turn", round(3), turnFor("round-3"), reasonHas("acceptance-tester"))
	})
	t.Run("test_6_next_round_already_sent_waits", func(t *testing.T) {
		check(t, readyView(d, changesTester, withAgents(map[string]AgentSummary{"author": ag("author", "Idle", "round-2", 2, "")})), "wait")
		check(t, readyView(d, changesTester, withAgents(map[string]AgentSummary{"author": ag("author", "TurnSent", "round-2", 2, "")})), "wait")
	})
	t.Run("test_6_round_limit_goes_to_finish_with_needs_human", func(t *testing.T) {
		statuses := merged(routed, green, map[string]StatusView{"kfactory/acceptance-tester": st("success", ""), "kfactory/security": st("failure", "")})
		check(t, readyView(d, statuses, withRound(3)), "gather")
		s := check(t, readyView(d, statuses, withRound(3), withInputs(inputs)), "finish", human(true), routeIs("human"),
			firstReasonHas("round limit 3 reached"))
		if s.Decision.Ready {
			t.Error("not ready")
		}
	})
	t.Run("test_6_round_limit_on_failed_check_and_on_timeout", func(t *testing.T) {
		check(t, readyView(d, merged(routed, green, map[string]StatusView{"ci": st("failure", "")}), withRound(3), withInputs(inputs)),
			"finish", human(true), firstReasonHas("ci"))
		statuses := map[string]StatusView{cRoute: st("success", "class=low preview=no", now0-4000)}
		check(t, readyView(d, statuses, withRound(3), withInputs(inputs)), "finish", human(true))
	})
	bothPass := merged(routed, green, map[string]StatusView{"kfactory/acceptance-tester": st("success", ""), "kfactory/security": st("success", "")})
	t.Run("test_7_both_pass_gathers_then_finishes", func(t *testing.T) {
		check(t, readyView(d, bothPass), "gather")
		check(t, readyView(d, bothPass, withInputs(inputs)), "finish", human(false), routeIs("automatic (shadow)"))
		check(t, readyView(d, bothPass, withInputs(inputs), withAuto("low")), "finish", routeIs("automatic"))
		s := check(t, readyView(d, merged(bothPass, map[string]StatusView{cRoute: st("success", "class=normal preview=no")}),
			withInputs(inputs), withAuto("low", "normal")), "finish", routeIs("human"))
		if !s.Decision.Ready {
			t.Error("ready")
		}
	})
	t.Run("inline security findings override pass but missing evidence alone goes to a person", func(t *testing.T) {
		statuses := merged(bothPass, map[string]StatusView{cRoute: st("success", "class=security-patch preview=no")})
		check(t, readyView(d, statuses, withInputs(&MergeInputs{SecurityFindings: 1})), "author_turn")
		check(t, readyView(d, statuses, withInputs(&MergeInputs{}), withAuto("security-patch")), "finish", routeIs("human"))
	})
	t.Run("test_7_behind_on_automatic_route_updates_branch", func(t *testing.T) {
		behind := &MergeInputs{Behind: true}
		check(t, readyView(d, bothPass, withInputs(behind), withAuto("low")), "update_branch", head(headH))
		// shadow or human route: a person updates; the gate records why it is not automatic
		check(t, readyView(d, bothPass, withInputs(behind)), "finish", routeIs("human"),
			func(s Step) bool { return slices.Contains(s.Decision.Reasons, "the branch is behind its base") })
	})
	t.Run("base conflict honors round budget, restart and decline", func(t *testing.T) {
		inputs := &MergeInputs{Behind: true, ConflictBase: strings.Repeat("b", 40)}
		v := readyView(d, bothPass, withInputs(inputs), withAuto("low"))
		s := check(t, v, "author_turn")
		if s.TurnFor != "resolve-2-"+v.PR.Head+"-"+inputs.ConflictBase || !strings.Contains(turnText("author", "author", s.TurnFor, 2), "resolve_base") {
			t.Fatal(s)
		}
		v.Agents = map[string]AgentSummary{"author": ag("author", "Idle", s.TurnFor, 2, "")}
		check(t, v, "wait")
		v.Declined = &Declined{Round: 2}
		check(t, v, "finish", human(true), firstReasonHas("declined round 2"))
		check(t, readyView(d, bothPass, withRound(3), withInputs(inputs), withAuto("low")), "finish", human(true), firstReasonHas("round limit"))
	})
	t.Run("test_7_gate_set_waits", func(t *testing.T) {
		check(t, readyView(d, merged(routed, green, map[string]StatusView{cDecision: st("success", "ready: low, human")})), "wait")
	})
	t.Run("test_round_from_merge_commit_head", func(t *testing.T) {
		var a, b Commit
		a.Commit.Message = "x\n\nKfactory-Round: 2"
		b.Commit.Message = "Merge branch 'main'"
		if prRound([]Commit{a, b}) != 2 || prRound(nil) != 0 {
			t.Error(prRound([]Commit{a, b}))
		}
	})
	t.Run("test_8_cleanup", func(t *testing.T) {
		check(t, baseView(d, func(v *View) { v.Issue = IssueView{Number: 1, State: "closed", Labels: ready} }), "cleanup")
		check(t, readyView(d, nil, withPR(prv(func(p *PRView) { p.State, p.Merged = "closed", true }))), "cleanup", reasonIs("pull request merged"))
		check(t, readyView(d, nil, withPR(prv(func(p *PRView) { p.State = "closed" }))), "cleanup", reasonIs("pull request closed"))
		check(t, readyView(d, nil, withPR(prv(func(p *PRView) { p.State = "closed" })), func(v *View) { v.AgentCount = 0 }), "wait")
	})
	t.Run("test_3_router_done_without_readable_route_gives_up", func(t *testing.T) {
		check(t, readyView(d, map[string]StatusView{cRoute: st("success", "class=bogus preview=maybe")},
			withAgents(map[string]AgentSummary{"router": ag("router", "Done", "", 0, headH)})), "give_up")
	})
	t.Run("test_needs_human_waits", func(t *testing.T) {
		check(t, baseView(d, withIssue(append(append([]string{}, ready...), "kfactory:needs-human")), withPR(prv())), "wait")
	})
	t.Run("test_author_failed_gives_up", func(t *testing.T) {
		check(t, readyView(d, nil, withAgents(map[string]AgentSummary{"author": ag("author", "Failed", "round-2", 2, "")})), "give_up")
	})

	// the definition's stages

	t.Run("test_no_gate_goes_straight_to_the_author", func(t *testing.T) {
		nd := variant(t, func(d *Def) { d.Stages.Gate = nil; delete(d.Roles, "spec-gate") })
		check(t, baseView(nd), "author_turn", round(1))
		// the needsInfo and ready labels are not used
		check(t, baseView(nd, needsInfo), "author_turn", round(1))
	})
	t.Run("test_no_route_sets_the_floor", func(t *testing.T) {
		nd := variant(t, func(d *Def) { d.Stages.Route = nil; delete(d.Roles, "router") })
		check(t, readyView(nd, nil), "set_route", head(headH))
		check(t, readyView(nd, merged(routed, green)), "start_reviewers")
	})
	t.Run("test_route_stage_names_the_router_role", func(t *testing.T) {
		check(t, readyView(d, nil), "start_router", func(s Step) bool { return s.Role == "router" }, head(headH))
	})
	t.Run("test_zero_reviewers_goes_from_checks_to_decide", func(t *testing.T) {
		nd := variant(t, func(d *Def) {
			d.Stages.Review = []string{}
			delete(d.Roles, "acceptance-tester")
			delete(d.Roles, "security")
		})
		check(t, readyView(nd, merged(routed, green)), "gather")
		s := check(t, readyView(nd, merged(routed, green), withInputs(inputs), withAuto("low")), "finish", human(false),
			routeIs("human")) // no security reviewer: always a person
		if !s.Decision.Ready {
			t.Errorf("%+v", s)
		}
	})
	t.Run("test_three_reviewers_with_a_custom_name", func(t *testing.T) {
		nd := variant(t, func(d *Def) {
			d.Stages.Review = []string{"acceptance-tester", "appsec", "docs-style"}
			delete(d.Roles, "security")
			d.Roles["appsec"] = reviewerRole(true, "security")
			d.Roles["docs-style"] = reviewerRole(false, "default")
		})
		check(t, readyView(nd, merged(routed, green)), "start_reviewers", roles("acceptance-tester", "appsec", "docs-style"))
		statuses := merged(routed, green, map[string]StatusView{"kfactory/acceptance-tester": st("success", ""), "kfactory/appsec": st("success", "")})
		check(t, readyView(nd, statuses, withAgents(map[string]AgentSummary{"docs-style": ag("docs-style", "TurnSent", "", 0, headH),
			"acceptance-tester": ag("acceptance-tester", "Done", "", 0, headH), "appsec": ag("appsec", "Done", "", 0, headH)})), "wait", reasonHas("docs-style"))
		// a status of a role that is not in the definition does not count
		check(t, readyView(nd, merged(statuses, map[string]StatusView{"kfactory/docs-style": st("failure", ""), "kfactory/security": st("failure", "")})),
			"author_turn", round(2), reasonIs("changes from docs-style review"))
		check(t, readyView(nd, merged(statuses, map[string]StatusView{"kfactory/docs-style": st("success", ""), "kfactory/security": st("failure", "")}),
			withInputs(inputs), withAuto("low")), "finish", routeIs("automatic"))
	})
	t.Run("test_limits_and_labels_come_from_the_definition", func(t *testing.T) {
		nd := variant(t, func(d *Def) {
			d.Limits.Rounds = 1
			d.Limits.ChecksTimeoutSeconds = 60
			d.Labels.NeedsHuman = "factory:person"
			d.Checks.Required = []string{"build"}
		})
		statuses := map[string]StatusView{cRoute: st("success", "class=low preview=no", now0-61)}
		check(t, readyView(nd, statuses, withInputs(inputs)), "finish", human(true), firstReasonHas("no result within 60s: build"))
		check(t, baseView(nd, withPR(prv()), withIssue(append(append([]string{}, ready...), "factory:person"))), "wait",
			reasonIs("with a person (factory:person)"))
	})
	t.Run("test_invalid_definition_starts_no_new_issue", func(t *testing.T) {
		invalidDef := func(v *View) { v.DefinitionOK = false }
		check(t, baseView(d, invalidDef, func(v *View) { v.AgentCount = 0 }), "wait")
		// in flight: an Agent or a pull request
		check(t, baseView(d, invalidDef, func(v *View) { v.AgentCount = 1 }), "spec_turn")
		check(t, readyView(d, nil, invalidDef, func(v *View) { v.AgentCount = 0 }), "start_router")
	})
	t.Run("test_declined_round_goes_to_a_person", func(t *testing.T) {
		declined := &Declined{Round: 2, Text: "Out of scope.", URL: "u"}
		author := withAgents(map[string]AgentSummary{"author": ag("author", "Idle", "round-2", 2, "")})
		dec := func(v *View) { v.Declined = declined }
		check(t, readyView(d, changesTester, author, dec), "gather")
		s := check(t, readyView(d, changesTester, author, dec, withInputs(inputs)), "finish", human(true))
		if s.Handoff != "the author declined round 2" || s.Decision.Reasons[0] != "the author declined round 2" || s.Declined != declined {
			t.Errorf("%+v", s)
		}
		// not for another round than the one the Agent was asked for, and not once its head came
		check(t, readyView(d, changesTester, withAgents(map[string]AgentSummary{"author": ag("author", "Idle", "round-3", 3, "")}), dec),
			"author_turn", round(2))
		check(t, readyView(d, changesTester, withRound(2), author, dec), "author_turn", round(3))
		// the turn is still running: wait for it to end
		check(t, readyView(d, changesTester, withAgents(map[string]AgentSummary{"author": ag("author", "TurnSent", "round-2", 2, "")}), dec), "wait")
	})
	t.Run("test_helpers", func(t *testing.T) {
		if r := parseRoute("class=security-patch preview=no"); r == nil || *r != (Route{"security-patch", false}) {
			t.Errorf("%v", r)
		}
		if parseRoute("class=bogus preview=no") != nil || parseRoute("") != nil {
			t.Error("unreadable routes")
		}
		if got := agentName("router", "o/r", 12, headH); got != "router-r-12-hhhhhhh" {
			t.Error(got)
		}
		long := agentName("acceptance-tester", "o/"+strings.Repeat("x", 80), 12, headH)
		if len(long) > 63 || !strings.HasPrefix(long, "acceptance-tester-x") || !strings.HasSuffix(long, "-12-hhhhhhh") {
			t.Error(long)
		}
		longestRole := "a" + strings.Repeat("b", 19)
		if got := agentName(longestRole, "o/"+strings.Repeat("x", 80), 99999, headH); len(got) > 63 {
			t.Error(got)
		}
		if got := agentName("spec-gate", "o/Repo", 4, ""); !strings.HasPrefix(got, "spec-gate-repo-") {
			t.Error(got)
		}
		if n, text, ok := parseDecline("**kfactory author: no change in round 2**\n\nNot needed."); !ok || n != 2 || text != "Not needed." {
			t.Error(n, text, ok)
		}
		if _, _, ok := parseDecline("I say **kfactory author: no change in round 2**"); ok {
			t.Error("a decline marker not at the start")
		}
		pattern := reviewPattern([]string{"acceptance-tester", "docs-style"})
		if m := pattern.FindStringSubmatch("**kfactory docs-style review: pass**"); m == nil || m[1] != "docs-style" || m[2] != "pass" {
			t.Error(m)
		}
		if pattern.MatchString("**kfactory security review: pass**") || reviewPattern(nil) != nil {
			t.Error("reviewPattern")
		}
	})
}

// Only a comment of the factory's own App makes an earlier comment by a person no reply; another
// bot's comment is neither a reply nor the end of one.
func TestPersonReply(t *testing.T) {
	const factory = "kfactory-author[bot]"
	person := ghComment{ID: 1, User: &ghUser{Login: "alice", Type: "User"}, CreatedAt: "2030-03-17T17:46:40Z"}
	own := ghComment{ID: 2, User: &ghUser{Login: factory, Type: "Bot"}, CreatedAt: "2030-03-17T17:46:41Z"}
	other := ghComment{ID: 3, User: &ghUser{Login: "tracker-sync[bot]", Type: "Bot"}, CreatedAt: "2030-03-17T17:46:42Z"}
	// A bot known only by its type, whose name is the factory's slug, is still another bot.
	typed := ghComment{ID: 4, User: &ghUser{Login: "kfactory-author", Type: "Bot"}, CreatedAt: "2030-03-17T17:46:43Z"}
	for _, tc := range []struct {
		name     string
		comments []ghComment
		factory  string
		want     string
	}{
		{"none", nil, factory, ""},
		{"person after the factory", []ghComment{own, person}, factory, "1"},
		{"bot after the reply", []ghComment{own, person, other, typed}, factory, "1"},
		{"bot before the reply", []ghComment{own, other, person}, factory, "1"},
		{"factory after the reply", []ghComment{person, own}, factory, ""},
		{"factory, then a bot, after the reply", []ghComment{person, own, other}, factory, ""},
		{"bot alone", []ghComment{own, other}, factory, ""},
		{"factory login unknown: factory after the reply", []ghComment{person, own}, "", ""},
		{"factory login unknown: bot after the reply", []ghComment{own, person, other}, "", ""},
		{"factory login unknown: person last", []ghComment{own, other, person}, "", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantAt := 0.0
			if tc.want != "" {
				wantAt = now0
			}
			if id, at := personReply(tc.comments, tc.factory); id != tc.want || at != wantAt {
				t.Errorf("got %q at %v, want %q at %v", id, at, tc.want, wantAt)
			}
		})
	}
}
