package controller

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/writepath"
)

// The Agents: where they belong, how they are made, and the phase steps that move one on.

// agentWhere is the issue, role, head and kind of a kfactory Agent of the watched repository.
type agentWhere struct {
	Issue int
	Role  string
	Head  string
	Kind  string
}

// where returns the Agent's place, or ok false when it is not one this controller handles. The
// kind comes from the Agent's own label, so an Agent whose role left the definition is still
// handled (and cleaned up) by what it is.
func (c *Controller) where(agent map[string]any) (agentWhere, bool) {
	_, labels, _ := meta(agent)
	if labels[lRepo] != repoKey(c.cfg.Repo) || !roleKinds[labels[lKind]] {
		return agentWhere{}, false
	}
	issue := labels[lIssue]
	if labels[lRole] == "" || !isDigits(issue) {
		return agentWhere{}, false
	}
	n, err := strconv.Atoi(issue)
	if err != nil {
		return agentWhere{}, false
	}
	return agentWhere{Issue: n, Role: labels[lRole], Head: labels[lHead], Kind: labels[lKind]}, true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func atoiOr(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

func (c *Controller) summary(agent map[string]any) AgentSummary {
	name, labels, notes := meta(agent)
	return AgentSummary{Name: name, Phase: notes[aPhase], TurnFor: notes[aTurnFor], Round: atoiOr(notes[aRound], 0),
		Head: labels[lHead], Error: notes[aError], IssueHash: notes[aIssueHash]}
}

// setPhase moves the Agent to phase in one patch (phase-since changes only with the phase) and
// logs it. A nil value in notes removes that annotation.
func (c *Controller) setPhase(agent map[string]any, phase agentPhase, labels map[string]any, notes map[string]any) error {
	name, _, old := meta(agent)
	annotations := map[string]any{aPhase: string(phase)}
	if old[aPhase] != string(phase) {
		annotations[aSince] = iso(c.now())
	}
	for k, v := range notes {
		annotations[k] = v
	}
	if _, err := c.kube.PatchAgent(name, labels, annotations, nil); err != nil {
		return err
	}
	if !isActive(string(phase)) { // Idle, Done or Failed: the issue's next step is a full pass's to find
		c.moved.Store(true)
	}
	extra := ""
	if e, ok := notes[aError].(string); ok && e != "" {
		extra = ": " + e
	}
	attempt := ""
	if a, ok := notes[aAttempt].(string); ok && a != "" {
		attempt = a
	} else if old[aAttempt] != "" {
		attempt = old[aAttempt]
	} else {
		attempt = "1"
	}
	issueRef := old[aIssue]
	if issueRef == "" {
		issueRef = name
	}
	oldPhase := old[aPhase]
	if oldPhase == "" {
		oldPhase = "?"
	}
	c.logf(fmt.Sprintf("%s: Agent %s %s -> %s (attempt %s)%s", issueRef, name, oldPhase, phase, attempt, extra))
	return nil
}

type compare struct {
	MergeBaseCommit *struct {
		SHA string `json:"sha"`
	} `json:"merge_base_commit"`
	AheadBy  *int `json:"ahead_by"`
	BehindBy int  `json:"behind_by"`
}

func (cmp compare) mergeBaseSHA() string {
	if cmp.MergeBaseCommit == nil {
		return ""
	}
	return cmp.MergeBaseCommit.SHA
}

// mergeBase is the merge base and workspace depth of a pull request, as kreview.
func (c *Controller) mergeBase(pr *PRView) (string, int, error) {
	var cmp compare
	if err := c.github("GET", fmt.Sprintf("/repos/%s/compare/%s...%s", c.cfg.Repo, pr.Base, pr.Head), nil, "", &cmp); err != nil {
		return "", 0, err
	}
	base := cmp.mergeBaseSHA()
	if base == "" || cmp.AheadBy == nil {
		return "", 0, fmt.Errorf("GitHub compare gave no merge base for %s#%d", c.cfg.Repo, pr.Number)
	}
	return base, *cmp.AheadBy + 1, nil
}

// workspaceSource is one repository of an Agent's workspace, complete (a merge patch replaces the list).
func (c *Controller) workspaceSource(ref string, depth int) (map[string]any, error) {
	info, err := c.repoInfo()
	if err != nil {
		return nil, err
	}
	source := map[string]any{"url": fmt.Sprintf("https://github.com/%s.git", c.cfg.Repo), "ref": ref, "depth": depth}
	if info.Private {
		source["credentialRef"] = map[string]any{"name": "kfactory-git-read", "key": "authorization"}
	}
	return source, nil
}

// templateName is the platform AgentTemplate bound to the role, by kind so a renamed role cannot
// accidentally inherit another kind's tools. Only reviewers share a stage.
func (c *Controller) templateName(role, kind string) string {
	name := c.cfg.AgentTemplates[kind]
	if kind == "reviewer" {
		if specific := c.cfg.AgentTemplates["reviewer/"+role]; specific != "" {
			name = specific
		}
	}
	return name
}

// stepModel is the install's model for the role's step, reviewer/<role> before reviewer. It applies
// only to inline roles: a bound AgentTemplate supplies its own model.
func (c *Controller) stepModel(role, kind string) (StepModel, bool) {
	if c.templateName(role, kind) != "" {
		return StepModel{}, false
	}
	if kind == "reviewer" {
		if m, ok := c.cfg.StepModels["reviewer/"+role]; ok {
			return m, true
		}
	}
	m, ok := c.cfg.StepModels[kind]
	return m, ok
}

func (c *Controller) agentTemplate(role, kind string, specRole DefRole) (map[string]any, error) {
	if name := c.templateName(role, kind); name != "" {
		return map[string]any{"ref": map[string]any{"name": name}}, nil
	}
	prompt := specRole.Prompt
	if c.cfg.GatewayURL != "" {
		prompt = strings.ReplaceAll(prompt, "${KFACTORY_GATEWAY}", c.cfg.GatewayURL)
	}
	model, ok := c.cfg.ModelConfigs[specRole.Model]
	if !ok {
		return nil, fmt.Errorf("role %s: unknown model %q", role, specRole.Model)
	}
	if step, ok := c.stepModel(role, kind); ok {
		model = step.ModelConfig
	}
	inline := map[string]any{"systemPrompt": prompt, "modelConfig": map[string]any{"name": model},
		"tools": []any{map[string]any{"mcp": map[string]any{"server": map[string]any{"name": mcpServers[kind]}}}}}
	if specRole.Description != "" {
		inline["description"] = specRole.Description
	}
	return map[string]any{"inline": inline}, nil
}

// createAgent creates one Agent in Pending. Long-lived kinds get their first turn's turn-for and
// round. extra is annotations to add, checkout the commit a gate or round 1 author Agent starts
// from ("" for the head of the default branch).
func (c *Controller) createAgent(role, kind string, issueN int, d *Def, pr *PRView, turnFor string, rnd int, extra map[string]any, checkout string) (bool, error) {
	specRole, ok := d.Roles[role]
	if !ok {
		return false, fmt.Errorf("role %s is not in the definition", role)
	}
	head := ""
	if pr != nil && !longLived(kind) {
		head = pr.Head
	}
	number := issueN
	if head != "" {
		number = pr.Number
	}
	name := agentName(role, c.cfg.Repo, number, head)
	labels := map[string]any{lName: "kfactory", lRole: role, lKind: kind, lRepo: repoKey(c.cfg.Repo), lIssue: strconv.Itoa(issueN)}
	defAnnotation := d.sourceSHA()
	if defAnnotation == "" {
		defAnnotation = "unknown"
	}
	notes := map[string]any{aIssue: fmt.Sprintf("%s#%d", c.cfg.Repo, issueN), aPhase: phasePending, aAttempt: "1",
		aSince: iso(c.now()), aBranch: issueBranch(issueN), aDefinition: defAnnotation}
	if pr != nil {
		labels[lPR] = strconv.Itoa(pr.Number)
		notes[aPR] = fmt.Sprintf("%s#%d", c.cfg.Repo, pr.Number)
	}
	if head != "" {
		labels[lHead] = head
	}
	if turnFor != "" {
		notes[aTurnFor] = turnFor
		notes[aTurnQueued] = iso(c.now())
	}
	if rnd != 0 {
		notes[aRound] = strconv.Itoa(rnd)
	}
	maps.Copy(notes, extra)
	template, err := c.agentTemplate(role, kind, specRole)
	if err != nil {
		return false, err
	}
	harness := c.cfg.HarnessName
	acceptanceTesterHarness := false
	if step, ok := c.stepModel(role, kind); ok && step.Harness != "" {
		harness = step.Harness
	} else if kind == "reviewer" && role == "acceptance-tester" && c.cfg.AcceptanceTesterHarness != "" {
		harness = c.cfg.AcceptanceTesterHarness
		acceptanceTesterHarness = true
	}
	if harness == "" {
		harness = harnessName
	}
	// The install's acceptance tester Harness is chosen for the acceptance tester on purpose and stays as it is; every
	// other step takes the definition's tooling image for its runtime, when the install allows it.
	if !acceptanceTesterHarness {
		if harness, err = c.toolingHarness(harness, d, fmt.Sprintf("%s#%d", c.cfg.Repo, issueN)); err != nil {
			return false, err
		}
	}
	spec := map[string]any{"template": template, "harnessRef": map[string]any{"name": harness}}
	var source map[string]any
	r := rnd
	if r == 0 {
		r = 1
	}
	switch {
	case kind == "author" && pr != nil && r >= 2:
		// a later round never starts from the default branch: the issue branch holds round 1
		source, err = c.workspaceSource(pr.Head, 1)
	case longLived(kind) && checkout != "": // a sub-issue: the head of its feature branch
		source, err = c.workspaceSource(checkout, 1)
	case longLived(kind): // default branch head, depth 1
		var info repoInfo
		info, err = c.repoInfo()
		if err == nil {
			var commit Commit
			err = c.github("GET", fmt.Sprintf("/repos/%s/commits/%s", c.cfg.Repo, info.DefaultBranch), nil, "", &commit)
			if err == nil {
				source, err = c.workspaceSource(commit.SHA, 1)
			}
		}
	case kind == "reviewer": // the head, deep enough for the merge base
		var base string
		var depth int
		base, depth, err = c.mergeBase(pr)
		if err == nil {
			notes[aMergeBase] = base
			source, err = c.workspaceSource(head, depth)
		}
	}
	if err != nil {
		return false, err
	}
	if source != nil {
		spec["workspace"] = map[string]any{"repositories": []any{source}}
	}
	created, err := c.kube.CreateAgent(map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Agent",
		"metadata": map[string]any{"name": name, "namespace": c.cfg.Namespace, "labels": labels, "annotations": notes},
		"spec":     spec})
	if err != nil {
		return false, err
	}
	if created {
		msg := fmt.Sprintf("%s#%d: Agent %s (%s %s) created (Pending)", c.cfg.Repo, issueN, name, kind, role)
		if turnFor != "" {
			msg += ", turn " + turnFor
		}
		if head != "" {
			msg += ", head " + truncate(head, 8)
		}
		c.logf(msg)
		return true, nil
	}
	agents, err := c.kube.ListAgents()
	if err != nil {
		return false, err
	}
	for _, a := range agents {
		n, _, _ := meta(a)
		if _, ok := c.where(a); ok && n == name {
			return false, nil
		}
	}
	// The name is taken by an Agent this controller does not handle (no kind label, for example
	// one made by an earlier release): passing on would stall the issue for good. It is not
	// deleted here: it may be someone else's.
	return false, fmt.Errorf("an Agent named %s exists but is not one of this release's: delete it", name)
}

// queueTurn records the turn on the long-lived Agent (turn-for before any send), creating it if
// needed. The Agent's own phase steps send it. The issue's Agent of that kind is the one,
// whatever role name it was made for (buildView finds it the same way). more is annotations to
// set with the turn, checkout as createAgent takes it.
func (c *Controller) queueTurn(role, kind string, issueN int, agents []map[string]any, d *Def, pr *PRView, turnFor string, rnd int, more map[string]any, checkout string) error {
	var agent map[string]any
	for _, a := range agents {
		if w, ok := c.where(a); ok && w.Kind == kind {
			agent = a
			break
		}
	}
	if agent == nil {
		var forAgent *PRView
		if kind == "author" {
			forAgent = pr
		}
		_, err := c.createAgent(role, kind, issueN, d, forAgent, turnFor, rnd, more, checkout)
		return err
	}
	_, labels, notes := meta(agent)
	if isActive(notes[aPhase]) {
		return fmt.Errorf("%s Agent is in %s; no new turn", role, notes[aPhase])
	}
	if notes[aPhase] == phaseFailed {
		return fmt.Errorf("%s Agent is Failed", role)
	}
	extra := map[string]any{aTurnFor: turnFor, aTurnQueued: iso(c.now()), aAttempt: "1", aTask: nil, aError: nil, aRetry: nil}
	if _, ok := more[aBase]; !ok && notes[aBase] != "" { // a person pointed the pull request at another branch
		extra[aBase] = nil
	}
	maps.Copy(extra, more)
	var newLabels map[string]any
	if kind == "author" && pr != nil {
		newLabels = map[string]any{lPR: strconv.Itoa(pr.Number)}
		extra[aPR] = fmt.Sprintf("%s#%d", c.cfg.Repo, pr.Number)
	}
	if rnd != 0 {
		extra[aRound] = strconv.Itoa(rnd)
	}
	var phase agentPhase = phaseReady
	// A server-side merge leaves the old checkout behind. Open the next
	// author session on the reviewed PR head, as for a retried round.
	if kind == "author" && strings.HasPrefix(notes[aTurnFor], "resolve-") && pr != nil {
		return c.collect(agent, "refresh author checkout after resolving base conflicts")
	}
	if labels[lSession] != "" {
		phase = phaseSessionOpen
	}
	return c.setPhase(agent, phase, newLabels, extra)
}

// outcome says whether the current turn's effect is on GitHub (asked fresh, after the turn
// ended). The author's effect is a commit carrying its round, or its decline comment for that
// round; an answer naming the commit already at the head adds no commit, so it is no effect.
func (c *Controller) outcome(agent map[string]any) (bool, error) {
	w, _ := c.where(agent)
	_, _, notes := meta(agent)
	d := c.definition
	switch w.Kind {
	case "gate":
		var issue ghIssue
		if err := c.github("GET", fmt.Sprintf("/repos/%s/issues/%d", c.cfg.Repo, w.Issue), nil, "", &issue); err != nil {
			return false, err
		}
		for _, l := range issue.Labels {
			if l.Name == d.Labels.Ready || l.Name == d.Labels.NeedsInfo {
				return true, nil
			}
		}
		return false, nil
	case "author":
		pr, err := c.pullOf(w.Issue)
		if err != nil {
			return false, err
		}
		if pr == nil || pr.State != "open" {
			return false, nil
		}
		rnd := atoiOr(notes[aRound], 1)
		commits, err := listInto[Commit](c, fmt.Sprintf("/repos/%s/pulls/%d/commits", c.cfg.Repo, pr.Number))
		if err != nil {
			return false, err
		}
		if prRound(ownCommits(commits, writepath.FeatureHead(pr.Body))) >= rnd {
			return true, nil
		}
		declined, err := c.findDecline(pr.Number, agent)
		return declined != nil, err
	}
	statuses, err := c.headStatuses(w.Head)
	if err != nil {
		return false, err
	}
	if w.Kind == "router" {
		_, ok := statuses[cRoute]
		return ok, nil
	}
	s := statuses["kfactory/"+w.Role].State
	return s == "success" || s == "failure", nil
}

func (c *Controller) turnEnded(agent map[string]any) error {
	w, _ := c.where(agent)
	var phase agentPhase = phaseDone
	if longLived(w.Kind) {
		phase = phaseIdle
	}
	return c.setPhase(agent, phase, nil, map[string]any{aError: nil, aRetry: nil})
}

// pointAtIssueBranch: before a new session of a round 2 or later, the author's workspace becomes
// the head of kfactory/issue-<n>, so a retry builds on the earlier rounds instead of the default
// branch. Patches spec.workspace and moves the Agent back to Pending until kagent reports it
// Ready for the new generation. False when nothing changed. That kagent prepares a new workspace
// after such a patch is not verified.
func (c *Controller) pointAtIssueBranch(agent map[string]any) (bool, error) {
	w, _ := c.where(agent)
	pr, err := c.pullOf(w.Issue)
	if err != nil {
		return false, err
	}
	if pr == nil || pr.State != "open" {
		return false, nil
	}
	head := pr.Head.SHA
	if ref := firstWorkspaceRef(agent); ref != nil && *ref == head {
		return false, nil
	}
	name, _, _ := meta(agent)
	source, err := c.workspaceSource(head, 1)
	if err != nil {
		return false, err
	}
	// One patch: were the phase a second one and lost, the next pass would find the workspace
	// moved and open a session before kagent prepared it.
	if _, err := c.kube.PatchAgent(name, nil, map[string]any{aPhase: phasePending, aSince: iso(c.now())},
		map[string]any{"workspace": map[string]any{"repositories": []any{source}}}); err != nil {
		return false, err
	}
	c.logf(fmt.Sprintf("%s#%d: Agent %s workspace moved to kfactory/issue-%d at %s for a new session",
		c.cfg.Repo, w.Issue, name, w.Issue, truncate(head, 8)))
	return true, nil
}

// firstWorkspaceRef is spec.workspace.repositories[0].ref, or nil when there is no repository.
func firstWorkspaceRef(agent map[string]any) *string {
	spec, _ := agent["spec"].(map[string]any)
	ws, _ := spec["workspace"].(map[string]any)
	repos, _ := ws["repositories"].([]any)
	if len(repos) == 0 {
		return nil
	}
	first, _ := repos[0].(map[string]any)
	ref := str(first["ref"])
	return &ref
}

// expired says whether the Agent has been in its phase for longer than seconds. The backoff
// before a retry does not count, so every attempt gets the whole limit.
func (c *Controller) expired(a agentState, seconds int) bool {
	from := a.Since
	if a.Retry.After(from) {
		from = a.Retry
	}
	now := time.Unix(0, int64(c.now()*float64(time.Second)))
	return now.Sub(from) > time.Duration(seconds)*time.Second
}

// stepFailed decides what a failed step costs. A transient error says nothing about the turn, so
// until the turn's time limit the Agent keeps its phase, session, task and attempt, and a later
// pass takes the step again. Everything else, and an outage that outlasts the limit, fails the
// attempt. Pending has no attempt to fail: step ends it at its own limit.
func (c *Controller) stepFailed(agent map[string]any, cause error) error {
	a := c.readState(agent)
	if isTransient(cause) && (a.Phase == phasePending || !c.expired(a, c.cfg.TurnTimeout)) {
		return c.keep(agent, cause)
	}
	return c.fail(agent, cause)
}

// keep records a transient error and changes nothing else. Not even the phase is written: the
// failed call may be a phase patch that was applied although its answer was lost.
func (c *Controller) keep(agent map[string]any, cause error) error {
	a := c.readState(agent)
	text := truncate(waiting+oneLine(cause.Error()), 300)
	if a.Error == text {
		return nil
	}
	if _, err := c.kube.PatchAgent(a.Name, nil, map[string]any{aError: text}, nil); err != nil {
		return err
	}
	ref := a.IssueRef
	if ref == "" {
		ref = a.Name
	}
	c.logf(fmt.Sprintf("%s: Agent %s stays in %s (attempt %d): %s", ref, a.Name, a.Phase, a.Attempt, text))
	return nil
}

// fail: the current attempt failed. Retry on a new session after a backoff, or give up.
func (c *Controller) fail(agent map[string]any, cause error) error {
	name, _, notes := meta(agent)
	attempt := atoiOr(notes[aAttempt], 1)
	text := truncate(oneLine(cause.Error()), 300)
	if text == "" {
		text = fmt.Sprintf("%T", cause)
	}
	if notes[aPhase] == phaseSessionOpen || notes[aPhase] == phaseTurnSent || (notes[aPhase] == phaseReady && attempt > 1) {
		// the turn, or an earlier attempt's, may have done its work anyway (a lost answer, a late reply)
		done, err := c.outcome(agent)
		if err != nil {
			ref := notes[aIssue]
			if ref == "" {
				ref = name
			}
			c.logf(fmt.Sprintf("%s: could not check GitHub for the turn's effect: %v", ref, err))
			// A retry checks again before its session. Giving up does not, so it waits for GitHub
			// to answer, for one more time limit at most.
			if attempt >= c.cfg.MaxAttempts && isTransient(err) && !c.expired(c.readState(agent), 2*c.cfg.TurnTimeout) {
				return c.keep(agent, err)
			}
		} else if done {
			return c.turnEnded(agent)
		}
	}
	if attempt < c.cfg.MaxAttempts {
		return c.setPhase(agent, phaseReady, nil, map[string]any{aAttempt: strconv.Itoa(attempt + 1), aTask: nil,
			aError: text, aRetry: iso(c.now() + backoff(c.cfg.RetryBackoff, attempt))})
	}
	return c.setPhase(agent, phaseFailed, nil, map[string]any{aError: text})
}

var turnKeyRE = regexp.MustCompile(`[^a-z0-9-]+`)

// sessionRequestID keys kagent's idempotent CreateSession. It names the Agent object by its UID as
// well as its name, so an Agent deleted and created again under the same name opens new sessions
// on its own template, never the sessions (and the model) of the one it replaces.
func sessionRequestID(agent map[string]any, turn string, attempt int) string {
	name, _, _ := meta(agent)
	m, _ := agent["metadata"].(map[string]any)
	if uid := str(m["uid"]); uid != "" {
		return fmt.Sprintf("kfactory-%s-%s-%s-a%d", name, uid, turn, attempt)
	}
	return fmt.Sprintf("kfactory-%s-%s-a%d", name, turn, attempt)
}

// agentState is the typed boundary for the labels and annotations consumed
// by the session lifecycle. Kubernetes patches still operate on the raw object.
type agentState struct {
	agentWhere
	Phase                                         agentPhase
	Name, Session, Task, TurnFor, Error, IssueRef string
	Attempt, Round                                int
	Since, Retry                                  time.Time
}

func (c *Controller) readState(agent map[string]any) agentState {
	name, labels, notes := meta(agent)
	w, _ := c.where(agent)
	return agentState{agentWhere: w, Name: name, Phase: agentPhase(notes[aPhase]), Session: labels[lSession],
		Task: notes[aTask], TurnFor: notes[aTurnFor], Error: notes[aError], IssueRef: notes[aIssue],
		Attempt: atoiOr(notes[aAttempt], 1), Round: atoiOr(notes[aRound], 1),
		Since: time.Unix(int64(parseISO(notes[aSince])), 0), Retry: time.Unix(int64(parseISO(notes[aRetry])), 0)}
}

// step takes at most one phase step of one unfinished Agent. Fails when the step fails.
func (c *Controller) step(agent map[string]any) error {
	a := c.readState(agent)
	role, kind, name, attempt := a.Role, a.Kind, a.Name, a.Attempt
	switch a.Phase {
	case phasePending:
		status, _ := agent["status"].(map[string]any)
		var ready map[string]any
		conditions, _ := status["conditions"].([]any)
		for _, cond := range conditions {
			if m, ok := cond.(map[string]any); ok && m["type"] == "Ready" {
				ready = m
				break
			}
		}
		// After a spec patch, a Ready of the previous generation does not count.
		m, _ := agent["metadata"].(map[string]any)
		generation, hasGeneration := number(m["generation"])
		current := true
		if hasGeneration {
			best, seen := -1.0, false
			for _, g := range []any{ready["observedGeneration"], status["observedGeneration"]} {
				if n, ok := number(g); ok {
					seen = true
					if n > best {
						best = n
					}
				}
			}
			current = !seen || best >= generation
		}
		if str(ready["status"]) == "True" && current {
			return c.setPhase(agent, phaseReady, nil, nil)
		}
		if c.expired(a, c.cfg.ReadyTimeout) {
			why := strings.TrimSpace(fmt.Sprintf("Agent not Ready after %ds: %s %s", c.cfg.ReadyTimeout, str(ready["reason"]), str(ready["message"])))
			return c.setPhase(agent, phaseFailed, nil, map[string]any{aError: truncate(why, 300)})
		}
		return nil

	case phaseReady:
		if c.now() < float64(a.Retry.Unix()) {
			return nil
		}
		if attempt > 1 { // the last attempt may have done it after all
			done, err := c.outcome(agent)
			if err != nil {
				return err
			}
			if done {
				return c.turnEnded(agent)
			}
		}
		if kind == "author" && a.Round >= 2 {
			moved, err := c.pointAtIssueBranch(agent)
			if err != nil {
				return err
			}
			if moved {
				return nil
			}
		}
		turnFor := a.TurnFor
		if turnFor == "" {
			turnFor = "turn"
		}
		if strings.HasPrefix(turnFor, "resolve-") {
			turnFor = fmt.Sprintf("resolve-%d", a.Round)
		}
		turn := turnKeyRE.ReplaceAllString(strings.ToLower(turnFor), "-")
		sid, err := c.kagent.CreateSession(name, sessionRequestID(agent, turn, attempt))
		if err != nil {
			return err
		}
		// the label is what the MCP server serves: set before any turn can call the tools
		return c.setPhase(agent, phaseSessionOpen, map[string]any{lSession: sid}, nil)

	case phaseSessionOpen:
		sid := a.Session
		if sid == "" {
			return errors.New("phase SessionOpen but no session-id label")
		}
		// An earlier send may have been accepted although its answer, or the TurnSent patch after
		// it, was lost, and nothing in the cluster would say so. While that turn runs kagent
		// refuses this send; once it has ended only GitHub knows.
		done, err := c.outcome(agent)
		if err != nil {
			return err
		}
		if done {
			return c.turnEnded(agent)
		}
		text := turnText(kind, role, a.TurnFor, a.Round)
		taskID, err := c.kagent.Send(name, sid, text)
		if err != nil { // a refusal because a turn runs is transient: the next send is to this session too
			return err
		}
		return c.setPhase(agent, phaseTurnSent, nil, map[string]any{aTask: taskID, aError: nil})

	case phaseTurnSent:
		taskID := a.Task
		if taskID == "" {
			return errors.New("phase TurnSent but no task id")
		}
		state, reply, err := c.kagent.Task(name, taskID)
		if err != nil {
			return err
		}
		timedOut := c.expired(a, c.cfg.TurnTimeout)
		if !doneStates[state] && !timedOut {
			if strings.HasPrefix(a.Error, waiting) { // kagent answers again
				return c.setPhase(agent, phaseTurnSent, nil, map[string]any{aError: nil})
			}
			return nil
		}
		last := "(none)"
		if reply != "" {
			lines := splitLines(reply)
			last = lines[len(lines)-1]
		}
		ended := state
		if !doneStates[state] {
			ended = "still running at the time limit"
		}
		c.logf(fmt.Sprintf("%s: %s turn %s ended, %s; last line: %s", a.IssueRef, role, taskID, ended, truncate(last, 200)))
		done, err := c.outcome(agent)
		if err != nil {
			return err
		}
		if done {
			return c.turnEnded(agent)
		}
		st := state
		if st == "" {
			st = "no state"
		}
		to := ""
		if timedOut {
			to = ", timed out"
		}
		return fmt.Errorf("the %s turn left no effect on GitHub (%s%s)", role, st, to)
	}
	return nil
}

// number reads a JSON number (float64, int64 or json.Number) as a float.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case interface{ Float64() (float64, error) }:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// collect deletes the Agent, and first (best effort) its current kagent session.
func (c *Controller) collect(agent map[string]any, why string) error {
	name, labels, notes := meta(agent)
	sid := labels[lSession]
	session := ""
	if sid != "" {
		if err := c.kagent.DeleteSession(sid); err != nil { // the Agent goes anyway; kagent may refuse right after a turn
			session = fmt.Sprintf(", session %s left in kagent (%v)", sid, err)
		} else {
			session = fmt.Sprintf(", session %s deleted", sid)
		}
	}
	if err := c.kube.DeleteAgent(name); err != nil {
		return err
	}
	c.moved.Store(true)
	ref := notes[aIssue]
	if ref == "" {
		ref = name
	}
	c.logf(fmt.Sprintf("%s: Agent %s deleted (%s)%s", ref, name, why, session))
	return nil
}
