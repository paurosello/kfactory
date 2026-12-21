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
}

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
	ConflictBase     string // exact base commit when GitHub reports a conflict
	Behind           bool
	SecurityPatch    *policy.SecurityCheck
	SecurityFindings int
	Reviews          []RoleReview
}

// View is everything nextStep reads:
//
//	Now           seconds
//	Reply         id of the newest person comment newer than every App comment, or ""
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
type View struct {
	Now          float64
	Issue        IssueView
	Reply        string
	ReplyAt      float64
	PR           *PRView
	Round        int
	Statuses     map[string]StatusView
	Agents       map[string]AgentSummary
	GateLeft     *AgentSummary
	Commits      []Commit
	Definition   *Def
	DefinitionOK bool
	Declined     *Declined
	AutoClasses  []string
	MergeInputs  *MergeInputs
	AgentCount   int
}

type Action string

const (
	actionAddPreviewLabel    Action = "add_preview_label"
	actionRemovePreviewLabel Action = "remove_preview_label"
	actionAuthorTurn         Action = "author_turn"
	actionCleanup            Action = "cleanup"
	actionFinish             Action = "finish"
	actionGather             Action = "gather"
	actionGiveUp             Action = "give_up"
	actionResumeDelivery     Action = "resume_delivery"
	actionSetRoute           Action = "set_route"
	actionSpecTurn           Action = "spec_turn"
	actionStartReviewers     Action = "start_reviewers"
	actionStartRouter        Action = "start_router"
	actionUpdateBranch       Action = "update_branch"
	actionWait               Action = "wait"
)

// Step is next_step's answer. Action is one of wait, cleanup, give_up, spec_turn, author_turn,
// start_router, set_route, add_preview_label, remove_preview_label, start_reviewers, gather,
// update_branch, finish;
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
	// The preview deploys a head only after every security reviewer passed that head. A label
	// left from an earlier head, or one the route no longer asks for, comes off before anything
	// else: also while the author's turn runs, or the issue is with a person.
	securityPassed := true
	for _, r := range d.securityReviewers() {
		if verdictOf(v.Statuses["kfactory/"+r].State) != "pass" {
			securityPassed = false
		}
	}
	route := parseRoute(v.Statuses[cRoute].Description)
	if pr != nil && slices.Contains(pr.Labels, names.Preview) && (route == nil || !route.Preview || !securityPassed) {
		return Step{Action: actionRemovePreviewLabel}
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
	if gate == "" && v.GateLeft != nil && isActive(v.GateLeft.Phase) {
		// The gate stage was removed while the issue's gate Agent was in a turn: the author starts
		// only once that turn is over (the controller then deletes the Agent).
		return waitAt("gate", "AgentRunning", "a gate turn from before the gate stage was removed is running")
	}
	if gate != "" && !slices.Contains(labels, names.Ready) && pr == nil {
		spec, hasSpec := agents[gate]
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
			return waitAt("gate", "AwaitingReply", fmt.Sprintf("waiting for a reply to the %s questions", gate))
		}
		key := reply
		if key == "" {
			key = "issue"
		}
		if hasSpec && spec.TurnFor == key {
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

	// 3. route (left out: the controller sets the rule floor itself)
	if route == nil {
		router := d.Stages.Route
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

	// The author answered its round with the decline tool: author and reviewer disagree, which
	// is a person's call. No further round.
	if dc := v.Declined; dc != nil && dc.Round > rnd {
		if a, ok := agents[author]; ok && authorRound(a.TurnFor, dc.Round) {
			return finish(v, rnd, route, nil, fmt.Sprintf("the author declined round %d", dc.Round), dc)
		}
	}

	// 4. checks
	if s, done := awaitChecks(v, rnd, route, nil, d.Checks.Required, statuses[cRoute].Since, ""); !done {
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
	// 5a. preview: once every security reviewer passed this head, even while others still review
	if route.Preview && securityPassed && !slices.Contains(pr.Labels, names.Preview) {
		return Step{Action: actionAddPreviewLabel}
	}
	if len(none) > 0 {
		return waitAt("review", "ReviewsPending", "waiting for "+strings.Join(none, ", ")+" review")
	}

	// 6. changes
	if len(changes) > 0 {
		return nextRound(v, rnd, route, verdicts, "changes from "+strings.Join(changes, " and ")+" review")
	}

	// 6a. the preview, timed from when it could start: the last security verdict, or the last
	// required check without a security reviewer
	if route.Preview {
		since := statuses[cRoute].Since
		contexts := append([]string{}, d.Checks.Required...)
		for _, r := range d.securityReviewers() {
			contexts = append(contexts, "kfactory/"+r)
		}
		for _, c := range contexts {
			since = max(since, statuses[c].Since)
		}
		if s, done := awaitChecks(v, rnd, route, verdicts, []string{d.Checks.Preview}, since, d.Checks.Preview); !done {
			return s
		}
	}

	// 7. every review pass
	return finish(v, rnd, route, verdicts, "", nil)
}

// awaitChecks waits for contexts to succeed, counting the checks time limit from since.
// A failure requests another round; one of held is not final until the time limit (a new head
// can carry the previous head's failure for a few seconds, and a late image gives failure first
// and success later). A skipped check never ran: it does not pass, and as the author can often
// not change that, it goes to a person instead of asking for a round. That waits until every
// other context has its result, because a failure still goes to the author first. done is true
// when every context succeeded.
func awaitChecks(v View, rnd int, route *Route, verdicts merge.Verdicts, checks []string, since float64, held string) (Step, bool) {
	checksTimeout := v.Definition.Limits.ChecksTimeoutSeconds
	state := func(c string) string { return v.Statuses[c].State }
	timedOut := v.Now-since > float64(checksTimeout)
	var bad, waitingFor, skipped []string
	for _, c := range checks {
		s := state(c)
		if (s == "failure" || s == "error") && (timedOut || c != held) {
			bad = append(bad, c)
		}
	}
	if len(bad) > 0 {
		return nextRound(v, rnd, route, verdicts, "failed: "+strings.Join(bad, ", ")), false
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
		return finish(v, rnd, route, verdicts, skip, nil), false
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
			reasons = append(reasons, fmt.Sprintf("no result within %ds: %s never reported; check the configured names and CI or preview provider", checksTimeout, strings.Join(missing, ", ")))
		} else if len(skipped) > 0 {
			reasons = append(reasons, fmt.Sprintf("no result within %ds: %s", checksTimeout, strings.Join(waitingFor, ", ")))
		}
		if len(reasons) > 0 {
			return finish(v, rnd, route, verdicts, strings.Join(reasons, "; "), nil), false
		}
		return nextRound(v, rnd, route, verdicts,
			fmt.Sprintf("no result within %ds: ", checksTimeout)+strings.Join(waitingFor, ", ")), false
	}
	s := waitAt("checks", "ChecksPending", "waiting for "+strings.Join(waitingFor, ", "))
	s.Until = since + float64(checksTimeout) + 1
	return s, false
}

func authorRound(key string, n int) bool {
	return key == fmt.Sprintf("round-%d", n) || strings.HasPrefix(key, fmt.Sprintf("resolve-%d-", n))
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

// finish: handoff is why a person takes the issue (needsHuman), or "".
func finish(v View, rnd int, route *Route, verdicts merge.Verdicts, handoff string, declined *Declined) Step {
	inputs := v.MergeInputs
	if inputs == nil {
		return Step{Action: actionGather}
	}
	d := v.Definition
	required := append([]string{}, d.Checks.Required...)
	if route.Preview {
		required = append(required, d.Checks.Preview)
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
	mview := merge.View{Class: route.Class, Head: v.PR.Head, Statuses: states, Required: required,
		Verdicts: verdicts, SecurityReviewers: d.securityReviewers(),
		Rounds: rnd, MaxRounds: d.Limits.Rounds, Behind: inputs.Behind, SecurityPatch: inputs.SecurityPatch,
		SecurityFindings: inputs.SecurityFindings}
	auto := v.AutoClasses
	decision := merge.Decide(mview, auto)
	if handoff != "" {
		decision = merge.Decision{Route: "human", Ready: false, Reasons: append([]string{handoff}, decision.Reasons...)}
	} else if inputs.SecurityFindings > 0 {
		return nextRound(v, rnd, route, verdicts, "open inline security findings")
	} else if mview.Behind {
		ahead := mview
		ahead.Behind = false
		if merge.Decide(ahead, auto).Route == "automatic" {
			if inputs.ConflictBase != "" {
				step := nextRound(v, rnd, route, verdicts, "merge conflicts with the base branch")
				if step.Action == actionAuthorTurn {
					step.TurnFor = fmt.Sprintf("resolve-%d-%s-%s", step.Round, v.PR.Head, inputs.ConflictBase)
				}
				return step
			}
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
