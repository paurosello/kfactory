package controller

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/policy"
	"github.com/paurosello/kfactory/internal/writepath"
)

// Feature branches (contract section 7): a labelled issue with sub-issues is built one pull request
// per sub-issue into kfactory/issue-<parent>, which then gets one pull request of its own. The plan is
// the sub-issues and their dependencies on GitHub, read again on every pass. planFeature decides what
// may start, without I/O; readFeatures reads the plan and nextStep takes the steps.

var featureBranchRE = regexp.MustCompile(`^kfactory/issue-([1-9][0-9]*)$`)

func issueBranch(n int) string { return fmt.Sprintf("kfactory/issue-%d", n) }

// PlanSub is one sub-issue as planFeature sees it.
type PlanSub struct {
	Number int
	Repo   string // "" for the parent's repository
	Subs   int    // its own sub-issues
	Open   bool
	// Dropped: closed as not planned or as a duplicate. Any other closed sub-issue is done.
	Dropped bool
	Merged  bool // its pull request is merged into the feature branch, by the controller or a person
	Ready   bool // the gate passed, or there is none
	Person  bool // with a person: nothing here moves it on
	Working bool // it has an author Agent or an open pull request
	Blocked []PlanBlocker
}

// PlanBlocker is one issue a sub-issue is blocked by.
type PlanBlocker struct {
	Number int
	Repo   string // "" for the parent's repository
	Open   bool
}

// FeaturePlan is what planFeature answers.
type FeaturePlan struct {
	// Invalid is why a person has to change the plan before anything starts, "" for a good one.
	Invalid string
	// Remaining are the sub-issues still to do, Merged the ones whose pull request is merged.
	Remaining, Merged []int
	// Waits: sub-issue -> the issues it is blocked by that are not done yet.
	Waits map[int][]int
	// Start: the sub-issues whose author may start, given that their parent is ready.
	Start map[int]bool
}

func hashes(numbers []int) string {
	out := make([]string, len(numbers))
	for i, n := range numbers {
		out[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(out, ", ")
}

// planFeature evaluates the plan of one parent. A sub-issue is done when its pull request is merged into
// the feature branch or it was closed as completed, and leaves the plan when it was closed as not
// planned. parallel is how many may be in work at once: one counts from its author Agent until it
// is done or goes to a person. Free places go by issue number. Pure.
func planFeature(parent int, subs []PlanSub, parallel int) FeaturePlan {
	p := FeaturePlan{Waits: map[int][]int{}, Start: map[int]bool{}}
	byNumber := map[int]PlanSub{}
	for _, s := range subs {
		if s.Repo != "" {
			p.Invalid = fmt.Sprintf("the sub-issue %s#%d is in another repository", s.Repo, s.Number)
			continue // its number means nothing here
		}
		byNumber[s.Number] = s
	}
	done := func(s PlanSub) bool { return s.Merged || !s.Open && !s.Dropped }
	remaining := func(n int) bool {
		s, ok := byNumber[n]
		return ok && s.Open && !s.Merged
	}
	invalid := func(format string, args ...any) {
		if p.Invalid == "" {
			p.Invalid = fmt.Sprintf(format, args...)
		}
	}
	used := 0
	for _, n := range slices.Sorted(maps.Keys(byNumber)) {
		s := byNumber[n]
		if s.Merged {
			p.Merged = append(p.Merged, n)
		}
		if !remaining(n) {
			continue
		}
		p.Remaining = append(p.Remaining, n)
		if s.Working && !s.Person {
			used++
		}
		if s.Subs > 0 {
			invalid("the sub-issue #%d has sub-issues of its own", n)
		}
		for _, b := range s.Blocked {
			in, inPlan := byNumber[b.Number]
			switch {
			case b.Repo != "":
				invalid("the sub-issue #%d is blocked by %s#%d, which is in another repository", n, b.Repo, b.Number)
			case b.Number == parent:
				invalid("the sub-issue #%d is blocked by its own parent", n)
			case inPlan && in.Dropped && !in.Merged:
				invalid("#%d was closed without being done, and the sub-issue #%d is blocked by it", b.Number, n)
			case inPlan && !done(in), !inPlan && b.Open:
				p.Waits[n] = append(p.Waits[n], b.Number)
			}
		}
		slices.Sort(p.Waits[n])
	}
	if cycle := findCycle(p.Remaining, p.Waits); cycle != nil {
		invalid("sub-issues block each other: %s", hashes(cycle))
	}
	if p.Invalid != "" {
		return p
	}
	for _, n := range p.Remaining {
		s := byNumber[n]
		if used < parallel && s.Ready && !s.Person && !s.Working && len(p.Waits[n]) == 0 {
			p.Start[n] = true
			used++
		}
	}
	return p
}

// findCycle is one cycle among numbers along waits, starting at its lowest number, or nil.
func findCycle(numbers []int, waits map[int][]int) []int {
	const visiting, visited = 1, 2
	state := map[int]int{}
	var path, found []int
	var visit func(n int)
	visit = func(n int) {
		state[n] = visiting
		path = append(path, n)
		for _, b := range waits[n] {
			if found != nil || !slices.Contains(numbers, b) {
				continue
			}
			switch state[b] {
			case 0:
				visit(b)
			case visiting:
				found = slices.Clone(path[slices.Index(path, b):])
			}
		}
		path = path[:len(path)-1]
		state[n] = visited
	}
	for _, n := range numbers {
		if state[n] == 0 && found == nil {
			visit(n)
		}
	}
	if found == nil {
		return nil
	}
	low := slices.Index(found, slices.Min(found))
	return append(slices.Clone(found[low:]), found[:low]...)
}

// ParentView is a feature's parent as nextStep sees it.
type ParentView struct {
	Plan FeaturePlan
	// Merged is how many pull requests were merged into the feature branch, whatever became of
	// their issues since.
	Merged int
	// Marked: the parent carries the comment that says it is built from its sub-issues.
	Marked bool
	// BranchHead is the head of the feature branch, "" while it does not exist.
	BranchHead string
	// Ahead: the feature branch has commits the default branch lacks. Read once nothing remains.
	Ahead bool
	Subs  []int // every sub-issue of the plan that was not dropped, for the pull request's body
	Notes []SubNote
	// Final: the feature branch has its own pull request, so the plan is over.
	Final bool
	// Floor is the highest class merged into the feature branch.
	Floor string
	// Behind (default branch), read before the route of each head, and the conflict met there.
	Behind       bool
	ConflictBase string
}

// SubNote is a sub-issue that went to a person and is not yet named on the parent.
type SubNote struct {
	Number int
	Marker string
	URL    string
	Stops  []int // the sub-issues that wait for it
}

// SubView is a sub-issue's place in its feature, as nextStep sees it.
type SubView struct {
	Parent int
	Base   string // the feature branch
	// BranchHead is the feature branch's head, "" while it does not exist.
	BranchHead string
	Invalid    bool   // the plan needs a person
	Hold       string // why the parent is not ready for authors, "" when it is
	WaitsFor   []int
	MayStart   bool
	// Merged: its pull request is in the feature branch and the issue is still open.
	Merged bool
}

// into says whether the pull request goes into the feature branch. One a person pointed at another
// branch, or that was open before the issue became a sub-issue, is an ordinary pull request.
func (s *SubView) into(pr *PRView) bool { return s != nil && pr != nil && pr.Base == s.Base }

// notes are the annotations that tell the MCP server an Agent's place in a feature.
func (v View) notes(more map[string]any) map[string]any {
	out := maps.Clone(more)
	if out == nil {
		out = map[string]any{}
	}
	if v.Sub != nil && (v.PR == nil || v.Sub.into(v.PR)) {
		out[aBase] = v.Sub.Base
	}
	if v.Parent != nil {
		out[aFeature] = "true"
	}
	return out
}

// checkout is the commit a new gate or round 1 author Agent starts from, "" for the head of the
// default branch.
func (v View) checkout() string {
	if v.Sub == nil {
		return ""
	}
	return v.Sub.BranchHead
}

// final says whether the pull request is a feature branch's own.
func (v View) final() bool { return v.Parent != nil && v.Parent.Final && v.PR != nil }

// route is the head's route, nil without one. A feature's pull request is never of a lower class
// than what was merged into it. low and security-patch rank the same: there the router's word stays.
func (v View) route() *Route {
	route := parseRoute(v.Statuses[cRoute].Description)
	if route == nil || !v.final() || policy.Rank[v.Parent.Floor] <= policy.Rank[route.Class] {
		return route
	}
	return &Route{Class: v.Parent.Floor, RaisedFrom: route.Class}
}

// provisionalRoute is route, or for a head that goes to a person before it was routed the class it
// has at least.
func (v View) provisionalRoute() *Route {
	if route := v.route(); route != nil {
		return route
	}
	class := policy.Normal
	if v.final() && policy.Rank[v.Parent.Floor] > policy.Rank[class] {
		class = v.Parent.Floor
	}
	return &Route{Class: class}
}

// features is what a pass knows of the feature branches. Read-only while the workers run.
type features struct {
	parents map[int]*ParentView
	subs    map[int]*SubView
	skip    map[int]bool // parents that could not be read: they and their sub-issues wait
	joined  map[int]ghIssue
}

func (c *Controller) featuresOn(d *Def) bool { return c.cfg.FeaturesEnabled && d.Features != nil }

// parentOf is the number of an issue's parent in this repository, 0 without one.
func (c *Controller) parentOf(issue ghIssue) int {
	i := strings.LastIndex(issue.ParentURL, "/issues/")
	if i < 0 || c.otherRepo(issue.ParentURL[:i]) != "" {
		return 0
	}
	return atoiOr(issue.ParentURL[i+len("/issues/"):], 0)
}

// otherRepo is the owner/name in a repository's API URL, "" when it is the watched repository.
func (c *Controller) otherRepo(url string) string {
	_, repo, ok := strings.Cut(url, "/repos/")
	if !ok || strings.EqualFold(repo, c.cfg.Repo) {
		return ""
	}
	return repo
}

// readFeatures reads the plan of every labelled issue with sub-issues. It changes issues: the open
// sub-issues of a feature join it, and a parent that could not be read leaves it with its sub-issues,
// so that neither is taken for an ordinary issue. The second result is true when something failed.
func (c *Controller) readFeatures(issues map[int]ghIssue, byIssue map[int][]map[string]any, d *Def) (*features, bool) {
	f := &features{parents: map[int]*ParentView{}, subs: map[int]*SubView{}, skip: map[int]bool{}, joined: map[int]ghIssue{}}
	failed := false
	seen := map[int]bool{}
	var read func(n int)
	read = func(n int) {
		if seen[n] {
			return
		}
		seen[n] = true
		issue := issues[n]
		if p := c.parentOf(issue); p != 0 {
			if outer, ok := issues[p]; ok && outer.SubIssues.Total > 0 {
				// the outer issue first: this one may be part of its plan
				read(p)
				if f.skip[p] {
					f.skip[n] = true
				}
				if f.skip[p] || f.subs[n] != nil {
					return
				}
			}
		}
		if at := c.featureRetry[n].until; at > c.now() {
			c.schedule(at)
			f.skip[n] = true
			return
		}
		if err := guard(func() error { return c.readFeature(f, issue, byIssue, d) }); err != nil {
			failed = true
			f.skip[n] = true
			delay := min(5*time.Minute, max(time.Second, 2*c.featureRetry[n].delay))
			until := c.now() + delay.Seconds()
			c.featureRetry[n] = retryState{delay, until}
			c.schedule(until)
			c.logf(fmt.Sprintf("%s#%d: reading the sub-issues failed: %v; retry in %s", c.cfg.Repo, n, err, delay))
			return
		}
		delete(c.featureRetry, n)
	}
	for _, n := range slices.Sorted(maps.Keys(issues)) {
		if issues[n].SubIssues.Total > 0 {
			read(n)
		}
	}
	for n := range c.featureRetry {
		if _, ok := issues[n]; !ok {
			delete(c.featureRetry, n)
		}
	}
	for n, issue := range issues {
		if f.skip[n] || f.skip[c.parentOf(issue)] {
			delete(issues, n)
		}
	}
	for n, issue := range f.joined {
		issues[n] = issue
	}
	return f, failed
}

// hasAuthor says whether one of the Agents is an author.
func (c *Controller) hasAuthor(agents []map[string]any) bool {
	return slices.ContainsFunc(agents, func(a map[string]any) bool { w, _ := c.where(a); return w.Kind == "author" })
}

// featureHeading is the first line of the comment the controller leaves on a parent before it makes
// the feature branch. It is what tells such an issue from an ordinary one when nothing else does:
// with the setting off, the sub-issues unlinked or the Agents gone.
const featureHeading = "**kfactory: built from its sub-issues**"

// featureMarked says whether an issue carries that comment.
func (c *Controller) featureMarked(n int) (bool, error) {
	comments, err := listInto[ghComment](c, fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, n))
	if err != nil {
		return false, err
	}
	login := c.logins["author"]
	return slices.ContainsFunc(comments, func(cm ghComment) bool {
		return isApp(cm.User) && (login == "" || cm.User.Login == login) && strings.HasPrefix(cm.Body, featureHeading)
	}), nil
}

// mergedInto are the pull requests merged into a feature branch. The pull requests are asked, not the
// sub-issues: one that was unlinked or opened again since does not take its change out of the branch.
func (c *Controller) mergedInto(branch string) ([]ghPull, error) {
	pulls, err := listInto[ghPull](c, fmt.Sprintf("/repos/%s/pulls?state=closed&base=%s", c.cfg.Repo, branch))
	return slices.DeleteFunc(pulls, func(p ghPull) bool { return deref(p.MergedAt) == "" || p.Base.Ref != branch }), err
}

// rebased says why nothing recorded for an issue's branch can be trusted for its pull request, "" when it can.
// Statuses belong to a commit, reviews to a pull request: neither names the base it was made against.
// So every pull request the branch ever had must have gone into this base from start to end. GitHub
// keeps that, whatever became of the links, the labels, the Agents and the other branch. No time is
// compared: a review may start before a change of the base and end after it.
func (c *Controller) rebased(n int, pr *ghPull) (string, error) {
	pulls, err := c.pullsOf(n)
	if err != nil {
		return "", err
	}
	for _, p := range pulls {
		if p.Base.Ref != pr.Base.Ref {
			return fmt.Sprintf("#%d, from the same branch, went into %s and this one goes into %s", p.Number, p.Base.Ref, pr.Base.Ref), nil
		}
		events, err := listInto[ghEvent](c, fmt.Sprintf("/repos/%s/issues/%d/events", c.cfg.Repo, p.Number))
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(events, func(e ghEvent) bool {
			return e.Event == "base_ref_changed" || e.Event == "automatic_base_change_succeeded"
		}) {
			return fmt.Sprintf("the base branch of #%d was changed, now %s", p.Number, pr.Base.Ref), nil
		}
	}
	return "", nil
}

// featureParent is the parent the Agents of a sub-issue were made under, 0 for any other issue.
func (c *Controller) featureParent(agents []map[string]any) int {
	for _, a := range agents {
		_, _, notes := meta(a)
		if m := featureBranchRE.FindStringSubmatch(notes[aBase]); m != nil {
			return atoiOr(m[1], 0)
		}
	}
	return 0
}

// readFeature reads one labelled issue with sub-issues into f. It is a feature when a sub-issue is open or
// the feature branch was started or merged into. It is an ordinary issue, whatever its sub-issues, when
// all were closed before that, or when its own author or pull request was there first.
func (c *Controller) readFeature(f *features, issue ghIssue, byIssue map[int][]map[string]any, d *Def) error {
	n := issue.Number
	branch := issueBranch(n)
	items, err := listInto[ghIssue](c, fmt.Sprintf("/repos/%s/issues/%d/sub_issues", c.cfg.Repo, n))
	if err != nil {
		return err
	}
	pr, err := c.pullOf(n)
	if err != nil {
		return err
	}
	final := pr != nil && writepath.FeatureHead(pr.Body) != ""
	pulls := map[int]*ghPull{}
	landed, err := c.mergedInto(branch)
	if err != nil {
		return err
	}
	marked, err := c.featureMarked(n)
	if err != nil {
		return err
	}
	merged, open := len(landed), 0
	for _, s := range items {
		if c.otherRepo(s.RepositoryURL) != "" {
			open++ // makes the plan invalid, so it has to be looked at
			continue
		}
		p, err := c.pullOf(s.Number)
		if err != nil {
			return err
		}
		pulls[s.Number] = p
		if s.State != "closed" {
			open++
		}
	}
	if merged == 0 && !final && (pr != nil || c.hasAuthor(byIssue[n])) {
		return nil // built as an ordinary issue before the sub-issues came
	}
	if merged == 0 && !final && open == 0 && !marked {
		return nil
	}
	head, err := c.branchHead(branch)
	if err != nil {
		return err
	}

	view := &ParentView{BranchHead: head, Final: pr != nil, Merged: merged, Marked: marked}
	labels := labelNames(issue)
	gate := d.Stages.Gate != nil
	subs := make([]PlanSub, 0, len(items))
	noteURL, noteKey := map[int]string{}, map[int]string{}
	for _, s := range items {
		plan := PlanSub{Number: s.Number, Repo: c.otherRepo(s.RepositoryURL), Subs: s.SubIssues.Total, Open: s.State != "closed",
			Dropped: s.State == "closed" && (s.StateReason == "not_planned" || s.StateReason == "duplicate")}
		p := pulls[s.Number]
		if plan.Repo != "" {
			subs = append(subs, plan)
			continue
		}
		plan.Merged = p != nil && p.Base.Ref == branch && deref(p.MergedAt) != ""
		if !plan.Dropped || plan.Merged {
			view.Subs = append(view.Subs, s.Number)
		}
		if plan.Open && !plan.Merged && !view.Final {
			own := c.hasAuthor(byIssue[s.Number])
			plan.Working = own || p != nil && p.State == "open"
			plan.Ready = !gate || own || p != nil || slices.Contains(labelNames(s), d.Labels.Ready)
			if plan.Person, noteURL[s.Number], noteKey[s.Number], err = c.withPerson(s, p, d); err != nil {
				return err
			}
			if s.Dependencies.TotalBlockedBy > 0 {
				blockers, err := listInto[ghIssue](c, fmt.Sprintf("/repos/%s/issues/%d/dependencies/blocked_by", c.cfg.Repo, s.Number))
				if err != nil {
					return err
				}
				for _, b := range blockers {
					plan.Blocked = append(plan.Blocked, PlanBlocker{Number: b.Number, Repo: c.otherRepo(b.RepositoryURL), Open: b.State != "closed"})
				}
			}
		}
		subs = append(subs, plan)
	}
	view.Plan = planFeature(n, subs, d.Features.Parallel)
	hold := c.holdOf(issue, view, d)
	joined := map[int]*SubView{}
	for i, s := range items {
		plan := subs[i]
		if plan.Repo != "" || !plan.Open || view.Final && !plan.Merged {
			continue
		}
		if plan.Merged {
			// Closed after the merge and opened again by a person: theirs now.
			again, err := c.reopenedSince(s, parseISO(*pulls[s.Number].MergedAt))
			if err != nil {
				return err
			}
			if again {
				continue
			}
		}
		joined[s.Number] = &SubView{Parent: n, Base: branch, BranchHead: head, Invalid: view.Plan.Invalid != "", Hold: hold,
			WaitsFor: view.Plan.Waits[s.Number], MayStart: view.Plan.Start[s.Number], Merged: plan.Merged}
	}
	if !view.Final {
		if len(view.Plan.Remaining) == 0 && merged > 0 && head != "" {
			info, err := c.repoInfo()
			if err != nil {
				return err
			}
			cmp, err := c.compare(info.DefaultBranch, head)
			if err != nil {
				return err
			}
			if cmp.AheadBy == nil {
				return fmt.Errorf("GitHub compare did not say how far %s is ahead", branch)
			}
			view.Ahead = *cmp.AheadBy > 0
		}
		if !gate || slices.Contains(labels, d.Labels.Ready) {
			if view.Notes, err = c.missingNotes(n, subs, view.Plan, noteURL, noteKey); err != nil {
				return err
			}
		}
	}
	f.parents[n] = view // only now: an error above leaves nothing of this feature behind
	for _, s := range items {
		if sub := joined[s.Number]; sub != nil {
			f.subs[s.Number], f.joined[s.Number] = sub, s
		}
	}
	return nil
}

func labelNames(issue ghIssue) []string {
	out := make([]string, 0, len(issue.Labels))
	for _, l := range issue.Labels {
		out = append(out, l.Name)
	}
	return out
}

// holdOf is why no author of the feature may start, "" when they may.
func (c *Controller) holdOf(parent ghIssue, view *ParentView, d *Def) string {
	labels := labelNames(parent)
	switch {
	case slices.Contains(labels, d.Labels.NeedsHuman):
		return fmt.Sprintf("the parent #%d is with a person", parent.Number)
	case d.Stages.Gate != nil && !slices.Contains(labels, d.Labels.Ready):
		return fmt.Sprintf("the parent #%d is not ready yet", parent.Number)
	case view.BranchHead == "" || !view.Marked:
		return fmt.Sprintf("%s is not set up yet", issueBranch(parent.Number))
	}
	return ""
}

// withPerson says whether an open sub-issue waits for a person: its needsHuman label, a final decision on
// its open pull request, or its pull request closed unmerged. url is where to look, and key is the
// same for as long as it is the same hand-off.
func (c *Controller) withPerson(s ghIssue, pr *ghPull, d *Def) (yes bool, url, key string, err error) {
	where, url := s.Number, s.HTMLURL
	if pr != nil {
		where, url = pr.Number, pr.HTMLURL
	}
	// The newest hand-off comment, about any head or about this one, names the hand-off: it stays the
	// same when a person removes the label or closes the pull request.
	newest := func(about, otherwise string) (string, error) {
		own, err := c.ownComments(where)
		for _, cm := range own {
			if strings.HasPrefix(cm.Body, handoff) && strings.Contains(cm.Body, "<!-- kfactory:with-a-person "+about) {
				otherwise = strconv.FormatInt(cm.ID, 10)
			}
		}
		return otherwise, err
	}
	if slices.Contains(labelNames(s), d.Labels.NeedsHuman) {
		key, err = newest("", "label")
		return true, url, key, err
	}
	if pr == nil {
		return false, url, "", nil
	}
	if pr.State != "open" {
		key, err = newest("", fmt.Sprintf("closed-%d", pr.Number))
		return true, url, key, err
	}
	statuses, err := c.latestStatuses(pr.Head.SHA)
	if err != nil {
		return false, url, "", err
	}
	s2, ok := statuses[cDecision]
	if !ok {
		return false, url, "", nil
	}
	if _, _, pending := pendingDelivery(pr.Number, s2.Description); pending {
		return false, url, "", nil
	}
	key, err = newest("head-"+pr.Head.SHA, "head-"+pr.Head.SHA)
	return true, url, key, err
}

// missingNotes are the sub-issues with a person that the parent does not name yet.
func (c *Controller) missingNotes(parent int, subs []PlanSub, plan FeaturePlan, urls, keys map[int]string) ([]SubNote, error) {
	var notes []SubNote
	for _, s := range subs {
		if !s.Person {
			continue
		}
		note := SubNote{Number: s.Number, URL: urls[s.Number], Marker: fmt.Sprintf("<!-- kfactory:sub-issue %d %s -->", s.Number, keys[s.Number])}
		for _, n := range plan.Remaining {
			if slices.Contains(plan.Waits[n], s.Number) {
				note.Stops = append(note.Stops, n)
			}
		}
		notes = append(notes, note)
	}
	if len(notes) == 0 {
		return nil, nil
	}
	own, err := c.ownComments(parent)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(notes, func(n SubNote) bool {
		return slices.ContainsFunc(own, func(cm ghComment) bool {
			return strings.HasPrefix(cm.Body, subNoteHeading) && strings.HasSuffix(strings.TrimSpace(cm.Body), n.Marker)
		})
	}), nil
}

// subNoteHeading is the first line of the comment that names a sub-issue on its parent.
const subNoteHeading = "**kfactory: a sub-issue is with a person**"

// reopenedSince says whether an issue was opened again after a moment, seconds.
func (c *Controller) reopenedSince(issue ghIssue, at float64) (bool, error) {
	if issue.StateReason != "reopened" {
		return false, nil
	}
	events, err := listInto[ghEvent](c, fmt.Sprintf("/repos/%s/issues/%d/events", c.cfg.Repo, issue.Number))
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(events, func(e ghEvent) bool { return e.Event == "reopened" && parseISO(e.CreatedAt) > at }), nil
}

// featureFloor is the highest class among the routes of the pull requests merged into a feature branch. One
// without a readable route of the factory's own, such as a pull request a person merged before it
// was routed, counts as normal. So does a branch without any: its commits came some other way.
//
// A pull request merged there may itself be a feature's: seen holds the branches already looked at.
func (c *Controller) featureFloor(branch string, seen ...string) (string, error) {
	seen = append(seen, branch)
	pulls, err := c.mergedInto(branch)
	if err != nil {
		return "", err
	}
	floor := policy.Low
	if len(pulls) == 0 {
		floor = policy.Normal
	}
	for _, p := range pulls {
		class := policy.Normal
		statuses, err := c.latestStatuses(p.Head.SHA)
		if err != nil {
			return "", err
		}
		s := statuses[cRoute]
		ours := s.Creator.Login != "" && (s.Creator.Login == c.logins["reviewer"] || s.Creator.Login == c.logins["merger"])
		if route := parseRoute(s.Description); route != nil && ours && s.State == "success" {
			class = route.Class
		}
		if policy.Rank[class] > policy.Rank[floor] {
			floor = class
		}
		if inner := p.Head.Ref; featureBranchRE.MatchString(inner) && !slices.Contains(seen, inner) {
			below, err := c.mergedInto(inner)
			if err != nil {
				return "", err
			}
			if len(below) == 0 {
				continue
			}
			if class, err = c.featureFloor(inner, seen...); err != nil {
				return "", err
			}
			if policy.Rank[class] > policy.Rank[floor] {
				floor = class
			}
		}
	}
	return floor, nil
}

// branchHead is the head of a branch, "" when it does not exist.
func (c *Controller) branchHead(branch string) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := c.cachedInto(fmt.Sprintf("/repos/%s/git/ref/heads/%s", c.cfg.Repo, branch), &ref)
	if isNotFound(err) {
		return "", nil
	}
	if err == nil && ref.Object.SHA == "" {
		err = fmt.Errorf("GitHub gave no head for %s", branch)
	}
	return ref.Object.SHA, err
}

func (c *Controller) compare(base, head string) (compare, error) {
	var cmp compare
	err := c.github("GET", fmt.Sprintf("/repos/%s/compare/%s...%s", c.cfg.Repo, base, head), nil, "", &cmp)
	return cmp, err
}

// featureStep is the step of a feature's parent that has no pull request yet.
func featureStep(v View) Step {
	p, plan := v.Parent, v.Parent.Plan
	person := func(reason string) Step { return Step{Action: actionHandOff, Reason: reason} }
	branch := issueBranch(v.Issue.Number)
	switch {
	case len(p.Notes) > 0:
		return Step{Action: actionNoteSubs, Reason: "a sub-issue is with a person"}
	case p.BranchHead == "" && p.Merged > 0:
		return person(fmt.Sprintf("the branch %s is gone, with %d pull request(s) merged into it", branch, p.Merged))
	case (p.BranchHead == "" || !p.Marked) && len(plan.Remaining) > 0:
		return Step{Action: actionCreateBranch, Reason: "for its sub-issues"}
	case len(plan.Remaining) > 0:
		s := waitAt("author", "WaitingForSubIssues", "waiting for the sub-issues "+hashes(plan.Remaining))
		s.WaitsFor = plan.Remaining
		return s
	case p.Merged == 0:
		return person("every sub-issue is closed and none was merged into " + branch)
	case !p.Ahead:
		return person(branch + " has no commit the default branch lacks")
	}
	return Step{Action: actionOpenFinal, Reason: "every sub-issue is done"}
}

// subStep holds back the first author turn of a sub-issue. ok is true when it may start.
func subStep(v View) (Step, bool) {
	s := v.Sub
	wait := func(code, reason string) (Step, bool) { return waitAt("author", code, reason), false }
	switch {
	case s.Invalid:
		return wait("WaitingForParent", fmt.Sprintf("the sub-issues of #%d need a person", s.Parent))
	case s.Hold != "":
		return wait("WaitingForParent", s.Hold)
	case len(s.WaitsFor) > 0:
		step, _ := wait("WaitingForDependencies", "blocked by "+hashes(s.WaitsFor))
		step.WaitsFor = s.WaitsFor
		return step, false
	case !s.MayStart:
		return wait("WaitingForSlot", fmt.Sprintf("as many sub-issues of #%d are in work as the definition allows", s.Parent))
	}
	return Step{}, true
}

// startFeature prepares a feature: the comment that marks the parent, with no gate stage its criteria,
// and then the branch, so that a branch never exists without them.
func (c *Controller) startFeature(v View) error {
	n := v.Issue.Number
	if v.Definition.Stages.Gate == nil {
		if err := c.postCriteria(v); err != nil {
			return err
		}
	}
	if !v.Parent.Marked {
		if err := c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, n), map[string]any{
			"body": fmt.Sprintf("%s\n\nEach sub-issue gets a pull request into `%s`. When all are done, that branch gets one "+
				"into the default branch.\n", featureHeading, issueBranch(n))}, "", nil); err != nil {
			return err
		}
	}
	if v.Parent.BranchHead != "" {
		return nil
	}
	return c.createFeatureBranch(v)
}

// createFeatureBranch makes kfactory/issue-<n> at the default branch's head.
func (c *Controller) createFeatureBranch(v View) error {
	info, err := c.repoInfo()
	if err != nil {
		return err
	}
	var commit Commit
	if err := c.github("GET", fmt.Sprintf("/repos/%s/commits/%s", c.cfg.Repo, info.DefaultBranch), nil, "", &commit); err != nil {
		return err
	}
	branch := issueBranch(v.Issue.Number)
	status, answer, err := c.ghCall("POST", fmt.Sprintf("/repos/%s/git/refs", c.cfg.Repo),
		map[string]any{"ref": "refs/heads/" + branch, "sha": commit.SHA}, "")
	if err != nil {
		return err
	}
	if status >= 300 {
		// 422 is also the answer when it is there already: a lost answer, or a person made it
		if head, err := c.branchHead(branch); status != 422 || err != nil || head == "" {
			return fmt.Errorf("GitHub creating the branch %s: %d %s", branch, status, str(answer["message"]))
		}
		return nil
	}
	c.logf(fmt.Sprintf("%s#%d: branch %s created at %s", c.cfg.Repo, v.Issue.Number, branch, truncate(commit.SHA, 8)))
	return nil
}

// openFinal opens the feature branch's pull request. The marker names the branch's head: rounds count
// from there. Sub-issue titles stay out of the body, where a "fixes #1" would close something.
func (c *Controller) openFinal(v View) error {
	n := v.Issue.Number
	info, err := c.repoInfo()
	if err != nil {
		return err
	}
	head, err := c.branchHead(issueBranch(n))
	if err != nil {
		return err
	}
	if head == "" {
		return fmt.Errorf("the branch %s is gone", issueBranch(n))
	}
	lines := []string{fmt.Sprintf("Everything built for #%d, one pull request per sub-issue:", n), ""}
	for _, s := range v.Parent.Subs {
		lines = append(lines, fmt.Sprintf("- #%d", s))
	}
	lines = append(lines, "", writepath.FeatureHeadMarker(head), "", fmt.Sprintf("Closes #%d", n))
	var pr ghPull
	if err := c.github("POST", fmt.Sprintf("/repos/%s/pulls", c.cfg.Repo), map[string]any{"title": v.Issue.Title,
		"head": issueBranch(n), "base": info.DefaultBranch, "body": strings.Join(lines, "\n"), "draft": true}, "", &pr); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: pull request #%d opened for the feature branch at %s", c.cfg.Repo, n, pr.Number, truncate(head, 8)))
	return nil
}

// noteSubs names on the parent each sub-issue that went to a person, once.
func (c *Controller) noteSubs(v View) error {
	for _, note := range v.Parent.Notes {
		text := fmt.Sprintf("#%d is with a person: %s\n\n", note.Number, note.URL)
		if len(note.Stops) > 0 {
			text += fmt.Sprintf("What waits for it stops: %s. The other sub-issues go on.", hashes(note.Stops))
		} else {
			text += "No other sub-issue waits for it, so the others go on."
		}
		text += " Merge its pull request into the feature branch to finish it by hand, or close the issue as not planned to leave it out."
		if err := c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/comments", c.cfg.Repo, v.Issue.Number),
			map[string]any{"body": fmt.Sprintf("%s\n\n%s\n\n%s\n", subNoteHeading, text, note.Marker)}, "", nil); err != nil {
			return err
		}
	}
	return nil
}

// closeSub closes a sub-issue whose pull request is merged. GitHub's closing words only work in pull
// requests into the default branch.
func (c *Controller) closeSub(v View) error {
	if err := c.github("PATCH", fmt.Sprintf("/repos/%s/issues/%d", c.cfg.Repo, v.Issue.Number),
		map[string]any{"state": "closed", "state_reason": "completed"}, "", nil); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s#%d: closed, #%d is merged into %s", c.cfg.Repo, v.Issue.Number, v.PR.Number, v.PR.Base))
	return nil
}

// guardedMerge is mergerCall for the merge of a pull request. The base is read once more right before the
// merge itself: GitHub's sha guard covers the head only.
func (c *Controller) guardedMerge(pr *PRView, sub bool) func(method, path string, body any) (int, map[string]any, error) {
	return func(method, path string, body any) (int, map[string]any, error) {
		if method == "PUT" {
			if ok, err := c.stillCurrent(pr, sub); err != nil {
				return 0, nil, err
			} else if !ok {
				return 409, map[string]any{"message": "the pull request or its base branch changed"}, nil
			}
		}
		return c.mergerCall(method, path, body)
	}
}

// stillCurrent asks GitHub again, right before a merge, whether the pull request is as decided and, for a
// sub-issue's, not behind the feature branch: another one may have been merged since the view was read.
func (c *Controller) stillCurrent(pr *PRView, sub bool) (bool, error) {
	var now ghPull
	if err := c.github("GET", fmt.Sprintf("/repos/%s/pulls/%d", c.cfg.Repo, pr.Number), nil, "", &now); err != nil {
		return false, err
	}
	if now.State != "open" || now.Head.SHA != pr.Head || now.Base.Ref != pr.Base {
		return false, nil
	}
	if !sub {
		return true, nil
	}
	cmp, err := c.compare(pr.Base, pr.Head)
	return err == nil && cmp.BehindBy == 0, err
}
