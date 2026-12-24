package controller

import (
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/merge"
	"github.com/paurosello/kfactory/internal/policy"
	"github.com/paurosello/kfactory/internal/writepath"
)

// The reconciler: full passes (reconcile), ticks between them in webhook mode (tick), and the
// execution of the one step next_step chose for an issue.

// buildView reads what next_step needs for one issue.
func (c *Controller) buildView(issue ghIssue, agents []map[string]any, d *Def) (View, error) {
	n := issue.Number
	labels := make([]string, 0, len(issue.Labels))
	for _, l := range issue.Labels {
		labels = append(labels, l.Name)
	}
	state := issue.State
	if state == "" {
		state = "open"
	}
	var sub *SubView
	var parent *ParentView
	if c.feats != nil {
		sub = c.feats.subs[n]
		if p := c.feats.parents[n]; p != nil {
			own := *p // the step may add what it learns
			parent = &own
		}
	}
	if sub != nil && !slices.Contains(labels, d.Labels.Trigger) {
		labels = append(labels, d.Labels.Trigger) // the parent's stands for all
	}
	v := View{Parent: parent, Sub: sub, FeaturesOn: c.featuresOn(d), Now: c.now(), Issue: IssueView{Number: n, State: state, Labels: labels, Title: issue.Title, Body: issue.Body,
		HTMLURL: issue.HTMLURL, UpdatedAt: parseISO(issue.UpdatedAt)}, Statuses: map[string]StatusView{}, Agents: map[string]AgentSummary{}, Commits: []Commit{},
		Definition: d, DefinitionOK: c.definitionOK, AutoClasses: append([]string{}, c.cfg.AutoClasses...), AgentCount: len(agents)}
	pr, err := c.pullOf(n)
	if err != nil {
		return v, err
	}
	if v.Unapproved, err = c.unapproved(issue, sub, d); err != nil {
		return v, err
	}
	head := ""
	if pr != nil {
		head = pr.Head.SHA
		prLabels := make([]string, 0, len(pr.Labels))
		for _, l := range pr.Labels {
			prLabels = append(prLabels, l.Name)
		}
		v.PR = &PRView{Number: pr.Number, State: pr.State, MergeSHA: pr.MergeSHA, Merged: pr.MergedAt != nil && *pr.MergedAt != "", Draft: pr.Draft,
			Head: head, Base: pr.Base.Ref, Labels: prLabels, NodeID: pr.NodeID, HTMLURL: pr.HTMLURL, Title: pr.Title,
			FeatureHead: writepath.FeatureHead(pr.Body)}
		if pr.User != nil {
			v.PR.Opener = pr.User.Login
		}
		if v.Parent != nil && !v.Parent.Final {
			return v, fmt.Errorf("pull request #%d appeared while the sub-issues were read", pr.Number)
		}
		for _, user := range pr.RequestedReviewers {
			v.PR.RequestedReviewers = append(v.PR.RequestedReviewers, user.Login)
		}
		if pr.State == "open" {
			if v.Commits, err = listInto[Commit](c, fmt.Sprintf("/repos/%s/pulls/%d/commits", c.cfg.Repo, pr.Number)); err != nil {
				return v, err
			}
			v.Round = prRound(ownCommits(v.Commits, v.PR.FeatureHead))
			if v.Statuses, err = c.headStatuses(head); err != nil {
				return v, err
			}
			if err = c.settleSkipped(v.Statuses, d.Checks.Required); err != nil {
				return v, err
			}
		}
	} else if d.Stages.Gate != nil && !slices.Contains(labels, d.Labels.Ready) {
		comments, err := listInto[ghComment](c, fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, n))
		if err != nil {
			return v, err
		}
		if comments, err = c.answers(issue, comments); err != nil {
			return v, err
		}
		v.Reply, v.ReplyAt = personReply(comments, c.gateLogins()...)
	}
	var author map[string]any
	for _, agent := range agents {
		w, _ := c.where(agent)
		if longLived(w.Kind) {
			// An issue has one gate and one author Agent, found by kind: a renamed role keeps the
			// Agent (and the prompt it was made with) instead of starting a second one.
			stageRole := d.stage(w.Kind)
			if stageRole == "" {
				if v.GateLeft == nil {
					s := c.summary(agent)
					v.GateLeft = &s
				}
			} else if _, ok := v.Agents[stageRole]; !ok {
				v.Agents[stageRole] = c.summary(agent)
				if w.Kind == "author" {
					author = agent
				}
			}
			continue
		}
		if !d.roleIsCurrent(w.Role, w.Kind) {
			continue
		}
		if head != "" && w.Head == head {
			v.Agents[w.Role] = c.summary(agent)
		}
	}
	// Only when a later round was asked for and its head has not come: then a decline may be what
	// the author answered.
	if author != nil && v.PR != nil && v.PR.State == "open" {
		rnd := v.Agents[d.Stages.Author].Round
		if rnd >= 2 && rnd > v.Round {
			if v.Declined, err = c.findDecline(v.PR.Number, author); err != nil {
				return v, err
			}
		}
	}
	if pr == nil && v.Parent == nil && author == nil && (d.Stages.Gate == nil || slices.Contains(labels, d.Labels.Ready)) {
		if v.FeatureStarted, err = c.featureMarked(n); err != nil {
			return v, err
		}
	}
	if pr != nil && pr.State == "open" {
		if err = c.readOrigin(&v, pr); err != nil {
			return v, err
		}
	}
	if v.final() && v.PR.State == "open" {
		floor, err := c.featureFloor(issueBranch(n))
		if err != nil {
			return v, err
		}
		if policy.Rank[floor] > policy.Rank[v.Parent.Floor] {
			v.Parent.Floor = floor
		}
	}
	if v.final() && v.PR.State == "open" && v.route() == nil {
		cmp, err := c.compare(v.PR.Base, head)
		if err != nil {
			return v, err
		}
		v.Parent.Behind = cmp.BehindBy > 0
	}
	return v, nil
}

// readOrigin reads what the head of an open pull request holds besides the issue's own work, and whether what
// was recorded for it is about its base. It asks GitHub's pull requests, events and comments only: links,
// labels, the pull request's text and the Agents can all be gone or changed by the time of the merge.
func (c *Controller) readOrigin(v *View, pr *ghPull) error {
	n := v.Issue.Number
	if _, decided := v.Statuses[cDecision]; !decided {
		var err error
		if v.Rebased, err = c.rebased(n, pr); err != nil {
			return err
		}
	}
	if v.Sub.into(v.PR) {
		return nil // the feature's own pull request answers for what is in here
	}
	started := v.Parent != nil || v.PR.FeatureHead != ""
	if !started {
		landed, err := c.mergedInto(issueBranch(n))
		if err != nil {
			return err
		}
		// A person's own helper branch merged in here does not make an ordinary issue a feature.
		started = slices.ContainsFunc(landed, func(p ghPull) bool { return featureBranchRE.MatchString(p.Head.Ref) })
		if !started {
			if started, err = c.featureMarked(n); err != nil {
				return err
			}
		}
	}
	if !started {
		return nil
	}
	if v.Parent == nil { // the setting is off, the sub-issues are unlinked, or a person opened it by hand
		v.Parent = &ParentView{Final: true, Floor: policy.Normal}
	}
	switch {
	case len(v.Parent.Plan.Remaining) > 0:
		v.ByPerson = "a person merges it: the sub-issues " + hashes(v.Parent.Plan.Remaining) + " are not in it"
	// Anyone who can edit the text can write the marker, so it does not say who opened the pull request.
	case v.PR.FeatureHead == "" || c.logins["author"] == "" || v.PR.Opener != c.logins["author"]:
		v.ByPerson = "a person merges it: the factory did not open it, so sub-issues may be missing"
	}
	return nil
}

func (c *Controller) setDecision(head, state, description string) error {
	return c.github("POST", fmt.Sprintf("/repos/%s/statuses/%s", c.cfg.Repo, head),
		map[string]any{"state": state, "context": cDecision, "description": truncate(description, 140)}, c.tokens["merger"], nil)
}

// handOff leaves the reason a person takes the issue on GitHub, and then, what resumes the work,
// once per hand-off: a comment on the open pull request, else on the issue. Called before the
// needsHuman label is added, so a stop in between posts nothing twice (the marker is found) and
// loses no comment. The marker counts only in a comment of the controller's that starts with
// the hand-off line.
func (c *Controller) handOff(v View, reason, then string) error {
	n, pr := v.Issue.Number, v.PR
	number, where := n, "issue"
	if pr != nil && pr.State == "open" {
		number, where = pr.Number, "head-"+pr.Head
	}
	marker := handoffMarker(where, reason)
	own, err := c.ownComments(number)
	if err != nil {
		return err
	}
	for _, cm := range own {
		if strings.HasPrefix(cm.Body, handoff) && strings.HasSuffix(strings.TrimRight(cm.Body, " \t\n\r\f\v"), marker) {
			return nil
		}
	}
	if err := c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, number),
		map[string]any{"body": fmt.Sprintf("%s\n\n%s\n\n%s\n\n%s\n", handoff, neutralize(reason), neutralize(then), marker)}, "", nil); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: hand-off comment posted on #%d", c.cfg.Repo, n, number))
	return nil
}

// gateLogins are the logins the gate's comments can have ("" for one GitHub did not give).
func (c *Controller) gateLogins() []string {
	var logins []string
	for _, app := range c.cfg.gateApps() {
		logins = append(logins, c.logins[app])
	}
	return logins
}

// postCriteria: with no gate stage the issue body becomes the acceptance criteria, posted once
// as the gate's accept tool posts them, so that later edits of the issue do not change what the
// change is checked against. A comment of that form already there, a gate's from before its stage was
// removed included, is the criteria.
func (c *Controller) postCriteria(v View) error {
	n := v.Issue.Number
	own, err := c.commentsBy(n, c.cfg.gateApps()...)
	if err != nil {
		return err
	}
	if hasPrefixAny(own, criteriaHeading) {
		return nil
	}
	text := truncate(strings.TrimSpace(v.Issue.Body), maxCriteria)
	if text == "" {
		text = "(the issue body is empty)"
	}
	body := fmt.Sprintf("%s\n\n%s\n\n## Summary\n\nThe issue body as it was when "+
		"work started. There is no gate stage, so these criteria do not follow later edits of the issue.", criteriaHeading, neutralize(text))
	if err := c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, n), map[string]any{"body": body}, "", nil); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: acceptance criteria posted from the issue body (no gate stage)", c.cfg.Repo, n))
	return nil
}

// setRouteByRules: with no route stage, kfactory/route is the rule floor of policy.classify, set
// with the merger token in the format the server's set_route writes.
func (c *Controller) setRouteByRules(v View) error {
	pr, d := v.PR, v.Definition
	files, err := listInto[ghFile](c, fmt.Sprintf("/repos/%s/pulls/%d/files", c.cfg.Repo, pr.Number))
	if err != nil {
		return err
	}
	floor, err := classify(d, files)
	if err != nil {
		return err
	}
	description := "class=" + floor.Floor
	if err := c.github("POST", fmt.Sprintf("/repos/%s/statuses/%s", c.cfg.Repo, pr.Head),
		map[string]any{"state": "success", "context": cRoute, "description": description}, c.tokens["merger"], nil); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: route on %s set by the rules: %s; reasons: %s", c.cfg.Repo, v.Issue.Number, truncate(pr.Head, 8),
		description, strings.Join(floor.Reasons, "; ")))
	return nil
}

// finish is step 7: proof bundle, out of draft, kfactory/decision, then a person or merge.execute.
func (c *Controller) finish(v View, s Step) error {
	issue, pr, d := v.Issue, v.PR, v.Definition
	n, head, decision, route := issue.Number, pr.Head, s.Decision, s.Route
	if v.Sub.into(pr) && decision.Route == merge.RouteAutomatic {
		c.mergeMu.Lock()
		defer c.mergeMu.Unlock()
		if ok, err := c.stillCurrent(pr, true); err != nil {
			return err
		} else if !ok {
			c.logf(fmt.Sprintf("%s#%d: #%d or %s moved on since it was read: decided again on the next pass", c.cfg.Repo, n, pr.Number, pr.Base))
			return nil
		}
	}
	marker := fmt.Sprintf("<!-- kfactory:proof %s -->", head)
	// Only a bundle of the controller's counts: it starts with the marker (see handOff).
	own, err := c.ownComments(pr.Number)
	if err != nil {
		return err
	}
	if !hasPrefixAny(own, marker) {
		var reviews []RoleReview
		if v.MergeInputs != nil {
			reviews = v.MergeInputs.Reviews
		}
		body := proofBundle(c.cfg.Repo, issue, pr, v.Commits, v.Statuses, route, decision, reviews, s.Handoff, d, s.Declined)
		if err := c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, pr.Number), map[string]any{"body": body}, "", nil); err != nil {
			return err
		}
		c.logf(fmt.Sprintf("%s#%d: proof bundle posted on #%d", c.cfg.Repo, n, pr.Number))
	}
	if pr.Draft {
		if _, err := c.graphql("mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) "+
			"{ pullRequest { isDraft } } }", map[string]any{"id": pr.NodeID}); err != nil {
			return err
		}
		c.logf(fmt.Sprintf("%s#%d: #%d marked ready for review", c.cfg.Repo, n, pr.Number))
	}
	if s.NeedsHuman {
		// What resumes work, as next_step has it: the decision set below finishes this head, and the
		// needsHuman label holds every head until it is removed. After a decline the decline
		// comment still answers the round asked for, so a new head goes back to a person too.
		label := d.Labels.NeedsHuman
		var then string
		if v.Rebased != "" {
			then = fmt.Sprintf("`%s` is set on this head, so the factory does no more with it. A person reviews the whole "+
				"change and merges or closes it. Every later head of this branch goes to a person too.", cDecision)
		} else if s.Declined != nil {
			then = fmt.Sprintf("`%s` is set on this head, so the factory does no more with it, and it starts "+
				"no further author round here: after a new commit and the removal of the `%s` "+
				"label, the new head comes back to a person once it is routed. A person finishes or "+
				"closes the pull request.", cDecision, label)
		} else {
			then = fmt.Sprintf("`%s` is set on this head, so the factory does no more with it. To go on, a "+
				"person pushes a commit to the branch and removes the `%s` label: the factory "+
				"then checks and reviews the new head, but starts no further author round.", cDecision, label)
		}
		if err := c.handOff(v, s.Handoff, then); err != nil {
			return err
		}
	}
	decisionState := "failure"
	if decision.Ready {
		decisionState = "success"
	}
	kind := reviewDelivery
	if s.NeedsHuman {
		kind = handoffDelivery
	} else if decision.Route == "automatic" {
		kind = mergeDelivery
	}
	desc := decisionDescription(decision, route.Class)
	if err := c.setDecision(head, decisionState, deliveryPrefix(pr.Number, kind)+desc); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: decision on %s: %s; reasons: %s", c.cfg.Repo, n, truncate(head, 8),
		desc, strings.Join(decision.Reasons, "; ")))
	if kind == mergeDelivery {
		result, err := executeMerge(c.guardedMerge(pr, v.Sub.into(pr)), c.cfg.Repo, pr.Number, head, squashCommit(v))
		if err != nil {
			return err
		}
		c.logf(fmt.Sprintf("%s#%d: merge of #%d at %s: merged=%v, GitHub %d: %s", c.cfg.Repo, n, pr.Number, truncate(head, 8),
			result.Merged, result.Status, result.Message))
		if result.Merged {
			return c.setDecision(head, decisionState, desc)
		}
		kind = reviewDelivery
		desc = fmt.Sprintf("automatic merge refused, a person merges: %s (%d)", result.Message, result.Status)
		if err := c.setDecision(head, decisionState, deliveryPrefix(pr.Number, kind)+desc); err != nil {
			return err
		}
	}
	return c.deliverReview(v, kind, decisionState, desc)
}

// squashCommit is the message of a merge the controller makes: the pull request's title and number,
// and the issue. Without a message GitHub would quote the branch's commits, trailers included.
func squashCommit(v View) merge.Commit {
	body := fmt.Sprintf("Issue: #%d", v.Issue.Number)
	if v.Sub.into(v.PR) {
		body += fmt.Sprintf("\nPart of: #%d", v.Sub.Parent)
	}
	return merge.Commit{Title: fmt.Sprintf("%s (#%d)", v.PR.Title, v.PR.Number), Body: body}
}

// logDecision records the planned action, before its side effects. Keep
// repository content and Agent replies out of the structured fields.
func (c *Controller) logDecision(v View, s Step, line string) {
	if c.decisions == nil {
		c.logf(line)
		return
	}
	attrs := []any{"repository", c.cfg.Repo, "issue", v.Issue.Number, "action", s.Action, "round", max(v.Round, s.Round)}
	if v.PR != nil {
		attrs = append(attrs, "pr", v.PR.Number, "head", v.PR.Head)
	}
	if s.Until != 0 {
		attrs = append(attrs, "until", iso(s.Until))
	}
	if s.Reason != "" {
		attrs = append(attrs, "reason", s.Reason)
	}
	if s.NeedsHuman {
		attrs = append(attrs, "needsHuman", true)
	}
	c.decisions.Info("issue decision", attrs...)
}

// execute carries out one step of next_step.
func (c *Controller) execute(v View, s Step, agents []map[string]any) error {
	n, d := v.Issue.Number, v.Definition
	c.saidMu.Lock()
	if s.Action == actionWait {
		defer c.saidMu.Unlock()
		if c.said[n] != s.Reason {
			c.said[n] = s.Reason
			c.logDecision(v, s, fmt.Sprintf("%s#%d: %s", c.cfg.Repo, n, s.Reason))
		}
		return nil
	}
	delete(c.said, n)
	c.saidMu.Unlock()
	line := fmt.Sprintf("%s#%d: step %s", c.cfg.Repo, n, s.Action)
	if s.Reason != "" {
		line += " (" + s.Reason + ")"
	}
	c.logDecision(v, s, line)
	switch s.Action {
	case actionCloseSub:
		if err := c.closeSub(v); err != nil {
			return err
		}
		for _, agent := range agents {
			if err := c.collect(agent, s.Reason); err != nil {
				return err
			}
		}
	case actionCreateBranch:
		return c.startFeature(v)
	case actionOpenFinal:
		return c.openFinal(v)
	case actionNoteSubs:
		return c.noteSubs(v)
	case actionHandOff:
		label := d.Labels.NeedsHuman
		then := fmt.Sprintf("No sub-issue starts until then. To go on, a person changes the sub-issues or "+
			"their dependencies and removes the `%s` label: the factory then reads them again.", label)
		if v.Parent == nil {
			then = fmt.Sprintf("To go on, a person links the sub-issues again and removes the `%s` label. To have it built "+
				"as one change instead, close this issue and open a new one.", label)
		}
		if err := c.handOff(v, s.Reason, then); err != nil {
			return err
		}
		return c.addLabels(n, []string{label})
	case actionCleanup:
		for _, agent := range agents {
			if err := c.collect(agent, s.Reason); err != nil {
				return err
			}
		}
	case actionGiveUp:
		// next_step gives up again as long as the Agent is there, so the label alone resumes
		// nothing. Once a person deletes the Agent, the step starts again with a new one, on new
		// sessions (see sessionRequestID).
		label := d.Labels.NeedsHuman
		then := fmt.Sprintf("To retry the step, a person fixes the cause, deletes the Agent `%s` in the "+
			"cluster and then removes the `%s` label. While the Agent is there, removing the label only "+
			"puts it straight back. Otherwise a person takes the work on from here, or closes the issue, "+
			"which removes the factory's Agents.", s.Agent, label)
		if err := c.handOff(v, s.Reason, then); err != nil {
			return err
		}
		return c.addLabels(n, []string{label})
	case actionSpecTurn:
		if s.RemoveNeedsInfo { // first, so the label cannot count as the new turn's effect
			if err := c.removeLabel(n, d.Labels.NeedsInfo); err != nil {
				return err
			}
		}
		return c.queueTurn(s.Role, "gate", n, agents, d, nil, s.TurnFor, 0,
			v.notes(map[string]any{aIssueHash: issueHash(v.Issue.Title, v.Issue.Body)}), v.checkout())
	case actionAuthorTurn:
		if d.Stages.Gate == nil {
			if err := c.postCriteria(v); err != nil {
				return err
			}
		}
		return c.queueTurn(d.Stages.Author, "author", n, agents, d, v.PR, s.TurnFor, s.Round, v.notes(nil), v.checkout())
	case actionStartRouter:
		_, err := c.createAgent(s.Role, "router", n, d, v.PR, "", 0, v.notes(nil), "")
		return err
	case actionSetRoute:
		return c.setRouteByRules(v)
	case actionStartReviewers:
		for _, role := range s.Roles {
			if _, err := c.createAgent(role, "reviewer", n, d, v.PR, "", 0, v.notes(nil), ""); err != nil {
				return err
			}
		}
	case actionUpdateBranch:
		return c.github("PUT", fmt.Sprintf("/repos/%s/pulls/%d/update-branch", c.cfg.Repo, v.PR.Number),
			map[string]any{"expected_head_sha": s.Head}, "", nil)
	case actionResumeDelivery:
		decision := v.Statuses[cDecision]
		kind, desc, _ := pendingDelivery(v.PR.Number, decision.Description)
		if kind == mergeDelivery {
			// The approval or merge may already have reached GitHub. An open
			// pull request needs a person, never another automatic attempt.
			desc = "automatic merge interrupted, a person merges"
		}
		return c.deliverReview(v, kind, decision.State, desc)
	case actionFinish:
		return c.finish(v, s)
	default:
		return fmt.Errorf("unknown step %s", s.Action)
	}
	return nil
}

func (c *Controller) reconcileIssue(issue ghIssue, agents []map[string]any, d *Def) (View, Step, error) {
	v, err := c.buildView(issue, agents, d)
	if err != nil {
		return v, Step{}, err
	}
	s := nextStep(v)
	if s.Action == actionGather {
		if v.MergeInputs, err = c.gather(v); err != nil {
			return v, s, err
		}
		s = nextStep(v)
		if s.Action == actionGather {
			return v, s, errors.New("next_step asked for the merge inputs twice")
		}
	}
	if s.Action == actionUpdateBranch {
		var current ghPull
		if err := c.github("GET", fmt.Sprintf("/repos/%s/pulls/%d", c.cfg.Repo, v.PR.Number), nil, "", &current); err != nil {
			return v, s, err
		}
		if current.State != "open" || current.Head.SHA != s.Head || current.Base.Ref != v.PR.Base || current.Base.SHA == "" {
			return v, s, errors.New("pull request changed during branch update")
		}
		if current.Mergeable == nil {
			s = waitAt("decide", "MergeabilityPending", "waiting for GitHub to calculate mergeability")
			s.Until = c.now() + 10
		} else if !*current.Mergeable {
			if v.MergeInputs != nil {
				v.MergeInputs.ConflictBase = current.Base.SHA
			} else {
				v.Parent.ConflictBase = current.Base.SHA
			}
			if s = nextStep(v); s.Action == actionGather { // a person takes it: the round limit
				if v.MergeInputs, err = c.gather(v); err != nil {
					return v, s, err
				}
				s = nextStep(v)
			}
		}
	}
	return v, s, c.execute(v, s, agents)
}

// guard runs f and turns a panic into an error, so a surprise in one issue or one Agent stays
// with it.
func guard(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v\n%s", r, debug.Stack())
		}
	}()
	return f()
}

// reconcile is one full pass (a poll): reads GitHub. Never waits on one issue; an issue's or an
// Agent's error stays with it. Leaves what plan() needs: c.again (this pass took a step, met an
// error, or an Agent ended its turn or was deleted), c.active (an unfinished Agent), c.due (the
// earliest time limit no Agent is running for) and c.heads. An error is returned only when the
// pass could not go on (listing the Agents or the issues failed).
func (c *Controller) reconcile() error {
	c.again = true
	c.moved.Store(false) // again stays so when the pass ends early or fails
	c.heads, c.due = map[int]string{}, 0
	busy := false
	if err := guard(c.loadDefinition); err != nil {
		busy = true
		// Adoption comes after the ConfigMap write; a failure after it (the status) is retried with
		// the next pass, so name what is in force rather than claim nothing changed.
		inForce := "none yet"
		if c.definition != nil {
			inForce = definitionSource(c.definition)
		}
		c.logf(fmt.Sprintf("%s: reading the definition failed; in force: %s: %v", c.cfg.Repo, inForce, err))
	}
	if c.definition == nil {
		c.definition = c.publishedDefinition()
	}
	d := c.definition
	if d == nil {
		c.logf(c.cfg.Repo + ": no valid definition yet: nothing is started or moved on")
		return nil
	}
	byIssue, order, active, err := c.agentsByIssue()
	if err != nil {
		return err
	}
	c.active = active
	if err := c.readOwners(d); err != nil {
		return err
	}
	listed, err := c.openIssues(d.Labels.Trigger)
	if err != nil {
		return err
	}
	issues := map[int]ghIssue{}
	for _, i := range listed {
		issues[i.Number] = i
	}

	c.runs = c.startRuns()
	c.feats = nil
	if c.featuresOn(d) {
		var failed bool
		c.feats, failed = c.readFeatures(issues, byIssue, d)
		busy = busy || failed
	}

	// Agents of issues that left the list: closed (confirmed) means cleanup
	for _, n := range order {
		if _, ok := issues[n]; ok {
			continue
		}
		err := guard(func() error {
			var issue ghIssue
			if err := c.github("GET", fmt.Sprintf("/repos/%s/issues/%d", c.cfg.Repo, n), nil, "", &issue); err != nil {
				return err
			}
			why := ""
			if issue.State == "closed" {
				why = "issue closed"
			} else if p := c.featureParent(byIssue[n]); p != 0 {
				// A sub-issue goes with its parent: that one closed ends the work on it too.
				var parent ghIssue
				if err := c.github("GET", fmt.Sprintf("/repos/%s/issues/%d", c.cfg.Repo, p), nil, "", &parent); err != nil {
					return err
				}
				if parent.State == "closed" {
					why = fmt.Sprintf("parent issue #%d closed", p)
				}
			}
			if why != "" {
				for _, agent := range byIssue[n] {
					if err := c.collect(agent, why); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			busy = true
			c.logf(fmt.Sprintf("%s#%d: checking whether the issue is closed failed, Agents kept: %v", c.cfg.Repo, n, err))
		}
	}

	busy = c.processIssues(slices.Sorted(maps.Keys(issues)), issues, byIssue, d) || busy
	c.finishRuns(issues)
	c.again = busy || c.moved.Load() || c.definitionRetry
	return nil
}

// agentsByIssue groups the kfactory Agents by issue (in the listing's order) and says whether
// any of them is unfinished. Kubernetes only. order is the issue numbers, sorted.
func (c *Controller) agentsByIssue() (map[int][]map[string]any, []int, bool, error) {
	list, err := c.kube.ListAgents()
	if err != nil {
		return nil, nil, false, err
	}
	byIssue := map[int][]map[string]any{}
	active := false
	for _, agent := range list {
		w, ok := c.where(agent)
		if !ok {
			continue
		}
		byIssue[w.Issue] = append(byIssue[w.Issue], agent)
		_, _, notes := meta(agent)
		active = active || isActive(notes[aPhase])
	}
	return byIssue, slices.Sorted(maps.Keys(byIssue)), active, nil
}

// tendAgents moves every unfinished Agent of issue n on by at most one phase and deletes the
// ones that are no longer wanted, given the pull request head a full pass saw. Kubernetes and
// kagent only, except where a turn has ended, is about to be sent or a session is opened again:
// then GitHub is asked for the turn's effect. Returns true when something failed that a later pass
// retries; a transient error of a step is not that, as its unfinished Agent brings the next pass.
func (c *Controller) tendAgents(n int, agents []map[string]any, d *Def, head string) bool {
	failed := false
	drop := func(agent map[string]any, why string) {
		name, _, _ := meta(agent)
		if err := guard(func() error { return c.collect(agent, why) }); err != nil {
			failed = true
			c.logf(fmt.Sprintf("%s#%d: deleting Agent %s failed: %v", c.cfg.Repo, n, name, err))
		}
	}
	for _, agent := range agents {
		w, _ := c.where(agent)
		name, _, notes := meta(agent)
		if !longLived(w.Kind) && !d.roleIsCurrent(w.Role, w.Kind) {
			// the role left the definition: its Agent goes, whatever it is doing
			drop(agent, fmt.Sprintf("role %s is no longer in the definition", w.Role))
			continue
		}
		if w.Kind == "gate" && d.Stages.Gate == nil && notes[aPhase] != phaseTurnSent {
			// The gate stage was removed: a running turn is let end (the author waits for it), but
			// the Agent starts no new session or retry; then it goes.
			drop(agent, "the definition has no gate stage")
			continue
		}
		if !longLived(w.Kind) && w.Head != head { // a head the pull request moved away from
			if isTerminal(notes[aPhase]) || c.now()-parseISO(notes[aSince]) > float64(c.cfg.TurnTimeout) {
				to := head
				if to == "" {
					to = "none"
				}
				drop(agent, "pull request moved on to "+truncate(to, 8))
			}
			continue
		}
		if !isActive(notes[aPhase]) {
			continue
		}
		if err := guard(func() error { return c.step(agent) }); err != nil {
			if err2 := guard(func() error { return c.stepFailed(agent, err) }); err2 != nil {
				failed = true
				c.logf(fmt.Sprintf("%s#%d: Agent %s: step failed (%v), and recording it failed: %v", c.cfg.Repo, n, name, err, err2))
			}
		}
	}
	return failed
}

// tick: webhook mode, between two full passes. Tends the Agents and reads nothing on GitHub that
// a full pass would (no issue, pull request or status lists). Only the issues the last full pass
// handled, with the heads it saw. Leaves c.again when an Agent ended its turn, failed or was
// deleted, so a full pass finds the next step.
func (c *Controller) tick() error {
	c.again = true
	c.moved.Store(false)
	d := c.definition
	if d == nil {
		return nil
	}
	byIssue, order, active, err := c.agentsByIssue()
	if err != nil {
		return err
	}
	c.active = active
	failed := false
	for _, n := range order {
		if head, ok := c.heads[n]; ok {
			failed = c.tendAgents(n, byIssue[n], d, head) || failed
		}
	}
	c.again = failed || c.moved.Load()
	return nil
}
