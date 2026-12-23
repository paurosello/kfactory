package controller

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/paurosello/kfactory/internal/policy"
)

// Reading GitHub: the issue's pull request, the head's statuses, the merge inputs.

type repoInfo struct {
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

func (c *Controller) repoInfo() (repoInfo, error) {
	var info repoInfo
	err := c.cachedInto("/repos/"+c.cfg.Repo, &info)
	return info, err
}

// openIssues lists the open issues with the trigger label (the list also returns pull requests:
// left out).
func (c *Controller) openIssues(trigger string) ([]ghIssue, error) {
	items, err := listInto[ghIssue](c, fmt.Sprintf("/repos/%s/issues?state=open&labels=%s", c.cfg.Repo, url.QueryEscape(trigger)))
	if err != nil {
		return nil, err
	}
	out := []ghIssue{}
	for _, i := range items {
		if i.PullRequest == nil {
			out = append(out, i)
		}
	}
	return out, nil
}

// pullOf is the pull request from kfactory/issue-<n>: the open one, else the newest closed one,
// else nil.
func (c *Controller) pullOf(number int) (*ghPull, error) {
	pulls, err := c.pullsOf(number)
	if err != nil || len(pulls) == 0 {
		return nil, err
	}
	var best *ghPull
	for _, open := range []bool{true, false} {
		for i := range pulls {
			p := &pulls[i]
			if open && p.State != "open" {
				continue
			}
			if best == nil || p.Number > best.Number {
				best = p
			}
		}
		if best != nil {
			break
		}
	}
	return best, nil
}

// pullsOf are all pull requests from kfactory/issue-<n>, open and closed.
func (c *Controller) pullsOf(number int) ([]ghPull, error) {
	return listInto[ghPull](c, fmt.Sprintf("/repos/%s/pulls?state=all&head=%s:kfactory/issue-%d", c.cfg.Repo, c.cfg.Owner, number))
}

// statusApp names the App allowed to write a factory context. External checks
// have no configured producer here.
func (c *Controller) statusApp(context string) string {
	switch context {
	case cDecision, cDefinition:
		return "merger"
	case cRoute:
		if c.definition != nil && c.definition.Stages.Route == nil {
			return "merger"
		}
		return "reviewer"
	}
	if c.definition != nil && strings.HasPrefix(context, "kfactory/") && slices.Contains(c.definition.Stages.Review, strings.TrimPrefix(context, "kfactory/")) {
		return "reviewer"
	}
	return ""
}

// latestStatuses uses the status history because the combined status omits
// creator. GitHub lists newest first. Never fall back to an older success.
func (c *Controller) latestStatuses(head string) (map[string]ghStatus, error) {
	history, err := listInto[ghStatus](c, fmt.Sprintf("/repos/%s/commits/%s/statuses", c.cfg.Repo, head))
	if err != nil {
		return nil, err
	}
	out := map[string]ghStatus{}
	seen := map[string]bool{}
	for _, s := range history {
		key := strings.ToLower(s.Context)
		if !seen[key] {
			out[s.Context] = s
			seen[key] = true
		}
	}
	return out, nil
}

// headStatuses combines all latest runs and the latest status of a name. Keep the failing
// run's details for the proof, then pending, then success. A name is skipped only when
// every run of it was.
func (c *Controller) headStatuses(head string) (map[string]StatusView, error) {
	out := map[string]StatusView{}
	add := func(name string, s StatusView) {
		old, ok := out[name]
		was, is := statePrecedence(old.State), statePrecedence(s.State)
		if ok && old.State == stateSkipped && s.State == stateSkipped {
			s.suites = append(slices.Clone(old.suites), s.suites...)
		}
		if !ok || is > was || (is == was && is < statePrecedence("failure")) { // the first failure stays
			out[name] = s
		}
	}
	for n := 1; ; n++ {
		var checks struct {
			CheckRuns []ghCheckRun `json:"check_runs"`
			Total     int          `json:"total_count"`
		}
		if err := c.cachedInto(fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=%d&page=%d", c.cfg.Repo, head, page, n), &checks); err != nil {
			return nil, err
		}
		for _, run := range checks.CheckRuns {
			if c.statusApp(run.Name) != "" {
				return nil, fmt.Errorf("check run conflicts with factory status %s", run.Name)
			}
			desc := run.Conclusion
			if desc == "" {
				desc = run.Status
			}
			view := StatusView{State: checkState(run), Description: desc, Since: parseISO(run.StartedAt), URL: run.HTMLURL}
			if view.State == stateSkipped && run.CheckSuite.ID != 0 {
				view.suites = []int64{run.CheckSuite.ID}
			}
			add(run.Name, view)
		}
		if len(checks.CheckRuns) < page {
			if (n-1)*page+len(checks.CheckRuns) < checks.Total {
				return nil, fmt.Errorf("incomplete check runs on %s", head)
			}
			break
		}
	}
	statuses, err := c.latestStatuses(head)
	if err != nil {
		return nil, err
	}
	for _, s := range statuses {
		if app := c.statusApp(s.Context); app != "" {
			if c.logins[app] == "" || s.Creator.Login != c.logins[app] {
				return nil, fmt.Errorf("%s on %s was not posted by the %s App", s.Context, head, app)
			}
			if s.Context == cRoute && s.State != "success" {
				return nil, fmt.Errorf("route on %s is %s", head, s.State)
			}
		}
		add(s.Context, StatusView{State: s.State, Description: s.Description, Since: parseISO(s.CreatedAt), URL: s.TargetURL})
	}
	return out, nil
}

// settleSkipped marks the skipped checks among names whose workflow is still running. When a
// person re-runs a failed job, the jobs that need it keep their skipped run of the first attempt
// until they start again: only the check suite tells that such a skip can still be replaced.
func (c *Controller) settleSkipped(statuses map[string]StatusView, names []string) error {
	for _, name := range names {
		s := statuses[name]
		if s.State != stateSkipped {
			continue
		}
		for _, id := range s.suites {
			var suite struct {
				Status string `json:"status"`
			}
			if err := c.cachedInto(fmt.Sprintf("/repos/%s/check-suites/%d", c.cfg.Repo, id), &suite); err != nil {
				return err
			}
			if suite.Status != "completed" {
				s.Unsettled = true
				statuses[name] = s
				break
			}
		}
	}
	return nil
}

// Require independent attestations on the same advisory. The reviews
// linked in the proof bundle retain each reviewer's sources and reasoning.
func securityPatchCheck(evidence []*policy.PatchEvidence) *policy.SecurityCheck {
	var advisory string
	for _, e := range evidence {
		if e == nil || e.Validate() != nil {
			return &policy.SecurityCheck{Reasons: []string{"missing security reviewer verification"}}
		}
		if advisory != "" && advisory != e.Advisory {
			return &policy.SecurityCheck{Reasons: []string{"security reviewers did not agree on the advisory"}}
		}
		advisory = e.Advisory
	}
	if advisory == "" {
		return &policy.SecurityCheck{Reasons: []string{"missing security reviewer verification"}}
	}
	return &policy.SecurityCheck{OK: true, Reasons: []string{"All security reviewers verified the same advisory on this head. See their reviews for sources and reasoning."}}
}

// roleReviews lists every review of the pull request that counts, oldest first: written by the
// reviewer App and with the marker of a role of the current review stage.
func (c *Controller) roleReviews(prNumber int, reviewers []string) ([]RoleReview, error) {
	pattern := reviewPattern(reviewers)
	if pattern == nil {
		return []RoleReview{}, nil
	}
	reviews, err := listInto[ghReview](c, fmt.Sprintf("/repos/%s/pulls/%d/reviews", c.cfg.Repo, prNumber))
	if err != nil {
		return nil, err
	}
	out := []RoleReview{}
	for _, r := range reviews {
		login := ""
		if r.User != nil {
			login = r.User.Login
		}
		if r.State != "COMMENTED" || c.cfg.ReviewBot == "" || login != c.cfg.ReviewBot || login != c.logins["reviewer"] {
			continue
		}
		if m := pattern.FindStringSubmatch(r.Body); m != nil {
			out = append(out, RoleReview{Profile: m[1], Verdict: m[2], Commit: r.CommitID, URL: r.HTMLURL, ID: r.ID, Patch: policy.ReviewEvidence(r.Body)})
		}
	}
	return out, nil
}

// findDecline is the author's decline comment for the Agent's current round, made after that
// turn was queued, or nil. Only the author App's comments count: anyone could copy the first line.
func (c *Controller) findDecline(prNumber int, agent map[string]any) (*Declined, error) {
	_, _, notes := meta(agent)
	rnd := atoiOr(notes[aRound], 0)
	login := c.logins["author"]
	if rnd < 2 || login == "" {
		return nil, nil
	}
	queued := parseISO(notes[aTurnQueued])
	comments, err := listInto[ghComment](c, fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, prNumber))
	if err != nil {
		return nil, err
	}
	for i := len(comments) - 1; i >= 0; i-- {
		cm := comments[i]
		if cm.User == nil || cm.User.Login != login {
			continue
		}
		if n, text, ok := parseDecline(cm.Body); ok && n == rnd && parseISO(cm.CreatedAt) >= queued {
			return &Declined{Round: rnd, Text: text, URL: cm.HTMLURL}, nil
		}
	}
	return nil, nil
}

// gather reads the merge inputs next_step asks for: behind, the Security patch check, security
// findings, and the reviews (for the proof bundle).
func (c *Controller) gather(v View) (*MergeInputs, error) {
	pr, d := v.PR, v.Definition
	var cmp compare
	if err := c.github("GET", fmt.Sprintf("/repos/%s/compare/%s...%s", c.cfg.Repo, pr.Base, pr.Head), nil, "", &cmp); err != nil {
		return nil, err
	}
	reviews, err := c.roleReviews(pr.Number, d.Stages.Review)
	if err != nil {
		return nil, err
	}
	if v.Rebased != "" { // a person takes it whatever the reviews say, which may be another pull request's
		return &MergeInputs{Behind: cmp.BehindBy > 0, Reviews: reviews}, nil
	}
	findings := 0
	security := d.securityReviewers()
	var evidence []*policy.PatchEvidence
	for _, role := range d.Stages.Review {
		if v.Statuses["kfactory/"+role].State != "success" {
			if slices.Contains(security, role) {
				evidence = append(evidence, nil)
			}
			continue
		}
		var mine []RoleReview
		for _, r := range reviews {
			if r.Profile == role && r.Commit == pr.Head {
				mine = append(mine, r)
			}
		}
		// The server posts one review per role and head before the status.
		// Wait for consistent reads instead of treating absent evidence as a pass.
		if len(mine) != 1 || mine[0].Verdict != "pass" {
			return nil, fmt.Errorf("expected one matching pass review for %s on %s", role, pr.Head)
		}
		if slices.Contains(security, role) {
			evidence = append(evidence, mine[0].Patch)
			comments, err := c.listAll(fmt.Sprintf("/repos/%s/pulls/%d/reviews/%s/comments", c.cfg.Repo, pr.Number,
				strconv.FormatInt(mine[0].ID, 10)))
			if err != nil {
				return nil, err
			}
			findings += len(comments)
		}
	}
	route := v.route()
	if route == nil && v.final() { // it can go to a person before the route
		route = v.provisionalRoute()
	}
	if route == nil {
		return nil, fmt.Errorf("%s cannot be read", cRoute)
	}
	var sp *policy.SecurityCheck
	if route.Class == "security-patch" {
		sp = securityPatchCheck(evidence)
	}
	inputs := &MergeInputs{Behind: cmp.BehindBy > 0, SecurityPatch: sp, SecurityFindings: findings, Reviews: reviews}
	// A change to the definition is always sensitive. normal is checked too: GitHub's list, which
	// the class came from, may have been cut short.
	if policy.Rank[route.Class] >= policy.Rank[policy.Normal] && !v.Sub.into(pr) {
		files, err := listInto[ghFile](c, fmt.Sprintf("/repos/%s/pulls/%d/files", c.cfg.Repo, pr.Number))
		if err != nil {
			return nil, err
		}
		inputs.PersonOnly = personOnly(files)
	}
	if inputs.Behind && v.final() {
		// A feature's pull request gets a conflict round also when a person will merge it.
		var current ghPull
		if err := c.github("GET", fmt.Sprintf("/repos/%s/pulls/%d", c.cfg.Repo, pr.Number), nil, "", &current); err != nil {
			return nil, err
		}
		if current.State != "open" || current.Head.SHA != pr.Head || current.Base.Ref != pr.Base || current.Base.SHA == "" {
			return nil, errors.New("pull request changed while its merge inputs were read")
		}
		inputs.MergeabilityPending = current.Mergeable == nil
		if current.Mergeable != nil && !*current.Mergeable {
			inputs.ConflictBase = current.Base.SHA
		}
	}
	return inputs, nil
}

// labeler is the login of the person who last applied the trigger label, or "".
func (c *Controller) labeler(number int, trigger string) (string, error) {
	events, err := listInto[ghEvent](c, fmt.Sprintf("/repos/%s/issues/%d/events", c.cfg.Repo, number))
	if err != nil {
		return "", err
	}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Event == "labeled" && e.Label != nil && e.Label.Name == trigger && e.Actor != nil && !isApp(e.Actor) {
			return e.Actor.Login, nil
		}
	}
	return "", nil
}

// ownComments are the comments on an issue or pull request written by the author App, whose
// token the controller posts with. Only these can hold one of the controller's markers. Fails
// when that login is unknown, as a marker that cannot be found again would be posted every pass.
func (c *Controller) ownComments(number int) ([]ghComment, error) {
	return c.commentsBy(number, "author")
}

// commentsBy are the comments on an issue or pull request written by these factory Apps. Fails
// when one's login is unknown.
func (c *Controller) commentsBy(number int, apps ...string) ([]ghComment, error) {
	logins := make([]string, len(apps))
	for i, app := range apps {
		if logins[i] = c.logins[app]; logins[i] == "" {
			return nil, fmt.Errorf("the %s App's login is unknown (GitHub gave no app_slug): "+
				"the controller cannot tell the factory's own comments", app)
		}
	}
	comments, err := listInto[ghComment](c, fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, number))
	if err != nil {
		return nil, err
	}
	out := []ghComment{}
	for _, cm := range comments {
		if cm.User != nil && slices.Contains(logins, cm.User.Login) {
			out = append(out, cm)
		}
	}
	return out, nil
}

func hasPrefixAny(comments []ghComment, prefix string) bool {
	for _, cm := range comments {
		if strings.HasPrefix(cm.Body, prefix) {
			return true
		}
	}
	return false
}
