package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/ghclient"
	wp "github.com/paurosello/kfactory/internal/writepath"
)

// httpGitHub calls GitHub's REST API (GITHUB_API) and, for the path "/graphql", its GraphQL
// endpoint (GITHUB_GRAPHQL), with the caller's token.
func httpGitHub(cfg Config) GitHubFunc {
	client := &http.Client{Transport: ghclient.Transport(), Timeout: 30 * time.Second}
	return func(token, method, path string, body any) (int, any, error) {
		u := cfg.GitHubAPI + path
		if path == "/graphql" {
			u = cfg.GitHubGraphQL
		}
		var rd io.Reader
		if body != nil {
			rd = strings.NewReader(wp.Compact(body))
		}
		req, err := http.NewRequest(method, u, rd)
		if err != nil {
			return 0, nil, &runtimeError{"GitHub cannot be reached: the request could not be built"}
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "kfactory-mcp")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			// The error text could carry the URL only; it is not shown.
			return 0, nil, &runtimeError{"GitHub cannot be reached"}
		}
		defer resp.Body.Close()
		if strings.HasSuffix(path, "/logs") && resp.StatusCode < 400 {
			// A job's log: GitHub answers 302 to a short-lived URL (the client follows it and does
			// not send the token to another host) with plain text, which can be large. Its end is kept.
			text, err := readTail(resp.Body, maxLogBytes)
			if err != nil {
				return 0, nil, &runtimeError{"GitHub cannot be reached: the answer could not be read"}
			}
			return resp.StatusCode, text, nil
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return 0, nil, &runtimeError{"GitHub cannot be reached: the answer could not be read"}
		}
		if resp.StatusCode >= 400 {
			data, err := wp.Decode(raw)
			if err != nil {
				return resp.StatusCode, map[string]any{}, nil
			}
			return resp.StatusCode, data, nil
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			return resp.StatusCode, map[string]any{}, nil
		}
		data, err := wp.Decode(raw)
		if err != nil {
			return 0, nil, fmt.Errorf("GitHub's answer is not JSON (status %d)", resp.StatusCode)
		}
		return resp.StatusCode, data, nil
	}
}

// readTail reads r to its end and keeps the last n bytes, from the first whole line on when
// anything was dropped.
func readTail(r io.Reader, n int) (string, error) {
	var buf []byte
	chunk := make([]byte, 64<<10)
	dropped := false
	for {
		k, err := r.Read(chunk)
		buf = append(buf, chunk[:k]...)
		if len(buf) > 2*n {
			buf = append(buf[:0], buf[len(buf)-n:]...)
			dropped = true
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if len(buf) > n {
		buf, dropped = buf[len(buf)-n:], true
	}
	if dropped {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	return string(buf), nil
}

// call is a GitHub call whose error status is an error ("GitHub answered 404: Not Found").
func (s *Server) call(token, method, path string, body any) (any, error) {
	status, data, err := s.github(token, method, path, body)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		msg := ""
		if m, isMap := data.(map[string]any); isMap {
			if v, has := m["message"]; has {
				msg = asText(v)
			}
			if errs := m["errors"]; wp.Truthy(errs) {
				msg += " " + wp.Runes(wp.Compact(errs), 600)
			}
		}
		return nil, &runtimeError{strings.TrimSpace(fmt.Sprintf("GitHub answered %d: %s", status, msg))}
	}
	return data, nil
}

// writeGitHub is the GitHub function the write path takes, bound to a token.
func (s *Server) writeGitHub(token string) wp.GitHub {
	return func(method, path string, body any) (int, any, error) {
		return s.github(token, method, path, body)
	}
}

func (s *Server) pages(token, path string, maxPages int) ([]any, error) {
	var items []any
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for page := 1; page <= maxPages; page++ {
		data, err := s.call(token, "GET", fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page), nil)
		if err != nil {
			return nil, err
		}
		batch := wp.List(data)
		items = append(items, batch...)
		if len(batch) < 100 {
			break
		}
	}
	return items, nil
}

func (s *Server) repoPath(repo, format string, args ...any) string {
	return "/repos/" + repo + fmt.Sprintf(format, args...)
}

func (s *Server) defaultBranch(token, repo string) (string, error) {
	data, err := s.call(token, "GET", "/repos/"+repo, nil)
	if err != nil {
		return "", err
	}
	v, err := wp.Index(data, "default_branch")
	if err != nil {
		return "", err
	}
	return asText(v), nil
}

// baseBranch is the branch the caller's change goes into: the feature branch of its parent for a
// sub-issue, else the default branch.
func (s *Server) baseBranch(c *caller) (string, error) {
	if c.e.Parent != 0 {
		return branchOf(c.e.Parent), nil
	}
	return s.defaultBranch(c.token, c.e.Repo)
}

// family is what the caller's issue belongs to, as fields of a tool's answer: "parent" for a
// sub-issue, "sub_issues" for a parent built from them, nothing for any other issue. A failed read
// is an error: the agent must not take a sub-issue for a whole one.
func (s *Server) family(c *caller) (wp.Obj, error) {
	switch {
	case c.e.Parent != 0:
		raw, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/issues/%d", c.e.Parent), nil)
		if err != nil {
			return nil, err
		}
		issue, err := issueView(raw)
		if err != nil {
			return nil, err
		}
		criteria, err := s.criteria(c.token, c.e.Repo, c.e.Parent)
		if err != nil {
			return nil, err
		}
		get := func(k string) any { v, _ := issue.Get(k); return v }
		return wp.Obj{{"parent", wp.Obj{{"number", get("number")}, {"title", get("title")}, {"body", get("body")},
			{"acceptance_criteria", criteria}}}}, nil
	case c.e.Feature:
		raw, err := s.call(c.token, "GET", s.repoPath(c.e.Repo, "/issues/%d/sub_issues?per_page=%d", c.e.Issue, maxSubIssues), nil)
		if err != nil {
			return nil, err
		}
		subs := []wp.Obj{}
		for _, sub := range wp.List(raw) {
			if len(subs) == maxSubIssues {
				break
			}
			subs = append(subs, wp.Obj{{"number", wp.Get(sub, "number")}, {"title", wp.Get(sub, "title")},
				{"state", wp.Get(sub, "state")}, {"body", wp.Runes(wp.Str(wp.Get(sub, "body")), maxSubIssueBody)}})
		}
		return wp.Obj{{"sub_issues", subs}}, nil
	}
	return nil, nil
}

func (s *Server) issueComments(token, repo string, number int) ([]any, error) {
	return s.pages(token, s.repoPath(repo, "/issues/%d/comments", number), maxListPages)
}

// postsCriteria says whether a login can post the gate's comments: the author App, which does so
// in an install without a gate App and did before it had one, and the gate App.
func (s *Server) postsCriteria(login any) bool {
	return login == s.cfg.AuthorBotLogin || s.cfg.GateBotLogin != "" && login == s.cfg.GateBotLogin
}

// criteria is the factory's Acceptance criteria comment, posted by the gate or, without a
// gate stage, by the controller from the body before the first author turn. Never the live body:
// the issue's author could rewrite it mid-review.
func (s *Server) criteria(token, repo string, n int) (any, error) {
	comments, err := s.issueComments(token, repo, n)
	if err != nil {
		return nil, err
	}
	return s.acceptedCriteria(comments), nil
}

// acceptedCriteria is the body of the newest comment by the author or gate App's bot headed
// Acceptance criteria, or nil.
func (s *Server) acceptedCriteria(comments []any) any {
	if s.cfg.AuthorBotLogin == "" {
		return nil
	}
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		body := wp.Str(wp.Get(c, "body"))
		if s.postsCriteria(wp.Get(wp.Get(c, "user"), "login")) && strings.HasPrefix(body, criteriaHeading) {
			return wp.Runes(body, maxIssueBody)
		}
	}
	return nil
}

var templateFieldRE = regexp.MustCompile(`(?m)^###[ \t]+(.+?)[ \t]*$`)

// templateFields are the fields of an issue form: GitHub renders each as "### <label>" followed
// by the answer.
func templateFields(body string) wp.Obj {
	fields := wp.Obj{}
	ms := templateFieldRE.FindAllStringSubmatchIndex(body, -1)
	for i, m := range ms {
		end := len(body)
		if i+1 < len(ms) {
			end = ms[i+1][0]
		}
		value := strings.TrimSpace(body[m[1]:end])
		if value == "_No response_" {
			fields.Set(body[m[2]:m[3]], "")
		} else {
			fields.Set(body[m[2]:m[3]], wp.Runes(value, maxCommentBody))
		}
	}
	return fields
}

func issueView(issue any) (wp.Obj, error) {
	number, err := wp.Index(issue, "number")
	if err != nil {
		return nil, err
	}
	title, err := wp.Index(issue, "title")
	if err != nil {
		return nil, err
	}
	labels := []any{}
	for _, lb := range wp.List(wp.Get(issue, "labels")) {
		if _, isMap := lb.(map[string]any); isMap {
			name, err := wp.Index(lb, "name")
			if err != nil {
				return nil, err
			}
			labels = append(labels, name)
		} else {
			labels = append(labels, lb)
		}
	}
	return wp.Obj{
		{"number", number}, {"title", title}, {"body", wp.Runes(wp.Str(wp.Get(issue, "body")), maxIssueBody)},
		{"author", wp.Get(wp.Get(issue, "user"), "login")}, {"state", wp.Get(issue, "state")}, {"labels", labels},
	}, nil
}

func (s *Server) prFiles(token, repo string, number int) ([]any, error) {
	return s.pages(token, s.repoPath(repo, "/pulls/%d/files", number), maxFilePages)
}

func (s *Server) statuses(token, repo, head string) ([]any, error) {
	return s.pages(token, s.repoPath(repo, "/commits/%s/statuses", head), maxListPages)
}

// finalStatus is the newest success or failure for context; pending does not count as set.
func finalStatus(statuses []any, context string) any {
	for _, st := range statuses {
		if wp.Get(st, "context") == context {
			if state := wp.Get(st, "state"); state == "success" || state == "failure" {
				return st
			}
		}
	}
	return nil
}

func (s *Server) setStatus(token, repo, head, context, state, description string) error {
	_, err := s.call(token, "POST", s.repoPath(repo, "/statuses/%s", head),
		wp.Obj{{"state", state}, {"context", context}, {"description", description}})
	return err
}

// reviewMarker is the first-line marker of a review by one of these reviewer roles, or nil for
// no reviewer. Built from the definition's role names only, never from text found on GitHub.
func reviewMarker(reviewers []string) *regexp.Regexp {
	if len(reviewers) == 0 {
		return nil // an empty alternation would match a marker with no role in it
	}
	names := make([]string, len(reviewers))
	for i, r := range reviewers {
		names[i] = regexp.QuoteMeta(r)
	}
	return regexp.MustCompile(`^\*\*kfactory (` + strings.Join(names, "|") + `) review: (pass|changes)\*\*`)
}

// botReviews are the reviewer App's submitted reviews whose marker names one of these roles,
// oldest first.
func (s *Server) botReviews(token, repo string, number int, reviewers []string) ([]any, error) {
	marker := reviewMarker(reviewers)
	if s.cfg.ReviewBotLogin == "" || marker == nil {
		return []any{}, nil
	}
	reviews, err := s.pages(token, s.repoPath(repo, "/pulls/%d/reviews", number), maxListPages)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, r := range reviews {
		if wp.Get(wp.Get(r, "user"), "login") == s.cfg.ReviewBotLogin && wp.Get(r, "state") != "PENDING" &&
			marker.MatchString(wp.Str(wp.Get(r, "body"))) {
			out = append(out, r)
		}
	}
	return out, nil
}

func fullScope() wp.Obj { return wp.Obj{{"kind", "full"}, {"since", nil}, {"commits", nil}} }

// scope is incremental only when this profile reviewed an earlier commit that is an ancestor of
// the head; otherwise the whole pull request.
func (s *Server) scope(token string, e *entry, reviews []any) (wp.Obj, error) {
	var earlier []string
	for _, r := range reviews {
		if id := wp.Get(r, "commit_id"); wp.Truthy(id) && asText(id) != e.Head {
			earlier = append(earlier, asText(id))
		}
	}
	if len(earlier) == 0 {
		return fullScope(), nil
	}
	prev := earlier[len(earlier)-1]
	cmp, err := s.call(token, "GET", s.repoPath(e.Repo, "/compare/%s...%s", prev, e.Head), nil)
	if err != nil {
		if _, isRuntime := err.(*runtimeError); isRuntime {
			s.log.info("scope full number=%d since=%s compare-error=%s", e.PR, wp.Runes(prev, 7), wp.Runes(err.Error(), 200))
			return fullScope(), nil
		}
		return nil, err
	}
	if wp.Get(cmp, "status") != "ahead" {
		return fullScope(), nil
	}
	return wp.Obj{{"kind", "incremental"}, {"since", prev}, {"commits", wp.Get(cmp, "ahead_by")}}, nil
}

// previousComments are the inline comments of the given reviews, newest first, at most 50.
func (s *Server) previousComments(token, repo string, number int, reviewIDs map[string]bool) ([]wp.Obj, error) {
	out := []wp.Obj{}
	if len(reviewIDs) == 0 {
		return out, nil
	}
	for page := 1; page <= maxListPages; page++ {
		data, err := s.call(token, "GET", s.repoPath(repo, "/pulls/%d/comments?sort=created&direction=desc&per_page=100&page=%d", number, page), nil)
		if err != nil {
			return nil, err
		}
		batch := wp.List(data)
		for _, c := range batch {
			if id := wp.Get(c, "pull_request_review_id"); id != nil && reviewIDs[asText(id)] {
				out = append(out, wp.Obj{{"path", wp.Get(c, "path")}, {"line", wp.Get(c, "line")},
					{"body", wp.Runes(wp.Str(wp.Get(c, "body")), prevCommentChars)}, {"commit_id", wp.Get(c, "commit_id")}})
				if len(out) == maxPrevComments {
					return out, nil
				}
			}
		}
		if len(batch) < 100 {
			break
		}
	}
	return out, nil
}

type staleError struct{ msg string }

func (e *staleError) Error() string { return e.msg }

func (s *Server) checkHead(token string, e *entry) error {
	pr, err := s.call(token, "GET", s.repoPath(e.Repo, "/pulls/%d", e.PR), nil)
	if err != nil {
		return err
	}
	headV, err := wp.Path(pr, "head", "sha")
	if err != nil {
		return err
	}
	head := asText(headV)
	if head != e.Head {
		return &staleError{fmt.Sprintf("the pull request moved on to commit %s after this session was prepared at "+
			"%s; this session is out of date", wp.Runes(head, 8), wp.Runes(e.Head, 8))}
	}
	return nil
}

var hunkRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// rightSideLines are the new-file line numbers a diff shows (the lines that can take a comment).
func rightSideLines(patch string) map[int64]bool {
	lines := map[int64]bool{}
	var n int64
	for _, row := range splitLines(patch) {
		if m := hunkRE.FindStringSubmatch(row); m != nil {
			n, _ = strconv.ParseInt(m[1], 10, 64)
		} else if strings.HasPrefix(row, "+") || strings.HasPrefix(row, " ") {
			lines[n] = true
			n++
		}
	}
	return lines
}

func ranges(nums map[int64]bool) string {
	sorted := make([]int64, 0, len(nums))
	for n := range nums {
		sorted = append(sorted, n)
	}
	slices.Sort(sorted)
	var out []string
	for i := 0; i < len(sorted); {
		j := i
		for j+1 < len(sorted) && sorted[j+1] == sorted[j]+1 {
			j++
		}
		if i == j {
			out = append(out, strconv.FormatInt(sorted[i], 10))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", sorted[i], sorted[j]))
		}
		i = j + 1
	}
	return strings.Join(out, ", ")
}

func branchOf(issue int) string { return fmt.Sprintf("kfactory/issue-%d", issue) }

// checkText refuses empty, over-long, or environment-naming text before anything is posted.
func checkText(name, text string, limit int) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%s is empty", name)
	}
	if n := len([]rune(text)); n > limit {
		return fmt.Errorf("%s is %d characters; the limit is %d", name, n, limit)
	}
	if leaked := wp.Forbidden(text, forbidden); len(leaked) > 0 {
		return fmt.Errorf("nothing was posted: %s mentions details of the factory's environment (%s). "+
			"Write only about the issue, then call again.", name, strings.Join(leaked, ", "))
	}
	return nil
}

// splitLines splits text at \r\n, \r and \n, without the line breaks; a final break does not
// start another line.
func splitLines(text string) []string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// asText is a JSON value from GitHub as text: a string as it is, a number in its JSON form, a
// boolean as true or false, null as "", anything else as compact JSON.
func asText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool, int, int64:
		return fmt.Sprint(x)
	}
	return wp.Compact(v)
}
