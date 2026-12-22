package server

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/policy"
	wp "github.com/paurosello/kfactory/internal/writepath"
)

// The tools. Each returns its answer as an ordered object, or an error
// whose text is the tool's error message. The MCP layer (mcp.go) checks the arguments first.

func (s *Server) getIssue(h http.Header, _ toolArgs) (wp.Obj, error) {
	c, err := s.identify(h, "get_issue")
	if err != nil {
		return nil, err
	}
	issue, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/issues/%d", c.e.Issue), nil)
	if err != nil {
		return nil, err
	}
	comments, err := s.issueComments(c.token, c.e.Repo, c.e.Issue)
	if err != nil {
		return nil, err
	}
	family, err := s.family(c)
	if err != nil {
		return nil, err
	}
	s.log.info("get_issue sub=%s repo=%s issue=%d comments=%d", c.sub, c.e.Repo, c.e.Issue, len(comments))
	view, err := issueView(issue)
	if err != nil {
		return nil, err
	}
	view = append(view, wp.KV{K: "template_fields", V: templateFields(wp.Str(wp.Get(issue, "body")))},
		wp.KV{K: "comments_total", V: len(comments)})
	var spec, commit any
	if c.d.IssueSpec != "" {
		spec = c.d.IssueSpec
		if c.d.SourceSHA != "" {
			commit = c.d.SourceSHA
		}
	}
	view = append(view, wp.KV{K: "issue_spec", V: spec}, wp.KV{K: "issue_spec_commit", V: commit})
	view = append(view, family...)
	shown := []wp.Obj{}
	start := max(0, len(comments)-maxIssueComments)
	for _, cm := range comments[start:] {
		shown = append(shown, wp.Obj{{"author", wp.Get(wp.Get(cm, "user"), "login")}, {"created_at", wp.Get(cm, "created_at")},
			{"body", wp.Runes(wp.Str(wp.Get(cm, "body")), maxCommentBody)}})
	}
	return append(view, wp.KV{K: "comments", V: shown}), nil
}

// checkedAgainst is the last paragraph of a gate comment: the issue spec the gate had, by commit.
// "" without an issue spec.
func checkedAgainst(d *factoryDef) string {
	switch {
	case d.IssueSpec == "":
		return ""
	case d.SourceSHA == "":
		return "\n\nChecked against the issue spec."
	}
	return "\n\nChecked against the issue spec at " + wp.Runes(d.SourceSHA, 7) + "."
}

// identifyGate reads the Agents again first (at most once a second): gateUndecided must see what
// the controller wrote for this turn.
func (s *Server) identifyGate(h http.Header, tool string) (*caller, error) {
	if err := s.refresh(time.Second); err != nil {
		return nil, err
	}
	return s.identify(h, tool)
}

func (s *Server) ask(h http.Header, a toolArgs) (wp.Obj, error) {
	questions := a.strs["questions"]
	c, err := s.identifyGate(h, "ask")
	if err != nil {
		return nil, err
	}
	if err := checkText("the questions", questions, maxBody); err != nil {
		return nil, err
	}
	if err := s.gateUndecided(c, "ask"); err != nil {
		return nil, err
	}
	n, label := c.e.Issue, c.d.NeedsInfo
	comment, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/comments", n),
		wp.Obj{{"body", questionsHeading + "\n\n" + questions + checkedAgainst(c.d)}})
	if err != nil {
		return nil, err
	}
	if _, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/labels", n), wp.Obj{{"labels", []string{label}}}); err != nil {
		return nil, err
	}
	s.log.info("ask sub=%s repo=%s issue=%d comment=%s", c.sub, c.e.Repo, n, asText(wp.Get(comment, "id")))
	return wp.Obj{{"status", "asked"}, {"label", label}, {"url", wp.Get(comment, "html_url")}}, nil
}

func (s *Server) accept(h http.Header, a toolArgs) (wp.Obj, error) {
	summary, criteria := a.strs["summary"], a.strs["acceptance_criteria"]
	c, err := s.identifyGate(h, "accept")
	if err != nil {
		return nil, err
	}
	if err := checkText("the summary", summary, maxCommentBody); err != nil {
		return nil, err
	}
	if err := checkText("the acceptance criteria", criteria, maxBody-maxCommentBody); err != nil {
		return nil, err
	}
	if err := s.gateUndecided(c, "accept"); err != nil {
		return nil, err
	}
	n, label := c.e.Issue, c.d.Ready
	body := fmt.Sprintf("%s\n\n%s\n\n## Summary\n\n%s", criteriaHeading, strings.TrimSpace(criteria), strings.TrimSpace(summary)) +
		checkedAgainst(c.d)
	comment, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/comments", n), wp.Obj{{"body", body}})
	if err != nil {
		return nil, err
	}
	if _, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/labels", n), wp.Obj{{"labels", []string{label}}}); err != nil {
		return nil, err
	}
	s.log.info("accept sub=%s repo=%s issue=%d comment=%s", c.sub, c.e.Repo, n, asText(wp.Get(comment, "id")))
	return wp.Obj{{"status", "accepted"}, {"label", label}, {"url", wp.Get(comment, "html_url")}}, nil
}

// isApp says whether a GitHub user is an App (or another bot), not a person: the controller's rule.
func isApp(user any) bool {
	return wp.Get(user, "type") == "Bot" || strings.HasSuffix(wp.Str(wp.Get(user, "login")), "[bot]")
}

// gateDecision is the gate's newest decision comment (questions or acceptance criteria) by the
// author App's bot when no comment by a person is newer, or nil. The controller starts a gate
// turn for the issue, then for a person's comment newer than every comment of the author App or an
// edit of the issue, so a decision with no person's comment after it was made in this turn or an earlier one.
// Another bot's comment changes nothing. Without the author App's login, a decision comment by
// any App counts. In a turn for an edited issue (editedAt set) a decision made before that turn was
// queued does not count either: it was about the earlier text.
func (s *Server) gateDecision(comments []any, editedAt time.Time) any {
	var decision any
	for _, cm := range comments {
		if !editedAt.IsZero() {
			if made, err := time.Parse(time.RFC3339, wp.Str(wp.Get(cm, "created_at"))); err == nil && made.Before(editedAt) {
				continue
			}
		}
		user := wp.Get(cm, "user")
		if !isApp(user) {
			decision = nil
			continue
		}
		body := wp.Str(wp.Get(cm, "body"))
		gate := strings.HasPrefix(body, criteriaHeading) || strings.HasPrefix(body, questionsHeading)
		switch login := wp.Str(wp.Get(user, "login")); {
		case gate && (s.cfg.AuthorBotLogin == "" || login == s.cfg.AuthorBotLogin):
			decision = cm
		case login == s.cfg.AuthorBotLogin:
			decision = nil
		}
	}
	return decision
}

// gateUndecided refuses a second ask or accept in one gate turn. A decision whose label did not
// go out (the label call failed) gets its label now, as post_review recovers a missing status.
func (s *Server) gateUndecided(c *caller, tool string) error {
	n := c.e.Issue
	comments, err := s.issueComments(c.token, c.e.Repo, n)
	if err != nil {
		return err
	}
	decision := s.gateDecision(comments, c.e.EditedAt)
	if decision == nil {
		return nil
	}
	what, label := "acceptance criteria", c.d.Ready
	if strings.HasPrefix(wp.Str(wp.Get(decision, "body")), questionsHeading) {
		what, label = "questions", c.d.NeedsInfo
	}
	labels, err := s.pages(c.token, s.repoPath(c.e.Repo, "/issues/%d/labels", n), 1)
	if err != nil {
		return err
	}
	labelled := false
	for _, lb := range labels {
		labelled = labelled || wp.Get(lb, "name") == label
	}
	if !labelled {
		if _, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/labels", n), wp.Obj{{"labels", []string{label}}}); err != nil {
			return err
		}
		s.log.info("%s sub=%s repo=%s issue=%d recovered-label=%s", tool, c.sub, c.e.Repo, n, label)
	}
	s.log.info("refused sub=%s repo=%s issue=%d reason=gate-already-decided tool=%s comment=%s", c.sub, c.e.Repo, n, tool,
		asText(wp.Get(decision, "id")))
	return fmt.Errorf("nothing was posted: the gate's decision on this issue is already posted (its %s), "+
		"and only one ask or accept per turn is accepted; a new turn comes only after a person comments or edits the issue. Do "+
		"not call ask, accept or any other tool again: end your turn now with one line saying the %s are "+
		"posted.", what, what)
}

func (s *Server) submitHelp() string {
	gw, prefix := "$KFACTORY_GATEWAY", ""
	if s.cfg.GatewayURL != "" {
		gw, prefix = s.cfg.GatewayURL, "export KFACTORY_GATEWAY="+s.cfg.GatewayURL+"; "
	}
	return "Commit your work with git in your workspace (as many commits as you like), write the pull " +
		"request description in Markdown to /data/description.md, then run from the workspace:\n" +
		prefix + `wget -qO /data/submit.sh --header "Authorization: Bearer kagent-credential-injected" "` + gw +
		`/author/submit.sh" && sh /data/submit.sh "<title>" ` +
		"/data/description.md\n" +
		"The helper sends everything committed since your last accepted submit as one commit on the " +
		"branch, and prints the answer. On round 1 it opens the draft pull request. Symlinks, " +
		"submodules, file mode changes and workflow files (.github/workflows/) are refused. A 409 answer " +
		"names files someone else changed on the branch, and the helper writes each one's current " +
		"branch content to /data/conflicts/<path>: merge your change with it (keep the other change), " +
		"commit, and run the helper again. A file shown without content (binary or too large) cannot " +
		"be merged: leave it out of your change. Protected paths are accepted but send the change to a " +
		"person. When the helper says nothing changed, the branch already holds that content: that " +
		"does not answer the round."
}

func declineHelp() string {
	return "From round 2 on, when you have read get_feedback and conclude that nothing in the change should " +
		"change (for example you disagree with a reviewer's point), do not submit: call decline once, " +
		fmt.Sprintf("with the reason (at most %d characters). It is posted on the pull request, no ", maxDecline) +
		"further round is started, and a person decides. Do not call decline when you made a change."
}

// branchState is writepath.BranchState with a refusal turned into a plain error.
func (s *Server) branchState(token, repo string, issue int, base string) (map[string]any, int, error) {
	pr, next, err := wp.BranchState(s.writeGitHub(token), repo, branchOf(issue), base)
	var we *wp.WriteError
	if errors.As(err, &we) {
		return nil, 0, &runtimeError{we.Message}
	}
	return pr, next, err
}

func (s *Server) getTask(h http.Header, _ toolArgs) (wp.Obj, error) {
	c, err := s.identify(h, "get_task")
	if err != nil {
		return nil, err
	}
	n := c.e.Issue
	raw, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/issues/%d", n), nil)
	if err != nil {
		return nil, err
	}
	issue, err := issueView(raw)
	if err != nil {
		return nil, err
	}
	criteria, err := s.criteria(c.token, c.e.Repo, n)
	if err != nil {
		return nil, err
	}
	base, err := s.baseBranch(c)
	if err != nil {
		return nil, err
	}
	pr, next, err := s.branchState(c.token, c.e.Repo, n, base)
	if err != nil {
		return nil, err
	}
	rnd := next
	if c.e.Round != nil {
		rnd = *c.e.Round
	}
	var prView any
	prLog := "None"
	if pr != nil {
		head, err := wp.Path(pr, "head", "sha")
		if err != nil {
			return nil, err
		}
		number, err := wp.Index(pr, "number")
		if err != nil {
			return nil, err
		}
		prLog = asText(number)
		prView = wp.Obj{{"number", number}, {"url", pr["html_url"]}, {"draft", pr["draft"]}, {"head", head}}
	}
	family, err := s.family(c)
	if err != nil {
		return nil, err
	}
	submit := s.submitHelp()
	if c.e.Resolution != nil {
		submit = "Use resolve_base with the merged text for each base_conflicts file from get_feedback, or decline if unsafe. Do not use submit.sh."
	}
	s.log.info("get_task sub=%s repo=%s issue=%d round=%d pr=%s", c.sub, c.e.Repo, n, rnd, prLog)
	return append(wp.Obj{
		{"issue", issue},
		{"acceptance_criteria", criteria},
		{"branch", branchOf(n)},
		{"base_branch", base},
		{"round", rnd},
		{"pull_request", prView},
		{"protected_paths", append([]string{}, c.d.ProtectedPaths...)},
		{"how_to_submit", submit},
		{"how_to_decline", declineHelp()},
	}, family...), nil
}

func (s *Server) getFeedback(h http.Header, _ toolArgs) (wp.Obj, error) {
	if err := s.refresh(time.Second); err != nil {
		return nil, err
	}
	c, err := s.identify(h, "get_feedback")
	if err != nil {
		return nil, err
	}
	base, err := s.baseBranch(c)
	if err != nil {
		return nil, err
	}
	pr, _, err := s.branchState(c.token, c.e.Repo, c.e.Issue, base)
	if err != nil {
		return nil, err
	}
	if pr == nil {
		s.log.info("get_feedback sub=%s repo=%s issue=%d pr=none", c.sub, c.e.Repo, c.e.Issue)
		return wp.Obj{{"pull_request", nil}, {"head", nil}, {"failed_checks", []any{}}, {"reviews", []any{}}}, nil
	}
	headV, err := wp.Path(pr, "head", "sha")
	if err != nil {
		return nil, err
	}
	numberV, err := wp.Index(pr, "number")
	if err != nil {
		return nil, err
	}
	head, number := asText(headV), asText(numberV)
	failed := []wp.Obj{}
	combined, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/commits/%s/status", head), nil)
	if err != nil {
		return nil, err
	}
	for _, st := range wp.List(wp.Get(combined, "statuses")) {
		state := wp.Get(st, "state")
		if (state == "failure" || state == "error") && !strings.HasPrefix(wp.Str(wp.Get(st, "context")), "kfactory/") {
			failed = append(failed, wp.Obj{{"name", wp.Get(st, "context")},
				{"summary", wp.Runes(wp.Str(wp.Get(st, "description")), maxCheckSummary)}, {"log_tail", ""},
				{"url", wp.Get(st, "target_url")}})
		}
	}
	runs, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/commits/%s/check-runs?per_page=100", head), nil)
	if err != nil {
		return nil, err
	}
	for _, r := range wp.List(wp.Get(runs, "check_runs")) {
		switch wp.Get(r, "conclusion") {
		case "failure", "timed_out", "cancelled", "action_required":
			out := wp.Get(r, "output")
			var parts []string
			for _, x := range []any{wp.Get(out, "title"), wp.Get(out, "summary")} {
				if wp.Truthy(x) {
					parts = append(parts, asText(x))
				}
			}
			summary, text := strings.Join(parts, "\n"), wp.Str(wp.Get(out, "text"))
			// A GitHub Actions job leaves its check run's output empty: its failed steps and its log say why.
			if summary == "" && text == "" && wp.Get(wp.Get(r, "app"), "slug") == "github-actions" {
				summary, text = s.actionsFailure(c, asText(wp.Get(r, "id")))
			}
			failed = append(failed, wp.Obj{{"name", wp.Get(r, "name")},
				{"summary", wp.Runes(summary, maxCheckSummary)},
				{"log_tail", wp.LastRunes(text, maxLogTail)}, {"url", wp.Get(r, "html_url")}})
		}
	}
	reviews := []wp.Obj{}
	marker := reviewMarker(c.d.Review)
	num := 0
	fmt.Sscan(number, &num)
	bot, err := s.botReviews(c.token, c.e.Repo, num, c.d.Review)
	if err != nil {
		return nil, err
	}
	for _, r := range bot {
		if wp.Get(r, "commit_id") != head {
			continue
		}
		m := marker.FindStringSubmatch(wp.Str(wp.Get(r, "body")))
		id, err := wp.Index(r, "id")
		if err != nil {
			return nil, err
		}
		comments, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/pulls/%d/reviews/%s/comments?per_page=100", num, asText(id)), nil)
		if err != nil {
			return nil, err
		}
		shown := []wp.Obj{}
		for i, cm := range wp.List(comments) {
			if i == maxComments {
				break
			}
			shown = append(shown, wp.Obj{{"path", wp.Get(cm, "path")}, {"line", wp.Get(cm, "line")},
				{"body", wp.Runes(wp.Str(wp.Get(cm, "body")), maxCommentBody)}})
		}
		reviews = append(reviews, wp.Obj{{"profile", m[1]}, {"verdict", m[2]},
			{"body", wp.Runes(wp.Str(wp.Get(r, "body")), maxBody)}, {"comments", shown}})
	}
	s.log.info("get_feedback sub=%s repo=%s issue=%d pr=%s head=%s failed=%d reviews=%d", c.sub, c.e.Repo, c.e.Issue, number, head,
		len(failed), len(reviews))
	out := wp.Obj{{"pull_request", wp.Obj{{"number", numberV}, {"url", pr["html_url"]}}}, {"head", headV},
		{"failed_checks", failed}, {"reviews", reviews}}
	if c.e.Resolution != nil {
		merge := *c.e.Resolution
		merge.BaseBranch = base
		files, err := merge.Resolve(s.writeGitHub(c.token), s.writeLimits, nil)
		if err != nil {
			return nil, err
		}
		out.Set("base_conflicts", files)
	}
	return out, nil
}

func (s *Server) resolveBase(h http.Header, a toolArgs) (wp.Obj, error) {
	if err := s.refresh(0); err != nil {
		return nil, err
	}
	c, err := s.identify(h, "resolve_base")
	if err != nil {
		return nil, err
	}
	if c.e.Resolution == nil {
		return nil, errors.New("resolve_base requires a conflict resolution turn")
	}
	merge := *c.e.Resolution
	if merge.BaseBranch, err = s.baseBranch(c); err != nil {
		return nil, err
	}
	return merge.Resolve(s.writeGitHub(c.token), s.writeLimits, a.resolutions)
}

var (
	jobIDRE    = regexp.MustCompile(`^[0-9]+$`)
	logStampRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z ?`)
)

// actionsFailure is why a GitHub Actions job failed, for a check run with an empty output (the
// check run's id is the job's id): the names of its failed steps, and the end of its log up to
// its last error. Reading them needs the author App's Actions read; a refusal or a failure gives
// what could be read, never an error, so get_feedback still answers.
func (s *Server) actionsFailure(c *caller, id string) (string, string) {
	if !jobIDRE.MatchString(id) {
		return "", ""
	}
	summary, tail := "", ""
	status, job, err := s.github(c.token, "GET", s.repoPath(c.e.Repo, "/actions/jobs/%s", id), nil)
	if err != nil || status >= 400 {
		s.log.warning("get_feedback sub=%s repo=%s job=%s steps-unavailable status=%d", c.sub, c.e.Repo, id, status)
	} else {
		var steps []string
		for _, st := range wp.List(wp.Get(job, "steps")) {
			if wp.Get(st, "conclusion") == "failure" {
				steps = append(steps, wp.Str(wp.Get(st, "name")))
			}
		}
		if len(steps) > 0 {
			summary = "failed step: " + strings.Join(steps, ", ")
		}
	}
	status, data, err := s.github(c.token, "GET", s.repoPath(c.e.Repo, "/actions/jobs/%s/logs", id), nil)
	if text, isText := data.(string); err == nil && status < 400 && isText {
		tail = logTail(text)
	} else {
		s.log.warning("get_feedback sub=%s repo=%s job=%s log-unavailable status=%d", c.sub, c.e.Repo, id, status)
	}
	return summary, tail
}

// logTail is a job log up to and including its last line with ##[error] (the whole log when
// there is none), without the timestamps GitHub puts before each line, and its last maxLogTail
// characters.
func logTail(text string) string {
	lines := splitLines(strings.TrimPrefix(text, "\ufeff"))
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "##[error]") {
			lines = lines[:i+1]
			break
		}
	}
	for i, l := range lines {
		lines[i] = logStampRE.ReplaceAllString(l, "")
	}
	return wp.LastRunes(strings.Join(lines, "\n"), maxLogTail)
}

func declineMarker(rnd int) string {
	return fmt.Sprintf("**kfactory author: no change in round %d**", rnd)
}

func (s *Server) decline(h http.Header, a toolArgs) (wp.Obj, error) {
	reason := a.strs["reason"]
	// The round must be the one the controller wrote for this turn: list again (at most once a second).
	if err := s.refresh(time.Second); err != nil {
		return nil, err
	}
	c, err := s.identify(h, "decline")
	if err != nil {
		return nil, err
	}
	if c.e.Round == nil || *c.e.Round < 2 {
		return nil, errors.New("nothing was posted: decline is for round 2 and later; in round 1 there is " +
			"nothing to decline. Build the change and submit it.")
	}
	rnd := *c.e.Round
	if err := checkText("the reason", reason, maxDecline); err != nil {
		return nil, err
	}
	base, err := s.baseBranch(c)
	if err != nil {
		return nil, err
	}
	pr, _, err := s.branchState(c.token, c.e.Repo, c.e.Issue, base)
	if err != nil {
		return nil, err
	}
	if pr == nil {
		return nil, errors.New("nothing was posted: there is no open pull request for this issue to decline on")
	}
	numberV, err := wp.Index(pr, "number")
	if err != nil {
		return nil, err
	}
	num := 0
	fmt.Sscan(asText(numberV), &num)
	marker := declineMarker(rnd)
	comments, err := s.issueComments(c.token, c.e.Repo, num)
	if err != nil {
		return nil, err
	}
	for _, cm := range comments {
		// Without the author App's login, any comment with this round's marker counts, so a second
		// decline is still refused.
		mine := s.cfg.AuthorBotLogin == "" || wp.Get(wp.Get(cm, "user"), "login") == s.cfg.AuthorBotLogin
		first, _, _ := strings.Cut(wp.Str(wp.Get(cm, "body")), "\n")
		if mine && strings.TrimSpace(first) == marker {
			s.log.info("refused sub=%s repo=%s issue=%d pr=%d reason=already-declined round=%d", c.sub, c.e.Repo, c.e.Issue, num, rnd)
			return nil, fmt.Errorf("nothing was posted: round %d is already declined on the pull request. Do "+
				"not call decline again; reply with one line saying the round was declined.", rnd)
		}
	}
	comment, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/issues/%d/comments", num),
		wp.Obj{{"body", marker + "\n\n" + strings.TrimSpace(reason)}})
	if err != nil {
		return nil, err
	}
	s.log.info("decline sub=%s repo=%s issue=%d pr=%d round=%d comment=%s", c.sub, c.e.Repo, c.e.Issue, num, rnd, asText(wp.Get(comment, "id")))
	return wp.Obj{{"status", "declined"}, {"round", rnd}, {"pull_request", numberV}, {"url", wp.Get(comment, "html_url")}}, nil
}

var statusMap = map[string]string{"added": "added", "copied": "added", "removed": "removed", "renamed": "renamed",
	"modified": "modified", "changed": "modified", "unchanged": "modified"}

func policyFiles(files []any) ([]policy.File, error) {
	out := []policy.File{}
	for _, f := range files {
		name, err := wp.Index(f, "filename")
		if err != nil {
			return nil, err
		}
		status, known := statusMap[wp.Str(wp.Get(f, "status"))]
		if !known {
			status = "modified"
		}
		num := func(k string) int {
			n, _ := wp.Int(wp.Get(f, k))
			return int(n)
		}
		item := policy.File{Path: asText(name), Status: status, Additions: num("additions"), Deletions: num("deletions"),
			Patch: wp.Str(wp.Get(f, "patch"))}
		if status == "renamed" && wp.Truthy(wp.Get(f, "previous_filename")) {
			item.PreviousPath = asText(wp.Get(f, "previous_filename"))
		}
		out = append(out, item)
	}
	return out, nil
}

// Compute the same evidence limit when reading and recording a route.
// Missing, binary or truncated patches must never yield an automatic class.
func routerEvidence(p *policy.Policy, files []any) (policy.Classification, []string, bool, error) {
	pf, err := policyFiles(files)
	if err != nil {
		return policy.Classification{}, nil, false, err
	}
	floor, err := policy.RouterFloor(p, pf)
	if err != nil {
		return floor, nil, false, err
	}
	remaining := 64 << 10
	patches := make([]string, len(files))
	complete := true
	for i, raw := range files {
		patch := wp.Str(wp.Get(raw, "patch"))
		if len(patch) > remaining || !hunkRE.MatchString(patch) {
			complete = false
			continue
		}
		remaining -= len(patch)
		patches[i] = patch
		adds, dels := 0, 0
		for line := range strings.SplitSeq(patch, "\n") {
			if strings.HasPrefix(line, "+") {
				adds++
			}
			if strings.HasPrefix(line, "-") {
				dels++
			}
		}
		if adds+dels == 0 || adds != pf[i].Additions || dels != pf[i].Deletions {
			complete = false
		}
	}
	if !complete && policy.Rank[floor.Floor] < policy.Rank[policy.Normal] {
		floor.Floor = policy.Normal
		floor.SecurityPatchCandidate = false
		floor.Reasons = append(floor.Reasons, "incomplete patch evidence requires human review")
	}
	return floor, patches, complete, nil
}

func securityPatchRoute(statuses []any) bool {
	st := finalStatus(statuses, ctxRoute)
	if wp.Get(st, "state") != "success" {
		return false
	}
	desc := wp.Str(wp.Get(st, "description"))
	fields := strings.Fields(desc)
	return len(fields) > 0 && fields[0] == "class="+policy.SecurityPatch
}

func (s *Server) getPR(h http.Header, _ toolArgs) (wp.Obj, error) {
	c, err := s.identify(h, "get_pr")
	if err != nil {
		return nil, err
	}
	role, kind, number := c.e.Role, c.e.Kind, c.e.PR
	pr, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/pulls/%d", number), nil)
	if err != nil {
		return nil, err
	}
	files, err := s.prFiles(c.token, c.e.Repo, number)
	if err != nil {
		return nil, err
	}
	var issue, criteria any
	issueError := ""
	err = func() error {
		raw, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/issues/%d", c.e.Issue), nil)
		if err != nil {
			return err
		}
		v, err := issueView(raw)
		if err != nil {
			return err
		}
		issue = v
		criteria, err = s.criteria(c.token, c.e.Repo, c.e.Issue)
		return err
	}()
	if err != nil {
		var re *runtimeError
		if !errors.As(err, &re) {
			return nil, err
		}
		issueError = wp.Runes(err.Error(), 300)
	}
	family, err := s.family(c)
	if err != nil {
		return nil, err
	}
	reviews := []any{}
	if kind != "router" {
		if reviews, err = s.botReviews(c.token, c.e.Repo, number, []string{role}); err != nil {
			return nil, err
		}
	}
	scope := fullScope()
	if len(reviews) > 0 {
		if scope, err = s.scope(c.token, c.e, reviews); err != nil {
			return nil, err
		}
	}
	ids := map[string]bool{}
	for _, r := range reviews {
		id, err := wp.Index(r, "id")
		if err != nil {
			return nil, err
		}
		ids[asText(id)] = true
	}
	previous, err := s.previousComments(c.token, c.e.Repo, number, ids)
	if err != nil {
		return nil, err
	}
	var floor any
	var patches []string
	if kind == "router" {
		cls, evidence, complete, err := routerEvidence(c.d.Policy, files)
		if err != nil {
			return nil, err
		}
		patches = evidence
		reasons := cls.Reasons
		if reasons == nil {
			reasons = []string{}
		}
		floor = wp.Obj{{"floor", cls.Floor}, {"reasons", reasons},
			{"security_patch_candidate", cls.SecurityPatchCandidate},
			{"patches_complete", complete}, {"bugfix_needs_test", c.d.Policy.Low.BugfixNeedsTest}}
	}
	headV, err := wp.Path(pr, "head", "sha")
	if err != nil {
		return nil, err
	}
	scopeKind, _ := scope.Get("kind")
	s.log.info("get_pr sub=%s repo=%s role=%s number=%d head=%s scope=%s", c.sub, c.e.Repo, role, number, asText(headV), asText(scopeKind))
	title, err := wp.Index(pr, "title")
	if err != nil {
		return nil, err
	}
	author, err := wp.Path(pr, "user", "login")
	if err != nil {
		return nil, err
	}
	state, err := wp.Index(pr, "state")
	if err != nil {
		return nil, err
	}
	baseRef, err := wp.Path(pr, "base", "ref")
	if err != nil {
		return nil, err
	}
	var mergeBase any
	if c.e.MergeBase != "" {
		mergeBase = c.e.MergeBase
	}
	var lastReviewed any
	if len(reviews) > 0 {
		if lastReviewed, err = wp.Index(reviews[len(reviews)-1], "commit_id"); err != nil {
			return nil, err
		}
	}
	changed := []wp.Obj{}
	for i, f := range files {
		item := wp.Obj{}
		for _, k := range []string{"filename", "status", "additions", "deletions"} {
			v, err := wp.Index(f, k)
			if err != nil {
				return nil, err
			}
			name := k
			if k == "filename" {
				name = "path"
			}
			item = append(item, wp.KV{K: name, V: v})
		}
		item = append(item, wp.KV{K: "commentable_lines", V: ranges(rightSideLines(wp.Str(wp.Get(f, "patch"))))})
		if kind == "router" {
			item = append(item, wp.KV{K: "patch", V: patches[i]})
			if prev := wp.Get(f, "previous_filename"); wp.Truthy(prev) {
				item = append(item, wp.KV{K: "previous_path", V: prev})
			}
		}
		changed = append(changed, item)
	}
	out := wp.Obj{
		{"profile", role},
		{"title", title},
		{"description", wp.Str(wp.Get(pr, "body"))},
		{"author", author},
		{"state", state},
		{"base_branch", baseRef},
		{"head", headV},
		{"merge_base", mergeBase},
		{"issue", issue},
		{"acceptance_criteria", criteria},
		{"last_reviewed_commit", lastReviewed},
		{"review_scope", scope},
		{"previous_comments", previous},
		{"changed_files", changed},
	}
	out = append(out, family...)
	if issueError != "" {
		out = append(out, wp.KV{K: "issue_error", V: issueError})
	}
	if kind == "router" {
		out = append(out, wp.KV{K: "policy_floor", V: floor})
	} else if c.d.Security[role] {
		sts, err := s.statuses(c.token, c.e.Repo, c.e.Head)
		if err != nil {
			return nil, err
		}
		out = append(out, wp.KV{K: "security_patch", V: securityPatchRoute(sts)})
	}
	return out, nil
}

func (s *Server) setRoute(h http.Header, a toolArgs) (wp.Obj, error) {
	routeClass, reasons := a.strs["route_class"], a.strs["reasons"]
	c, err := s.identify(h, "set_route")
	if err != nil {
		return nil, err
	}
	head := c.e.Head
	if !slices.Contains(policy.Classes, routeClass) {
		return nil, fmt.Errorf("route_class must be one of %s", strings.Join(policy.Classes, ", "))
	}
	if err := checkText("the reasons", reasons, maxReasons); err != nil {
		return nil, err
	}
	if err := s.checkHead(c.token, c.e); err != nil {
		var stale *staleError
		if errors.As(err, &stale) {
			s.log.info("refused sub=%s repo=%s number=%d reason=head-moved pinned=%s", c.sub, c.e.Repo, c.e.PR, wp.Runes(head, 8))
			return nil, fmt.Errorf("nothing was set: %s. Do not call set_route again; reply with one line saying "+
				"the pull request moved on.", stale.msg)
		}
		return nil, err
	}
	sts, err := s.statuses(c.token, c.e.Repo, head)
	if err != nil {
		return nil, err
	}
	if existing := finalStatus(sts, ctxRoute); existing != nil {
		s.log.info("refused sub=%s repo=%s number=%d reason=route-already-set head=%s", c.sub, c.e.Repo, c.e.PR, head)
		return nil, fmt.Errorf("nothing was set: the route of commit %s is already '%s', and only one route per head is accepted. "+
			"Do not call set_route again.", wp.Runes(head, 8), asText(wp.Get(existing, "description")))
	}
	files, err := s.prFiles(c.token, c.e.Repo, c.e.PR)
	if err != nil {
		return nil, err
	}
	floor, _, _, err := routerEvidence(c.d.Policy, files)
	if err != nil {
		return nil, err
	}
	// Never fall back to an automatically mergeable low route for a change
	// the router identified as a dependency update.
	if routeClass == policy.SecurityPatch && floor.Floor == policy.Low && !floor.SecurityPatchCandidate {
		return nil, fmt.Errorf("nothing was set: this change is ineligible for security-patch. Route the dependency change as sensitive")
	}
	result, err := policy.AcceptRoute(floor, routeClass)
	if err != nil {
		return nil, err
	}
	description := "class=" + result.Class
	if err := s.setStatus(c.token, c.e.Repo, head, ctxRoute, "success", description); err != nil {
		return nil, err
	}
	s.log.info("set_route sub=%s repo=%s number=%d head=%s proposed=%s accepted=%t recorded=%q floor=%s reasons=%q", c.sub, c.e.Repo,
		c.e.PR, head, routeClass, result.Accepted, description, floor.Floor, wp.Runes(reasons, 300))
	floorReasons := floor.Reasons
	if floorReasons == nil {
		floorReasons = []string{}
	}
	return wp.Obj{{"accepted", result.Accepted}, {"class", result.Class}, {"reason", result.Reason},
		{"floor", floor.Floor}, {"floor_reasons", floorReasons}, {"status", description}}, nil
}

func (s *Server) postReview(h http.Header, a toolArgs) (wp.Obj, error) {
	body, verdict, comments := a.strs["body"], a.strs["verdict"], a.comments
	if comments == nil {
		comments = []reviewComment{}
	}
	c, err := s.identify(h, "post_review")
	if err != nil {
		return nil, err
	}
	profile, number, head := c.e.Role, c.e.PR, c.e.Head
	context := "kfactory/" + profile
	// Checked before any GitHub call: a role outside the review stage must not write a marker or a
	// status context, which could be one the factory sets itself.
	inStage := false
	for _, r := range c.d.Review {
		inStage = inStage || r == profile
	}
	if !inStage {
		s.log.info("refused sub=%s repo=%s number=%d reason=not-in-review-stage role=%s", c.sub, c.e.Repo, number, profile)
		return nil, fmt.Errorf("nothing was posted: %s is not a reviewer of the factory's current review "+
			"stage. Do not call post_review again; reply with one line saying so.", profile)
	}
	marker := reviewMarker([]string{profile})
	if verdict != "pass" && verdict != "changes" {
		return nil, errors.New(`verdict must be "pass" or "changes"`)
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("the review body is empty")
	}
	if n := len([]rune(body)); n > maxBody {
		return nil, fmt.Errorf("the review body is %d characters; the limit is %d", n, maxBody)
	}
	if len(comments) > maxComments {
		return nil, fmt.Errorf("%d comments; the limit is %d per review", len(comments), maxComments)
	}
	if err := s.checkHead(c.token, c.e); err != nil {
		var stale *staleError
		if errors.As(err, &stale) {
			s.log.info("refused sub=%s repo=%s number=%d reason=head-moved pinned=%s", c.sub, c.e.Repo, number, wp.Runes(head, 8))
			return nil, fmt.Errorf("nothing was posted: %s. Do not call post_review again; reply with one line "+
				"saying the pull request moved on before the review was posted.", stale.msg)
		}
		return nil, err
	}
	sts, err := s.statuses(c.token, c.e.Repo, head)
	if err != nil {
		return nil, err
	}
	header := fmt.Sprintf("**kfactory %s review: %s**", profile, verdict)
	verified := ""
	if a.patch != nil {
		if !c.d.Security[profile] || verdict != "pass" || len(comments) != 0 || !securityPatchRoute(sts) {
			return nil, errors.New("verified_patch requires a security reviewer passing a security-patch head without findings")
		}
		verified = "\n" + a.patch.ReviewLine()
	}
	status := finalStatus(sts, context)
	bot, err := s.botReviews(c.token, c.e.Repo, number, []string{profile})
	if err != nil {
		return nil, err
	}
	var mine []any
	for _, r := range bot {
		if wp.Get(r, "commit_id") == head {
			mine = append(mine, r)
		}
	}
	if len(mine) > 0 || status != nil {
		if len(mine) > 0 && status == nil {
			// The review went out but its status did not: record the verdict that review carries.
			prior := marker.FindStringSubmatch(wp.Str(wp.Get(mine[len(mine)-1], "body")))[2]
			state := "failure"
			if prior == "pass" {
				state = "success"
			}
			if err := s.setStatus(c.token, c.e.Repo, head, context, state, prior); err != nil {
				return nil, err
			}
			s.log.info("post_review sub=%s repo=%s number=%d recovered-status=%s head=%s", c.sub, c.e.Repo, number, prior, head)
		}
		s.log.info("refused sub=%s repo=%s number=%d reason=already-reviewed profile=%s head=%s", c.sub, c.e.Repo, number, profile, head)
		return nil, fmt.Errorf("nothing was posted: your %s review of commit %s is already on the "+
			"pull request, and only one per head and profile is accepted. Do not call "+
			"post_review again; reply with one line saying the review is posted.", profile, wp.Runes(head, 8))
	}
	files, err := s.prFiles(c.token, c.e.Repo, number)
	if err != nil {
		return nil, err
	}
	valid := map[string]map[int64]bool{}
	var order []string
	for _, f := range files {
		name, err := wp.Index(f, "filename")
		if err != nil {
			return nil, err
		}
		n := asText(name)
		if _, seen := valid[n]; !seen {
			order = append(order, n)
		}
		valid[n] = rightSideLines(wp.Str(wp.Get(f, "patch")))
	}
	var problems []string
	for i, cm := range comments {
		lines, known := valid[cm.Path]
		fits := cm.LineText == fmt.Sprint(cm.Line)
		switch {
		case strings.TrimSpace(cm.Body) == "" || len([]rune(cm.Body)) > maxCommentBody:
			problems = append(problems, fmt.Sprintf("comment %d: body is empty or longer than %d characters", i+1, maxCommentBody))
		case !known:
			problems = append(problems, fmt.Sprintf("comment %d: %s is not a file this pull request changes (%s)", i+1, cm.Path,
				strings.Join(order, ", ")))
		case !fits || !lines[cm.Line]:
			problems = append(problems, fmt.Sprintf("comment %d: %s line %s is not in the diff; lines that can take a "+
				"comment: %s", i+1, cm.Path, cm.LineText, ranges(lines)))
		}
	}
	if len(problems) > 0 {
		return nil, errors.New("nothing was posted. Fix these and call post_review again: " + strings.Join(problems, "; "))
	}
	all := body + verified
	bodies := make([]string, len(comments))
	for i, cm := range comments {
		bodies[i] = cm.Body
	}
	all += "\n" + strings.Join(bodies, "\n")
	if leaked := wp.Forbidden(all, forbidden); len(leaked) > 0 {
		return nil, errors.New("nothing was posted: the review mentions details of the review environment (" +
			strings.Join(leaked, ", ") + "). Write only about the code, then call post_review again.")
	}
	payloadComments := []wp.Obj{}
	for _, cm := range comments {
		payloadComments = append(payloadComments, wp.Obj{{"path", cm.Path}, {"line", cm.Line}, {"side", "RIGHT"}, {"body", cm.Body}})
	}
	payload := wp.Obj{
		{"commit_id", head},
		{"body", header + verified + "\n\n" + body},
		{"event", "COMMENT"}, // without an event GitHub keeps the review pending
		{"comments", payloadComments},
	}
	review, err := s.call(c.token, "POST", s.repoPath(c.e.Repo, "/pulls/%d/reviews", number), payload)
	if err != nil {
		return nil, err
	}
	state := "failure"
	if verdict == "pass" {
		state = "success"
	}
	if err := s.setStatus(c.token, c.e.Repo, head, context, state, verdict); err != nil {
		return nil, err
	}
	reviewID, err := wp.Index(review, "id")
	if err != nil {
		return nil, err
	}
	s.log.info("post_review sub=%s repo=%s number=%d profile=%s verdict=%s review=%s comments=%d commit=%s",
		c.sub, c.e.Repo, number, profile, verdict, asText(reviewID), len(comments), head)
	return wp.Obj{{"review_id", reviewID}, {"status", "posted"}, {"verdict", verdict}, {"url", wp.Get(review, "html_url")},
		{"comments", len(comments)}}, nil
}
