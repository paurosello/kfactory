package controller

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/merge"
	"github.com/paurosello/kfactory/internal/policy"
)

// The issue-level decision (contract section 7): one pure function over a view, tested as a
// table without fakes (step_test.go).

// IssueView is the issue as next_step sees it.
type IssueView struct {
	Number  int
	State   string
	Labels  []string
	Title   string
	Body    string
	HTMLURL string
	// UpdatedAt is when anything of the issue last changed, seconds; 0 when unknown.
	UpdatedAt float64
}

// issueHash is what an edit of the issue changes: its title and body.
func issueHash(title, body string) string { return sha256Hex(title + "\x00" + body) }

// editTurn starts the turn-for of a gate turn that answers an edit of the issue. The MCP server
// reads it: in such a turn a decision made before the turn was queued does not count.
const editTurn = "edit-"

// PRView is the issue's pull request.
type PRView struct {
	RequestedReviewers []string
	Number             int
	State              string
	Merged             bool
	MergeSHA           string
	Draft              bool
	Head               string
	Base               string
	Labels             []string
	NodeID             string
	HTMLURL            string
	Title              string
	// FeatureHead is the head the feature branch had when this, its own pull request, was opened.
	FeatureHead string
	// Opener is the login of who opened it.
	Opener string
}

// StatusView is the latest commit status (or check run) of one context on the head.
type StatusView struct {
	State       string // a commit status state, or stateSkipped
	Description string
	Since       float64
	URL         string
	// Unsettled: skipped, but its workflow still runs, so a run of the check may yet replace it.
	Unsettled bool
	suites    []int64 // the check suites of the skipped runs
}

// AgentSummary is what next_step knows of one Agent.
type AgentSummary struct {
	Name    string
	Phase   string
	TurnFor string
	Round   int
	Head    string
	Error   string
	// IssueHash is the issue's hash as its gate last saw it, "" on an Agent of an older release.
	IssueHash string
}

// Declined is the author's decline comment for its current round.
type Declined struct {
	Round int
	Text  string
	URL   string
}

// RoleReview is one review that counts, as roleReviews returns it.
type RoleReview struct {
	Patch   *policy.PatchEvidence
	Profile string
	Verdict string
	Commit  string
	URL     string
	ID      int64
}

// MergeInputs are what next_step asks to be gathered before the decision.
type MergeInputs struct {
	ConflictBase string // exact base commit when GitHub reports a conflict
	Behind       bool
	// MergeabilityPending: GitHub has not said yet whether a feature's pull request conflicts.
	MergeabilityPending bool
	SecurityPatch       *policy.SecurityCheck
	SecurityFindings    int
	PersonOnly          string // why a person merges whatever the class, or ""
	Reviews             []RoleReview
}

// View is everything nextStep reads:
//
//	Now           seconds
//	Reply         id of the newest person comment newer than the gate's last questions or criteria, or ""
//	ReplyAt       when that comment was made, seconds
//	PR            nil or the pull request from kfactory/issue-<n>
//	Round         round of the pull request (newest Kfactory-Round trailer), 0 without one
//	Statuses      context -> status on the head
//	Agents        role -> summary, for the roles of the current definition; per-head roles only
//	              when at the pull request's current head. The issue's gate and author Agents are
//	              found by kind and keyed by the current stage's role name
//	GateLeft      nil, or the summary of a gate Agent of the issue while the definition has no
//	              gate stage: the author waits until it is no longer in a turn
//	Definition    the definition in force
//	DefinitionOK  false while the repository's definition is invalid (no new issue starts)
//	Declined      nil, or the author's decline comment for its current round, made after that
//	              turn was queued
//	MergeInputs   nil until gathered
//	AgentCount    how many Agents the issue has, at any head
//	FeaturesOn    feature branches are on in the install and in the definition
//	FeatureStarted  it was started as the parent of a feature. Read only where an author would start
//	Rebased       why what was checked may be about another base branch than the pull request's, or ""
//	ByPerson      why only a person may merge the pull request, or ""
//	Parent        the plan and the branch of a labelled issue with sub-issues, nil for any other
//	Unapproved    why the start of the issue is not approved (startApproval), or ""
//	Sub           a sub-issue's place in its feature, nil for any other issue
type View struct {
	Now            float64
	Issue          IssueView
	Reply          string
	ReplyAt        float64
	PR             *PRView
	Round          int
	Statuses       map[string]StatusView
	Agents         map[string]AgentSummary
	GateLeft       *AgentSummary
	Commits        []Commit
	Definition     *Def
	DefinitionOK   bool
	Declined       *Declined
	AutoClasses    []string
	MergeInputs    *MergeInputs
	AgentCount     int
	FeaturesOn     bool
	FeatureStarted bool
	Rebased        string
	ByPerson       string
	Unapproved     string
	Parent         *ParentView
	Sub            *SubView
}

type Action string

const (
	actionAuthorTurn     Action = "author_turn"
	actionCleanup        Action = "cleanup"
	actionCloseSub       Action = "close_sub_issue"
	actionCreateBranch   Action = "create_branch"
	actionFinish         Action = "finish"
	actionGather         Action = "gather"
	actionGiveUp         Action = "give_up"
	actionHandOff        Action = "hand_off"
	actionNoteSubs       Action = "note_sub_issues"
	actionOpenFinal      Action = "open_feature_pull"
	actionResumeDelivery Action = "resume_delivery"
	actionSetRoute       Action = "set_route"
	actionSpecTurn       Action = "spec_turn"
	actionStartReviewers Action = "start_reviewers"
	actionStartRouter    Action = "start_router"
	actionUpdateBranch   Action = "update_branch"
	actionWait           Action = "wait"
)

// Step is next_step's answer. Action is one of wait, cleanup, give_up, spec_turn, author_turn,
// start_router, set_route, start_reviewers, gather, update_branch, finish, and for feature branches
// create_branch, close_sub_issue, note_sub_issues, open_feature_pull and hand_off;
// the other fields are set as each action needs them.
type Step struct {
	Action Action
	// Structured wait state for observers. Never parse the free-form Reason.
	WaitStage, WaitCode string
	Reason              string
	// Until: when this wait ends by the clock alone, with no Agent running and no change on
	// GitHub (webhook mode makes a full pass then); 0 for none.
	Until           float64
	Role            string
	TurnFor         string
	RemoveNeedsInfo bool
	Round           int
	Head            string
	Roles           []string
	Agent           string
	Decision        merge.Decision
	NeedsHuman      bool
	Handoff         string
	Declined        *Declined
	Route           *Route
	WaitsFor        []int // the issues a wait is for
}

func waitAt(stage, code, reason string) Step {
	return Step{Action: actionWait, WaitStage: stage, WaitCode: code, Reason: reason}
}

// nextStep is the one step to take for one issue now. Pure.
func nextStep(v View) Step {
	issue, pr, d := v.Issue, v.PR, v.Definition
	names := d.Labels
	agents := v.Agents
	if agents == nil {
		agents = map[string]AgentSummary{}
	}
	labels := issue.Labels

	// A sub-issue whose pull request is in the feature branch: nothing on GitHub closes it.
	if issue.State == "open" && v.Sub != nil && v.Sub.Merged && pr != nil {
		return Step{Action: actionCloseSub, Reason: fmt.Sprintf("#%d merged into %s", pr.Number, pr.Base)}
	}
	// 8. done
	if issue.State != "open" || (pr != nil && pr.State != "open") {
		reason := "pull request closed"
		if issue.State != "open" {
			reason = "issue closed"
		} else if pr.Merged {
			reason = "pull request merged"
		}
		if v.AgentCount == 0 {
			return waitAt("", "Closed", reason+"; no Agents left")
		}
		return Step{Action: actionCleanup, Reason: reason}
	}
	route := v.route()
	if pr != nil && v.Sub == nil && pr.Base != issueBranch(issue.Number) {
		if m := featureBranchRE.FindStringSubmatch(pr.Base); m != nil {
			// Its pull request belongs to a feature that is paused or already has its own pull request.
			return waitAt("", "TriggerRemoved", fmt.Sprintf("paused with its parent #%s: the pull request goes into %s", m[1], pr.Base))
		}
	}
	// A published decision can still need delivery, even after the hand-off label
	// was added. Never resume approval or merge from a status.
	if pr != nil && slices.Contains(labels, names.Trigger) {
		if _, _, ok := pendingDelivery(pr.Number, v.Statuses[cDecision].Description); ok {
			return Step{Action: actionResumeDelivery}
		}
	}
	if slices.Contains(labels, names.NeedsHuman) {
		return waitAt("", "Handoff", fmt.Sprintf("with a person (%s)", names.NeedsHuman))
	}
	if !slices.Contains(labels, names.Trigger) {
		return waitAt("", "TriggerRemoved", fmt.Sprintf("no %s label", names.Trigger))
	}
	if v.Unapproved != "" {
		return waitAt("", "NeedsApproval", v.Unapproved)
	}
	if pr != nil && v.Sub != nil && !v.Sub.into(pr) && featureBranchRE.MatchString(pr.Base) {
		// The sub-issue was moved to another parent after its pull request was opened.
		return Step{Action: actionHandOff, Reason: fmt.Sprintf("it is a sub-issue of #%d now, but its pull request goes into %s instead of %s", v.Sub.Parent, pr.Base, v.Sub.Base)}
	}
	if v.Parent != nil && pr == nil && v.Parent.Plan.Invalid != "" {
		return Step{Action: actionHandOff, Reason: v.Parent.Plan.Invalid}
	}
	// In flight: the issue has an Agent or a pull request. Anything else would be a new start.
	if !v.DefinitionOK && pr == nil && v.AgentCount == 0 {
		return waitAt("", "InvalidDefinition", "the repository's definition is invalid: no new issue starts")
	}

	failed := func(role string) bool {
		a, ok := agents[role]
		return ok && a.Phase == phaseFailed
	}
	busy := func(role string) bool {
		a, ok := agents[role]
		return ok && isActive(a.Phase)
	}
	giveUp := func(role string) Step {
		why := agents[role].Error
		if why == "" {
			why = "no reason"
		}
		return Step{Action: actionGiveUp, Reason: fmt.Sprintf("%s Agent failed: %s", role, why), Agent: agents[role].Name}
	}

	// 1. gate (left out: the labelled issue goes straight to the author)
	gate := deref(d.Stages.Gate)
	if v.Sub != nil && v.Sub.Invalid && pr == nil && !busy(gate) && !busy(d.Stages.Author) {
		s, _ := subStep(v)
		return s
	}
	if gate == "" && v.GateLeft != nil && isActive(v.GateLeft.Phase) {
		// The gate stage was removed while the issue's gate Agent was in a turn: the author starts
		// only once that turn is over (the controller then deletes the Agent).
		return waitAt("gate", "AgentRunning", "a gate turn from before the gate stage was removed is running")
	}
	if gate != "" && !slices.Contains(labels, names.Ready) && pr == nil {
		spec, hasSpec := agents[gate]
		hash := issueHash(issue.Title, issue.Body)
		if failed(gate) {
			return giveUp(gate)
		}
		if busy(gate) {
			return waitAt("gate", "AgentRunning", gate+" turn running")
		}
		reply := v.Reply
		// A person may answer in several comments: the gate reads a reply only once no newer
		// comment has come for limits.replyWaitSeconds (0: at once).
		quiet := func() (Step, bool) {
			replyWait := d.Limits.ReplyWaitSeconds
			if end := v.ReplyAt + float64(replyWait); v.Now < end {
				s := waitAt("gate", "ReplyDelay", fmt.Sprintf("giving the person %ds to add to comment %s", replyWait, reply))
				s.Until = end + 1
				return s, false
			}
			return Step{}, true
		}
		if slices.Contains(labels, names.NeedsInfo) {
			if reply != "" && (!hasSpec || spec.TurnFor != reply) {
				if s, ok := quiet(); !ok {
					return s
				}
				return Step{Action: actionSpecTurn, Role: gate, TurnFor: reply, RemoveNeedsInfo: true}
			}
			if s, ok := editedIssue(v, gate, spec, hash); ok {
				s.RemoveNeedsInfo = s.Action == actionSpecTurn
				return s
			}
			return waitAt("gate", "AwaitingReply", fmt.Sprintf("waiting for a reply to the %s questions", gate))
		}
		key := reply
		if key == "" {
			key = "issue"
		}
		if hasSpec && reply == "" {
			// The controller stopped between removing needsInfo and queueing the turn.
			if s, ok := editedIssue(v, gate, spec, hash); ok {
				return s
			}
		}
		if hasSpec && (spec.TurnFor == key || reply == "" && strings.HasPrefix(spec.TurnFor, editTurn)) {
			return waitAt("gate", "AwaitingGate", gate+" answered this already")
		}
		if reply != "" {
			if s, ok := quiet(); !ok {
				return s
			}
		}
		return Step{Action: actionSpecTurn, Role: gate, TurnFor: key, RemoveNeedsInfo: false}
	}

	// 2. author, round 1
	author := d.Stages.Author
	if failed(author) {
		return giveUp(author)
	}
	if busy(author) {
		return waitAt("author", "AgentRunning", author+" turn running")
	}
	if pr == nil {
		if v.Parent != nil {
			return featureStep(v)
		}
		if v.FeatureStarted && v.FeaturesOn {
			return Step{Action: actionHandOff, Reason: "its sub-issues are gone, after " + issueBranch(issue.Number) + " was started for them"}
		}
		if v.FeatureStarted {
			return waitAt("author", "WaitingForSubIssues", "built from its sub-issues, and feature branches are switched off")
		}
		if _, started := agents[author]; v.Sub != nil && !started {
			if s, ok := subStep(v); !ok {
				return s
			}
		}
		return authorTurn(v, 1, "implement the issue")
	}

	rnd := max(v.Round, 1)
	statuses := v.Statuses
	if statuses == nil {
		statuses = map[string]StatusView{}
	}
	state := func(context string) string { return statuses[context].State }

	if s, ok := statuses[cDecision]; ok {
		return waitAt("decide", "DecisionPublished", "decision set on this head: "+s.Description)
	}

	if v.Rebased != "" {
		return finish(v, rnd, route, nil, v.Rebased+": what was checked may not hold there", nil)
	}

	// 3. route (left out: the controller sets the rule floor itself)
	if route == nil {
		router := d.Stages.Route
		// The default branch comes into a feature branch before anyone looks at the head.
		if _, routing := agents[deref(router)]; v.final() && v.Parent.Behind && !routing {
			if dc := declinedRound(v, rnd); dc != nil {
				return finish(v, rnd, nil, nil, fmt.Sprintf("the author declined round %d", dc.Round), dc)
			}
			if v.Parent.ConflictBase != "" {
				return conflictRound(v, rnd, nil, nil, v.Parent.ConflictBase)
			}
			return Step{Action: actionUpdateBranch, Head: pr.Head, Reason: "the default branch moved on"}
		}
		if router == nil {
			return Step{Action: actionSetRoute, Head: pr.Head}
		}
		a, ok := agents[*router]
		if !ok {
			return Step{Action: actionStartRouter, Role: *router, Head: pr.Head}
		}
		if failed(*router) {
			return giveUp(*router)
		}
		if a.Phase == phaseDone {
			desc := statuses[cRoute].Description
			if desc == "" {
				desc = "no status"
			}
			return Step{Action: actionGiveUp, Reason: fmt.Sprintf("%s finished but %s cannot be read: %s", *router, cRoute, desc),
				Agent: a.Name}
		}
		return waitAt("route", "AgentRunning", *router+" running")
	}

	if dc := declinedRound(v, rnd); dc != nil {
		return finish(v, rnd, route, nil, fmt.Sprintf("the author declined round %d", dc.Round), dc)
	}

	// 4. checks
	if s, done := awaitChecks(v, rnd, route); !done {
		return s
	}

	// 5. reviewers (none: straight to the decision)
	reviewers := d.Stages.Review
	verdicts := make(merge.Verdicts, len(reviewers))
	var missing []string
	for i, r := range reviewers {
		verdicts[i] = merge.Verdict{Role: r, Verdict: verdictOf(state("kfactory/" + r))}
		if _, ok := agents[r]; verdicts[i].Verdict == "" && !ok {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		return Step{Action: actionStartReviewers, Roles: missing, Head: pr.Head}
	}
	for _, rv := range verdicts {
		if rv.Verdict == "" && failed(rv.Role) {
			return giveUp(rv.Role)
		}
	}
	var none, changes []string
	for _, rv := range verdicts {
		switch rv.Verdict {
		case "":
			none = append(none, rv.Role)
		case "changes":
			changes = append(changes, rv.Role)
		}
	}
	if len(none) > 0 {
		return waitAt("review", "ReviewsPending", "waiting for "+strings.Join(none, ", ")+" review")
	}

	// 6. changes
	if len(changes) > 0 {
		return nextRound(v, rnd, route, verdicts, "changes from "+strings.Join(changes, " and ")+" review")
	}

	// 7. every review pass
	return finish(v, rnd, route, verdicts, "", nil)
}

// editedIssue is the gate turn for an issue whose title or body changed since the gate last read
// it, or the wait until limits.replyWaitSeconds after its last change, so that the person can
// finish editing. ok is false when it did not change.
func editedIssue(v View, gate string, spec AgentSummary, hash string) (Step, bool) {
	if spec.IssueHash == "" || spec.IssueHash == hash {
		return Step{}, false
	}
	wait := v.Definition.Limits.ReplyWaitSeconds
	if end := v.Issue.UpdatedAt + float64(wait); v.Now < end {
		s := waitAt("gate", "ReplyDelay", fmt.Sprintf("giving the person %ds to finish editing the issue", wait))
		s.Until = end + 1
		return s, true
	}
	return Step{Action: actionSpecTurn, Role: gate, TurnFor: editTurn + hash[:12], Reason: "the issue was edited"}, true
}

// awaitChecks waits for the required checks to succeed, counting the checks time limit from the
// route status. A failure requests another round. A skipped check never ran: it does not pass,
// and as the author can often not change that, it goes to a person instead of asking for a
// round. That waits until every other check has its result, because a failure still goes to the
// author first. done is true when every check succeeded.
func awaitChecks(v View, rnd int, route *Route) (Step, bool) {
	checks, since := v.Definition.Checks.Required, v.Statuses[cRoute].Since
	checksTimeout := v.Definition.Limits.ChecksTimeoutSeconds
	state := func(c string) string { return v.Statuses[c].State }
	timedOut := v.Now-since > float64(checksTimeout)
	var bad, waitingFor, skipped []string
	for _, c := range checks {
		s := state(c)
		if s == "failure" || s == "error" {
			bad = append(bad, c)
		}
	}
	if len(bad) > 0 {
		return nextRound(v, rnd, route, nil, "failed: "+strings.Join(bad, ", ")), false
	}
	for _, c := range checks {
		switch s := v.Statuses[c]; {
		case s.State == "success":
		case s.State == stateSkipped && (timedOut || !s.Unsettled):
			skipped = append(skipped, c)
		default:
			waitingFor = append(waitingFor, c)
		}
	}
	if len(waitingFor) == 0 && len(skipped) == 0 {
		return Step{}, true
	}
	skip := fmt.Sprintf("required check skipped: %s; a check that never ran does not count as passed", strings.Join(skipped, ", "))
	if len(waitingFor) == 0 {
		return finish(v, rnd, route, nil, skip, nil), false
	}
	if timedOut {
		var missing []string
		for _, name := range waitingFor {
			if _, ok := v.Statuses[name]; !ok {
				missing = append(missing, name)
			}
		}
		var reasons []string
		if len(skipped) > 0 {
			reasons = append(reasons, skip)
		}
		if len(missing) > 0 {
			reasons = append(reasons, fmt.Sprintf("no result within %ds: %s never reported; check the configured names and CI", checksTimeout, strings.Join(missing, ", ")))
		} else if len(skipped) > 0 {
			reasons = append(reasons, fmt.Sprintf("no result within %ds: %s", checksTimeout, strings.Join(waitingFor, ", ")))
		}
		if len(reasons) > 0 {
			return finish(v, rnd, route, nil, strings.Join(reasons, "; "), nil), false
		}
		return nextRound(v, rnd, route, nil,
			fmt.Sprintf("no result within %ds: ", checksTimeout)+strings.Join(waitingFor, ", ")), false
	}
	s := waitAt("checks", "ChecksPending", "waiting for "+strings.Join(waitingFor, ", "))
	s.Until = since + float64(checksTimeout) + 1
	return s, false
}

func authorRound(key string, n int) bool {
	return key == fmt.Sprintf("round-%d", n) || strings.HasPrefix(key, fmt.Sprintf("resolve-%d-", n))
}

// declinedRound is the author's answer to the round after rnd when it used the decline tool: author
// and reviewer disagree, or the conflict is not safe to resolve, which is a person's call. No
// further round.
func declinedRound(v View, rnd int) *Declined {
	if dc := v.Declined; dc != nil && dc.Round > rnd {
		if a, ok := v.Agents[v.Definition.Stages.Author]; ok && authorRound(a.TurnFor, dc.Round) {
			return dc
		}
	}
	return nil
}

func authorTurn(v View, n int, reason string) Step {
	key := fmt.Sprintf("round-%d", n)
	if a, ok := v.Agents[v.Definition.Stages.Author]; ok && authorRound(a.TurnFor, n) {
		return waitAt("author", "AwaitingHead", fmt.Sprintf("round %d was sent; waiting for its head", n))
	}
	return Step{Action: actionAuthorTurn, Round: n, TurnFor: key, Reason: reason}
}

func nextRound(v View, rnd int, route *Route, verdicts merge.Verdicts, reason string) Step {
	maxRounds := v.Definition.Limits.Rounds
	if rnd >= maxRounds {
		return finish(v, rnd, route, verdicts, fmt.Sprintf("round limit %d reached (%s)", maxRounds, reason), nil)
	}
	return authorTurn(v, rnd+1, reason)
}

// conflictRound asks the author to merge the base branch at commit base into the head.
func conflictRound(v View, rnd int, route *Route, verdicts merge.Verdicts, base string) Step {
	step := nextRound(v, rnd, route, verdicts, "merge conflicts with the base branch")
	if step.Action == actionAuthorTurn {
		step.TurnFor = fmt.Sprintf("resolve-%d-%s-%s", step.Round, v.PR.Head, base)
	}
	return step
}

// finish: handoff is why a person takes the issue (needsHuman), or "".
func finish(v View, rnd int, route *Route, verdicts merge.Verdicts, handoff string, declined *Declined) Step {
	inputs := v.MergeInputs
	if inputs == nil {
		return Step{Action: actionGather}
	}
	d := v.Definition
	if route == nil { // it goes to a person before it was routed
		route = v.provisionalRoute()
	}
	if verdicts == nil {
		verdicts = merge.Verdicts{}
		for _, r := range d.Stages.Review {
			verdicts = append(verdicts, merge.Verdict{Role: r, Verdict: verdictOf(v.Statuses["kfactory/"+r].State)})
		}
	}
	states := map[string]string{}
	for c, s := range v.Statuses {
		states[c] = s.State
	}
	mview := merge.View{Class: route.Class, Head: v.PR.Head, Statuses: states, Required: d.Checks.Required,
		Verdicts: verdicts, SecurityReviewers: d.securityReviewers(),
		Rounds: rnd, MaxRounds: d.Limits.Rounds, Behind: inputs.Behind, SecurityPatch: inputs.SecurityPatch,
		SecurityFindings: inputs.SecurityFindings, PersonOnly: inputs.PersonOnly}
	auto := v.AutoClasses
	decide := func(m merge.View) merge.Decision {
		decision := merge.Decide(m, auto)
		if v.ByPerson != "" {
			decision.Route, decision.Reasons = merge.RouteHuman, append(decision.Reasons, v.ByPerson)
		}
		return decision
	}
	if v.Sub.into(v.PR) {
		decide = merge.DecideFeature
	}
	decision := decide(mview)
	if handoff != "" {
		decision = merge.Decision{Route: "human", Ready: false, Reasons: append([]string{handoff}, decision.Reasons...)}
	} else if inputs.SecurityFindings > 0 {
		return nextRound(v, rnd, route, verdicts, "open inline security findings")
	} else if mview.Behind {
		ahead := mview
		ahead.Behind = false
		automatic := decide(ahead).Route == "automatic"
		if inputs.ConflictBase != "" && (automatic || v.final()) {
			return conflictRound(v, rnd, route, verdicts, inputs.ConflictBase)
		}
		if inputs.MergeabilityPending {
			s := waitAt("decide", "MergeabilityPending", "waiting for GitHub to calculate mergeability")
			s.Until = v.Now + 10
			return s
		}
		if automatic {
			return Step{Action: actionUpdateBranch, Head: v.PR.Head}
		}
	}
	return Step{Action: actionFinish, Decision: decision, NeedsHuman: handoff != "", Handoff: handoff, Declined: declined,
		Route: route}
}

// decisionDescription is the kfactory/decision description of a decision.
func decisionDescription(decision merge.Decision, cls string) string {
	var text string
	if decision.Ready {
		text = fmt.Sprintf("ready: %s, %s", cls, decision.Route)
	} else if len(decision.Reasons) > 0 {
		text = decision.Reasons[0]
	} else {
		text = "not ready"
	}
	return truncate(text, 140)
}
