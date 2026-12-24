package controller

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// GitHub over net/http: the headers, pagination, ETag caching and error words. Tested against an in-memory fake of GitHub's REST and GraphQL answers, not GitHub.

// The parts of GitHub's JSON the controller reads. Ids are int64 so they print as integers.

type ghUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type ghLabel struct {
	Name string `json:"name"`
}

type ghIssue struct {
	Number      int             `json:"number"`
	State       string          `json:"state"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	HTMLURL     string          `json:"html_url"`
	User        *ghUser         `json:"user"`
	Labels      []ghLabel       `json:"labels"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	PullRequest json.RawMessage `json:"pull_request"`

	// Sub-issues and dependencies, for feature branches.
	StateReason   string `json:"state_reason"`
	RepositoryURL string `json:"repository_url"`
	ParentURL     string `json:"parent_issue_url"`
	SubIssues     struct {
		Total int `json:"total"`
	} `json:"sub_issues_summary"`
	Dependencies struct {
		TotalBlockedBy int `json:"total_blocked_by"`
	} `json:"issue_dependencies_summary"`
}

type ghRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type ghPull struct {
	Mergeable          *bool     `json:"mergeable"`
	RequestedReviewers []ghUser  `json:"requested_reviewers"`
	Number             int       `json:"number"`
	Title              string    `json:"title"`
	Body               string    `json:"body"`
	State              string    `json:"state"`
	User               *ghUser   `json:"user"`
	MergeSHA           string    `json:"merge_commit_sha"`
	MergedAt           *string   `json:"merged_at"`
	Draft              bool      `json:"draft"`
	NodeID             string    `json:"node_id"`
	HTMLURL            string    `json:"html_url"`
	Head               ghRef     `json:"head"`
	Base               ghRef     `json:"base"`
	Labels             []ghLabel `json:"labels"`
}

type ghComment struct {
	ID        int64   `json:"id"`
	Body      string  `json:"body"`
	User      *ghUser `json:"user"`
	CreatedAt string  `json:"created_at"`
	HTMLURL   string  `json:"html_url"`
	// Association is what GitHub says the author is to the repository, such as OWNER or NONE.
	Association string `json:"author_association"`
}

// Commit is one commit of a pull request as GitHub lists it.
type Commit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
	} `json:"commit"`
}

type ghReview struct {
	State    string  `json:"state"`
	ID       int64   `json:"id"`
	CommitID string  `json:"commit_id"`
	Body     string  `json:"body"`
	HTMLURL  string  `json:"html_url"`
	User     *ghUser `json:"user"`
}

type ghEvent struct {
	Event     string   `json:"event"`
	Label     *ghLabel `json:"label"`
	Actor     *ghUser  `json:"actor"`
	CreatedAt string   `json:"created_at"`
}

type ghCheckRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	StartedAt  string `json:"started_at"`
	HTMLURL    string `json:"html_url"`
	CheckSuite struct {
		ID int64 `json:"id"`
	} `json:"check_suite"`
}

type ghStatus struct {
	Creator     ghUser `json:"creator"`
	Context     string `json:"context"`
	State       string `json:"state"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
	TargetURL   string `json:"target_url"`
}

type ghFile struct {
	Filename         string `json:"filename"`
	Status           string `json:"status"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
	PreviousFilename string `json:"previous_filename"`
	Patch            string `json:"patch"`
}

func (c *Controller) ghHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "Accept": "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28", "User-Agent": "kfactory-controller"}
}

func ghError(method, p string, resp response) error {
	err := errors.New(strings.TrimSpace(fmt.Sprintf("GitHub %s %s: %d %s", method, p, resp.Status, message(resp.Body))))
	if resp.Status == 404 {
		return notFoundError{err}
	}
	return transientIf(transientStatus(resp.Status) || rateLimited(resp), err)
}

// notFoundError marks a 404 of GitHub's, for the few reads where it is an answer.
type notFoundError struct{ error }

func isNotFound(err error) bool {
	var n notFoundError
	return errors.As(err, &n)
}

func (c *Controller) token(t string) string {
	if t != "" {
		return t
	}
	return c.tokens["author"]
}

// ghRaw is one GitHub request: the answer whatever its status.
func (c *Controller) ghRaw(method, p string, body any, token string) (response, error) {
	return doHTTP(c.ctx, c.client, method, c.cfg.GitHubAPI+p, body, c.ghHeaders(c.token(token)), 30*time.Second)
}

// ghCall is (status, parsed body) without an error on an HTTP error status. A body that is not
// JSON becomes {"message": <its first 200 bytes>}.
func (c *Controller) ghCall(method, p string, body any, token string) (int, map[string]any, error) {
	resp, err := c.ghRaw(method, p, body, token)
	if err != nil {
		return 0, nil, err
	}
	out := map[string]any{}
	if len(resp.Body) > 0 {
		var v any
		dec := json.NewDecoder(strings.NewReader(string(resp.Body)))
		dec.UseNumber()
		if dec.Decode(&v) != nil {
			out = map[string]any{"message": truncateBytes(resp.Body, 200)}
		} else if m, ok := v.(map[string]any); ok {
			out = m
		}
	}
	return resp.Status, out, nil
}

// github is a request that must succeed; the body is decoded into into (unless nil).
func (c *Controller) github(method, p string, body any, token string, into any) error {
	resp, err := c.ghRaw(method, p, body, token)
	if err != nil {
		return err
	}
	if resp.Status >= 300 {
		return ghError(method, p, resp)
	}
	if into != nil && len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, into); err != nil {
			return fmt.Errorf("GitHub %s %s: %v", method, p, err)
		}
	}
	return nil
}

// mergerCall is the callable merge.execute gets: the merger token, never failing on a refusal.
func (c *Controller) mergerCall(method, p string, body any) (int, map[string]any, error) {
	return c.ghCall(method, p, body, c.tokens["merger"])
}

type etagEntry struct {
	etag string
	body []byte
}

const maxCacheBytes = 32 << 20
const maxCacheEntries = 1024

// remember bounds both response storage and map overhead. A miss just costs a GET.
func (c *Controller) remember(path string, e etagEntry) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	drop := func(key string) { c.cacheBytes -= cap(c.etags[key].body); delete(c.etags, key) }
	drop(path)
	if e.etag == "" || cap(e.body) > maxCacheBytes {
		return
	}
	for key := range c.etags {
		if c.cacheBytes+cap(e.body) <= maxCacheBytes && len(c.etags) < maxCacheEntries {
			break
		}
		drop(key)
	}
	c.etags[path] = e
	c.cacheBytes += cap(e.body)
}

// githubCached is a GET with If-None-Match: a 304 (no rate limit cost) reuses the body of the
// last 200. Returns the raw body.
func (c *Controller) githubCached(p string) ([]byte, error) {
	headers := c.ghHeaders(c.tokens["author"])
	c.cacheMu.Lock()
	kept, ok := c.etags[p]
	c.cacheMu.Unlock()
	if ok {
		headers["If-None-Match"] = kept.etag
	}
	resp, err := doHTTP(c.ctx, c.client, "GET", c.cfg.GitHubAPI+p, nil, headers, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.Status == 304 && ok {
		return kept.body, nil
	}
	if resp.Status >= 300 {
		return nil, ghError("GET", p, resp)
	}
	if !json.Valid(resp.Body) {
		return nil, fmt.Errorf("GitHub GET %s: the answer is not JSON", p)
	}
	c.remember(p, etagEntry{resp.Header.Get("ETag"), resp.Body})
	return resp.Body, nil
}

func (c *Controller) cachedInto(p string, into any) error {
	raw, err := c.githubCached(p)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("GitHub GET %s: %v", p, err)
	}
	return nil
}

// listAll reads every page of a list. Fails unless the list is complete.
func (c *Controller) listAll(p string) ([]json.RawMessage, error) {
	sep := "?"
	if strings.Contains(p, "?") {
		sep = "&"
	}
	var items []json.RawMessage
	for n := 1; ; n++ {
		var batch []json.RawMessage
		if err := c.cachedInto(fmt.Sprintf("%s%sper_page=%d&page=%d", p, sep, page, n), &batch); err != nil {
			return nil, err
		}
		items = append(items, batch...)
		if len(batch) < page {
			return items, nil
		}
	}
}

// listInto reads every page of a list into a slice of T.
func listInto[T any](c *Controller, p string) ([]T, error) {
	raw, err := c.listAll(p)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(raw))
	for _, r := range raw {
		var v T
		if err := json.Unmarshal(r, &v); err != nil {
			return nil, fmt.Errorf("GitHub GET %s: %v", p, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// graphql is one GraphQL call with the controller's token. GraphQL answers 200 with an errors key.
func (c *Controller) graphql(query string, variables map[string]any) (map[string]any, error) {
	resp, err := doHTTP(c.ctx, c.client, "POST", c.cfg.GitHubGraphQL, map[string]any{"query": query, "variables": variables},
		c.ghHeaders(c.tokens["author"]), 30*time.Second)
	if err != nil {
		return nil, err
	}
	var answer map[string]any
	if json.Unmarshal(resp.Body, &answer) != nil {
		answer = map[string]any{}
	}
	errs, _ := answer["errors"].([]any)
	if resp.Status != 200 || len(errs) > 0 {
		var parts []string
		for _, e := range errs {
			if m, ok := e.(map[string]any); ok {
				if msg, ok := m["message"]; ok {
					parts = append(parts, str(msg))
					continue
				}
			}
			parts = append(parts, fmt.Sprint(e))
		}
		return nil, errors.New(strings.TrimSpace(fmt.Sprintf("GitHub GraphQL: %d %s", resp.Status, strings.Join(parts, "; "))))
	}
	data, _ := answer["data"].(map[string]any)
	return data, nil
}

func (c *Controller) addLabels(number int, names []string) error {
	return c.github("POST", fmt.Sprintf("/repos/%s/issues/%d/labels", c.cfg.Repo, number),
		map[string]any{"labels": names}, "", nil)
}

func (c *Controller) removeLabel(number int, name string) error {
	status, answer, err := c.ghCall("DELETE", fmt.Sprintf("/repos/%s/issues/%d/labels/%s", c.cfg.Repo, number, url.PathEscape(name)), nil, "")
	if err != nil {
		return err
	}
	if status >= 300 && status != 404 {
		return fmt.Errorf("GitHub removing label %s from #%d: %d %s", name, number, status, str(answer["message"]))
	}
	return nil
}

// decodeContent decodes a contents answer's base64 (GitHub breaks it into lines).
func decodeContent(content string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(content))
}

func validUTF8(b []byte) bool { return utf8.Valid(b) }
