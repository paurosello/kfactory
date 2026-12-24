package controller

import (
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/paurosello/kfactory/internal/merge"
	"github.com/paurosello/kfactory/internal/runs"
)

// Run records never enter the decision engine. A failed write is retried by
// observing again, not by replaying the action it described.
type runPass struct {
	c         *Controller
	store     RunStore
	byIssue   map[int][]runs.Run // immutable while issue workers are running
	failed    atomic.Bool
	completed atomic.Bool
}

func (p *runPass) report(err error) {
	if err != nil {
		p.c.logf(fmt.Sprintf("observing runs for %s: %v", p.c.cfg.Repo, err))
		p.failed.Store(true)
	}
}

func (c *Controller) startRuns() *runPass {
	store, ok := c.kube.(RunStore)
	if !c.cfg.RunsEnabled || !ok {
		return nil
	}
	p := &runPass{c: c, store: store, byIssue: map[int][]runs.Run{}}
	list, err := store.ListRuns(c.cfg.Repo)
	if err != nil {
		p.report(err)
		c.schedule(c.now() + 60)
		return nil // never create duplicates from an incomplete list
	}
	for _, r := range list {
		if r.Spec.Repository != c.cfg.Repo || r.Spec.Issue <= 0 {
			continue
		}
		if terminal(r.Status) {
			at := parseISO(r.Status.CompletedAt)
			if at > 0 {
				expiry := at + float64(c.cfg.RunsRetentionDays)*86400
				if expiry <= c.now() {
					p.report(store.DeleteRun(r))
				} else {
					c.schedule(expiry)
				}
			}
			continue
		}
		p.byIssue[r.Spec.Issue] = append(p.byIssue[r.Spec.Issue], r)
	}
	return p
}

func terminal(s runs.Status) bool { return s.Phase == "Merged" || s.Phase == "Closed" }

// Closing an issue (including by merge) removes it from the trigger list.
// Revisit unfinished records even after a restart with no remaining Agents.
// The records of a feature that could not be read this time stay as they are.
func (c *Controller) finishRuns(issues map[int]ghIssue) {
	p := c.runs
	if p == nil {
		return
	}
	defer func() { c.runs = nil }()
	for n, records := range p.byIssue {
		if _, ok := issues[n]; ok {
			continue
		}
		for _, r := range records {
			if c.feats != nil && (c.feats.skip[n] || c.feats.skip[r.Status.Parent]) {
				continue
			}
			p.report(guard(func() error { return p.detached(r) }))
		}
	}
	if p.completed.Load() {
		// Newly terminal records were not present when startRuns scheduled retention.
		c.schedule(c.now() + float64(c.cfg.RunsRetentionDays)*86400)
	}
	if p.failed.Load() {
		c.schedule(c.now() + 60)
	}
}

func (p *runPass) detached(r runs.Run) error {
	c := p.c
	var issue ghIssue
	if err := c.github("GET", fmt.Sprintf("/repos/%s/issues/%d", c.cfg.Repo, r.Spec.Issue), nil, "", &issue); err != nil {
		return err
	}
	var pr *ghPull
	if r.Status.PullRequest != 0 {
		pr = &ghPull{}
		if err := c.github("GET", fmt.Sprintf("/repos/%s/pulls/%d", c.cfg.Repo, r.Status.PullRequest), nil, "", pr); err != nil {
			return err
		}
	} else {
		var err error
		if pr, err = c.pullOf(r.Spec.Issue); err != nil {
			return err
		}
	}
	status := r.Status
	status.Phase, status.Reason, status.Deadline, status.WaitsFor = "Paused", "TriggerRemoved", "", nil
	if issue.State == "closed" {
		status.Reason = "IssueClosed"
		if pr == nil {
			status.Phase = "Closed"
		}
	}
	if pr != nil {
		setPull(&status, &PRView{Number: pr.Number, Head: pr.Head.SHA, State: pr.State, Merged: deref(pr.MergedAt) != "", MergeSHA: pr.MergeSHA})
	}
	return p.save(r, status, issue.Title)
}

func (p *runPass) observe(issue ghIssue, v View, step Step, stepErr error) {
	p.report(guard(func() error {
		var run runs.Run
		for _, candidate := range p.byIssue[issue.Number] {
			if v.PR != nil && candidate.Status.PullRequest != 0 && candidate.Status.PullRequest != v.PR.Number {
				// A replacement PR must never inherit the previous PR's verdicts.
				p.report(p.detached(candidate))
				continue
			}
			run = candidate
		}
		if run.Name == "" {
			// A closed PR can remain on an open labelled issue indefinitely.
			// Do not recreate an expired terminal record on every poll.
			if (v.PR != nil && v.PR.State == "closed") || (stepErr != nil && step.Action == "") {
				return nil
			}
			run.Name = fmt.Sprintf("kfactory-%s-%d-%s", repoKey(p.c.cfg.Repo), issue.Number, uuid4()[:8])
			run.Spec = runs.Spec{Repository: p.c.cfg.Repo, Issue: issue.Number}
			created, err := p.store.CreateRun(run)
			if err != nil {
				return err
			}
			run = created
		}
		status := run.Status
		if status.PullRequest != 0 && v.PR == nil {
			// The branch lookup may lag GitHub or stop returning a deleted branch.
			// Resolve the original PR by number instead of attributing new work
			// to the wrong head.
			if stepErr != nil {
				return stepErr
			}
			return p.detached(run)
		}
		if stepErr != nil {
			if step.Action == actionFinish {
				// Preserve the decision even when its delivery failed.
				status = observedStatus(status, v, step)
			}
			status.Phase, status.Reason, status.Deadline = "Waiting", "RetryPending", ""
			if v.PR != nil {
				setPull(&status, v.PR)
			}
		} else {
			status = observedStatus(status, v, step)
		}
		return p.save(run, status, issue.Title)
	}))
}

func (p *runPass) save(r runs.Run, s runs.Status, title string) error {
	stamp := iso(p.c.now())
	if s.StartedAt == "" {
		s.StartedAt = stamp
	}
	s.Title = ""
	if p.c.cfg.RunsIncludeTitles {
		s.Title = truncate(title, 200)
	}
	if s.Phase == "NeedsHuman" && s.FirstHandoffAt == "" {
		s.FirstHandoffAt = stamp
	}
	if terminal(s) {
		s.CompletedAt = stamp
		p.completed.Store(true)
	}
	if reflect.DeepEqual(s, r.Status) {
		return nil
	}
	if s.Phase != r.Status.Phase || s.Stage != r.Status.Stage || s.Reason != r.Status.Reason || s.Head != r.Status.Head || s.Round != r.Status.Round {
		s.LastTransitionAt = stamp
	}
	r.Status = s
	_, err := p.store.UpdateRunStatus(r)
	return err
}

func setPull(s *runs.Status, pr *PRView) {
	if pr.Head != s.Head {
		s.Head = pr.Head
		s.Classification, s.DefinitionSHA = "", ""
		s.Checks, s.Reviews, s.Decision = nil, nil, nil
	}
	s.PullRequest = pr.Number
	if pr.Merged {
		s.Phase, s.Reason, s.Deadline, s.MergeSHA = "Merged", "PullRequestMerged", "", pr.MergeSHA
	} else if pr.State == "closed" {
		s.Phase, s.Reason, s.Deadline = "Closed", "PullRequestClosed", ""
	}
}

func observedStatus(s runs.Status, v View, step Step) runs.Status {
	if v.PR != nil {
		setPull(&s, v.PR)
		if terminal(s) {
			return s
		}
	}
	d := v.Definition
	s.DefinitionSHA = d.sourceSHA()
	s.Round = max(v.Round, step.Round, v.Agents[d.Stages.Author].Round)
	s.Deadline = ""
	s.WaitsFor = step.WaitsFor
	if v.Sub != nil {
		s.Parent = v.Sub.Parent
	}
	if step.Until != 0 {
		s.Deadline = iso(step.Until)
	}
	if v.PR != nil {
		summarizeEvidence(&s, v)
	}
	s.Phase, s.Reason = "Running", ""
	switch step.Action {
	case actionSpecTurn:
		s.Stage = "gate"
	case actionAuthorTurn:
		s.Stage = "author"
	case actionStartRouter, actionSetRoute:
		s.Stage = "route"
	case actionStartReviewers:
		s.Stage = "review"
	case actionUpdateBranch:
		s.Stage = "decide"
	case actionCreateBranch, actionOpenFinal, actionNoteSubs:
		s.Stage = "author"
	case actionHandOff:
		s.Phase, s.Reason = "NeedsHuman", "Handoff"
	case actionGiveUp:
		s.Phase, s.Reason = "NeedsHuman", "AgentFailed"
	case actionResumeDelivery:
		s.Stage, s.Phase, s.Reason = "decide", "Waiting", "ReviewRequested"
	case actionFinish:
		route := step.Decision.Route
		if route == merge.RouteShadow {
			route = "shadow"
		}
		s.Decision = &runs.Decision{Route: route, Ready: step.Decision.Ready}
		s.Stage, s.Phase, s.Reason = "decide", "Waiting", "ReviewRequested"
		if step.NeedsHuman {
			s.Phase, s.Reason = "NeedsHuman", "Handoff"
		} else if step.Decision.Ready {
			s.Phase, s.Reason = "Ready", "DecisionPublished"
		}
	case actionWait:
		s.Reason = step.WaitCode
		if step.WaitStage != "" {
			s.Stage = step.WaitStage
		}
		switch step.WaitCode {
		case "Handoff":
			s.Phase = "NeedsHuman"
		case "TriggerRemoved":
			s.Phase = "Paused"
		case "InvalidDefinition":
			s.Phase = "Pending"
		case "AwaitingReply", "NeedsApproval":
			s.Phase = "NeedsInput"
		case "AgentRunning", "ReviewsPending":
			s.Phase = "Running"
		case "DecisionPublished":
			s.Phase = "Waiting"
			if v.Statuses[cDecision].State == "success" {
				s.Phase = "Ready"
			}
		default:
			s.Phase = "Waiting"
		}
	}
	return s
}

// Use the controller's current-head statuses, never the Agent's Done phase.
func summarizeEvidence(s *runs.Status, v View) {
	s.Classification = ""
	if route := v.route(); route != nil {
		s.Classification = route.Class
	}
	s.Checks = &runs.Checks{}
	for _, name := range v.Definition.Checks.Required {
		switch st := v.Statuses[name]; {
		case st.State == "success":
			s.Checks.Passed++
		case st.State == "failure" || st.State == "error":
			s.Checks.Failed++
		case st.State == stateSkipped && !st.Unsettled:
			s.Checks.Skipped++
		default:
			s.Checks.Pending++
		}
	}
	s.Reviews = nil
	for _, role := range v.Definition.Stages.Review {
		if verdict := verdictOf(v.Statuses["kfactory/"+role].State); verdict != "" {
			if s.Reviews == nil {
				s.Reviews = map[string]string{}
			}
			s.Reviews[role] = verdict
		}
	}
}
