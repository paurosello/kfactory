// Package writepath turns one submitted change into one commit on kfactory/issue-<n>, through
// GitHub's API. Standard library only. The server calls one function:
//
//	Apply(github, repo, issue, branch, baseBranch, round, tarBytes, limits) -> (answer, error)
//
// github is a GitHub function (method, path, body) -> (status, json, err); a path of "/graphql"
// means GitHub's GraphQL endpoint. An HTTP error status is data (a 404 on a ref is an answer), so
// tests need no network. Apply returns a *WriteError for every refusal, which the server turns into
// an HTTP answer, and passes the GitHub function's own error through (GitHub unreachable). On
// success the answer is {"commit", "pull_request", "round", "changed", "protected"}.
//
// The submitted tar (built by submit.sh):
//
//	.kfactory-submit/title          one line
//	.kfactory-submit/description    Markdown
//	.kfactory-submit/deleted        paths, one per line
//	.kfactory-submit/base           "<blob sha>\t<path>" for every changed file that existed before
//	files/<path>                    the new content of every added or modified file
//
// BranchState(github, repo, branch, baseBranch) is the one read the server's author tools make.
//
// What Apply does, in order (nothing is written to GitHub before step 8):
//
//  1. Parses the tar in memory. Only regular files; directories are skipped; any other member
//     type, an unknown member name, or a duplicate is refused (400).
//  2. Path rules, applied to files/, deleted and base alike: no absolute path, no empty, "." or
//     ".." segment, no backslash or control character, no ".git" segment, nothing under
//     ".github/workflows/". A path both added and deleted, a deleted path without a base entry,
//     or a base entry for a path that is neither added nor deleted is refused (400).
//  3. Caps from the limits: file count (additions plus deletions), total content bytes, title
//     length, description length; the title must be one non-empty line (400 or 413). Title and
//     description must not contain any of the forbidden strings or one of the controller's markers
//     (400).
//  4. Finds the branch head (GET git/ref/heads/<branch>); when the branch does not exist, the
//     base branch head is what the change is compared with, and the branch is created
//     from it later.
//  5. Round. The server passes the round the controller wrote on the author Agent
//     (kfactory.dev/round), or nil. The last round already on the branch is the newest
//     "Kfactory-Round: <n>" trailer among the commits the branch has beyond the base branch
//     (compare API), not only the head: the controller's update-branch puts a merge commit
//     without a trailer on the head. In the pull request of a feature branch only the commits
//     after the one its "kfactory:feature-head" marker names count: the ones before are the
//     sub-issues'. When the branch does not exist the last round is 0. A nil
//     round means last + 1. A round lower than the last one is refused (409: the turn is
//     stale). The same round twice is accepted (a retry, or a second submit in one turn).
//  6. Per-file comparison with the branch head, using the head's tree (recursive; per-path
//     contents API when GitHub truncates the tree). For every added, modified or deleted path the
//     expected blob is the base entry, or "absent" when there is none. When the head differs:
//     an addition whose content already equals the head's blob (git's blob hash, computed here)
//     is already applied and is dropped, and so is a deletion of a path that is already absent:
//     this makes a retry after a lost answer safe; anything else is a conflict: 409 naming every
//     such file, nothing is written. The 409 answer also has "branch" and "head" (the commit
//     compared) and "conflicts": per conflicting file {path, state, sha, size} plus "content"
//     for a text file, read with git/blobs for the conflicting paths only and capped (see the
//     Conflict* variables). StatusInBody renders it for the submit helper. When the branch does
//     not exist and nothing is left to change, 400: no empty branch is made.
//  7. A pull request for the branch that exists but is closed: 409, nothing is written.
//  8. Creates the branch from the base branch head when it did not exist (POST git/refs).
//  9. When something is left to change: one commit with the GraphQL mutation
//     createCommitOnBranch, expectedHeadOid = the head compared in step 6, message headline =
//     the title, body = "Kfactory-Round: <n>". A moved head answers 409 (submit again). When
//     nothing is left, no commit is made, the answer names the current head and has
//     "changed": false ("changed": true otherwise).
//  10. Opens the draft pull request when the branch has none (normally round 1; also after a
//     crash between the commit and the pull request). Its body is the description followed by
//     "Closes #<n>" as its last line, with a marker line before it that holds the description's
//     hash. When the pull request exists, its body gets the submitted description as long as the
//     body is still the one written here (the hash matches); a body a person edited, or one without
//     the marker, stays. The title is never changed. A failed update does not fail the submit: the
//     commit is made, and the answer has a "note".
//
// "protected" in the answer: the changed paths for which limits.IsProtected(path) is true.
//
// The unit tests run it against an in-memory GitHub
// (package fakegithub); nothing here has called GitHub.
package writepath

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WriteError is a refusal: an HTTP status, a message, the files it names and extra answer keys.
type WriteError struct {
	Status  int
	Message string
	Files   []string
	Extra   Obj
}

func (e *WriteError) Error() string { return e.Message }

// Answer is the JSON answer: {"error", "files" (when any), then the extra keys}.
func (e *WriteError) Answer() Obj {
	out := Obj{{"error", e.Message}}
	if len(e.Files) > 0 {
		out = append(out, KV{"files", append([]string{}, e.Files...)})
	}
	for _, kv := range e.Extra {
		out.Set(kv.K, kv.V)
	}
	return out
}

// Limits are the write path's caps and checks.
type Limits struct {
	MaxFiles       int
	MaxBytes       int // total content of all added and modified files
	MaxTitle       int
	MaxDescription int
	Forbidden      []string
	IsProtected    func(path string) bool
}

// DefaultLimits are the default caps.
func DefaultLimits() Limits {
	return Limits{MaxFiles: 200, MaxBytes: 4 * 1024 * 1024, MaxTitle: 200, MaxDescription: 20000}
}

// What a conflict answer carries: for each conflicting file, its state on the branch head and,
// for a text file, its content. The answer stays bounded: at most ConflictFileCap bytes of one
// file, ConflictTotalCap bytes in all, and at most ConflictMaxFetch blobs read from GitHub. Only
// the conflicting paths are read. Variables so tests can lower them.
var (
	ConflictFileCap  = 64 * 1024
	ConflictTotalCap = 256 * 1024
	ConflictMaxFetch = 20
)

// GitBlobSHA is git's blob id: sha1 of "blob <len>\0" followed by the content.
func GitBlobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func fetchBlob(gh GitHub, repo, sha string) ([]byte, error) {
	status, data, err := gh("GET", fmt.Sprintf("/repos/%s/git/blobs/%s", repo, sha), nil)
	if err != nil {
		return nil, err
	}
	m, isMap := data.(map[string]any)
	if status != 200 || !isMap || m["encoding"] != "base64" {
		return nil, nil
	}
	raw := ""
	if v, has := m["content"]; has {
		raw = Text(v)
	}
	content, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(raw), ""))
	if err != nil {
		return nil, nil
	}
	if GitBlobSHA(content) != sha {
		return nil, nil
	}
	return content, nil
}

func conflictEntries(gh GitHub, repo string, conflicts []string, actual map[string]string, sizes map[string]int64) ([]Obj, error) {
	out := []Obj{}
	total, fetched := 0, 0
	for _, p := range conflicts {
		now, present := actual[p]
		if !present {
			out = append(out, Obj{{"path", p}, {"state", "deleted"}, {"sha", nil}, {"size", nil}})
			continue
		}
		if !shaRE.MatchString(now) {
			out = append(out, Obj{{"path", p}, {"state", "not-a-file"}, {"sha", nil}, {"size", nil}})
			continue
		}
		sz, hasSize := sizes[p]
		var sizeV any
		if hasSize {
			sizeV = sz
		}
		entry := Obj{{"path", p}, {"state", ""}, {"sha", now}, {"size", sizeV}}
		state, content, err := func() (string, string, error) {
			if hasSize && sz > int64(ConflictFileCap) {
				return "too-large", "", nil
			}
			if fetched >= ConflictMaxFetch || (hasSize && int64(total)+sz > int64(ConflictTotalCap)) {
				return "answer-cap", "", nil
			}
			fetched++
			data, err := fetchBlob(gh, repo, now)
			if err != nil {
				return "", "", err
			}
			if data == nil {
				return "unreadable", "", nil
			}
			entry.Set("size", int64(len(data)))
			if len(data) > ConflictFileCap {
				return "too-large", "", nil
			}
			if total+len(data) > ConflictTotalCap {
				return "answer-cap", "", nil
			}
			if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
				return "binary", "", nil
			}
			total += len(data)
			return "text", string(data), nil
		}()
		if err != nil {
			return nil, err
		}
		entry.Set("state", state)
		if state == "text" {
			entry.Set("content", content)
		}
		out = append(out, entry)
	}
	return out, nil
}

func conflictList(v any) []Obj {
	switch l := v.(type) {
	case []Obj:
		return l
	case []any:
		out := make([]Obj, 0, len(l))
		for _, x := range l {
			o, isObj := x.(Obj)
			if !isObj {
				return nil
			}
			out = append(out, o)
		}
		return out
	}
	return nil
}

// StatusInBody is the answer as sent to a client that asked for X-Kfactory-Status-In-Body:
// "status=<code>", the JSON on one line, and, for a conflict answer, a line section a POSIX shell
// can read:
//
//	kfactory-head <sha>
//	kfactory-conflict <state> <sha or -> <size or ->
//	<path>
//	<the content as base64, 76 characters a line; only for state text>
//	kfactory-end
//
// one kfactory-conflict ... kfactory-end block per conflicting file. The JSON then holds no
// "content" (it is only in the section), so the answer carries each file's content once.
func StatusInBody(status int, answer Obj) string {
	cv, _ := answer.Get("conflicts")
	conflicts := conflictList(cv)
	if len(conflicts) == 0 {
		return fmt.Sprintf("status=%d\n%s\n", status, Compact(answer))
	}
	slim := append(Obj{}, answer...)
	slimConflicts := make([]Obj, 0, len(conflicts))
	for _, c := range conflicts {
		slimConflicts = append(slimConflicts, c.Without("content"))
	}
	slim.Set("conflicts", slimConflicts)
	head, _ := answer.Get("head")
	headS := "-"
	if Truthy(head) {
		headS = Text(head)
	}
	lines := []string{fmt.Sprintf("status=%d", status), Compact(slim), "kfactory-head " + headS}
	for _, c := range conflicts {
		state, _ := c.Get("state")
		sha, _ := c.Get("sha")
		sz, _ := c.Get("size")
		shaS, sizeS := "-", "-"
		if Truthy(sha) {
			shaS = Text(sha)
		}
		if sz != nil {
			sizeS = Text(sz)
		}
		p, _ := c.Get("path")
		lines = append(lines, fmt.Sprintf("kfactory-conflict %s %s %s", Text(state), shaS, sizeS), Text(p))
		if state == "text" {
			content, _ := c.Get("content")
			b64 := base64.StdEncoding.EncodeToString([]byte(Str(content)))
			for i := 0; i < len(b64); i += 76 {
				lines = append(lines, b64[i:min(i+76, len(b64))])
			}
		}
		lines = append(lines, "kfactory-end")
	}
	return strings.Join(lines, "\n") + "\n"
}

// BranchState is what the author's get_task and get_feedback need: the open pull request (or
// nil) and the round a submit without an explicit round would get.
func BranchState(gh GitHub, repo, branch, baseBranch string) (pr map[string]any, nextRound int, err error) {
	pr, _, err = pullRequest(gh, repo, branch)
	if err != nil {
		return nil, 0, err
	}
	head, exists, err := refSHA(gh, repo, branch)
	if err != nil {
		return nil, 0, err
	}
	if !exists {
		return pr, 1, nil
	}
	last, err := branchLastRound(gh, repo, baseBranch, head, featureHead(pr))
	if err != nil {
		return nil, 0, err
	}
	return pr, last + 1, nil
}

// Apply is the write path; see the package comment.
func Apply(gh GitHub, repo string, issue int, branch, baseBranch string, round *int, tarBytes []byte, lim Limits) (Obj, error) {
	sub, err := ParseTar(tarBytes)
	if err != nil {
		return nil, err
	}
	if err := checkLimits(sub, lim); err != nil {
		return nil, err
	}

	head, exists, err := refSHA(gh, repo, branch)
	if err != nil {
		return nil, err
	}
	if !exists {
		var found bool
		head, found, err = refSHA(gh, repo, baseBranch)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, &WriteError{Status: 502, Message: fmt.Sprintf("the base branch %s cannot be read", baseBranch)}
		}
	}
	pr, closed, err := pullRequest(gh, repo, branch)
	if err != nil {
		return nil, err
	}
	last := 0
	if exists {
		if last, err = branchLastRound(gh, repo, baseBranch, head, featureHead(pr)); err != nil {
			return nil, err
		}
	}
	rnd := last + 1
	if round != nil {
		rnd = *round
	}
	if rnd < 1 {
		return nil, &WriteError{Status: 409, Message: fmt.Sprintf("round %d is not a round", rnd)}
	}
	if rnd < last {
		return nil, &WriteError{Status: 409, Message: fmt.Sprintf("this turn is for round %d but the branch already holds round %d; "+
			"nothing was committed", rnd, last)}
	}

	set := map[string]bool{}
	for p := range sub.Files {
		set[p] = true
	}
	for _, p := range sub.Deleted {
		set[p] = true
	}
	changed := make([]string, 0, len(set))
	for p := range set {
		changed = append(changed, p)
	}
	sort.Strings(changed)
	sizes := map[string]int64{}
	actual, err := headBlobs(gh, repo, head, changed, sizes)
	if err != nil {
		return nil, err
	}
	var conflicts, deletions []string
	var additions []addition
	for _, p := range changed {
		expected, hasBase := sub.Base[p]
		now, present := actual[p]
		same := hasBase == present && (!present || expected == now)
		if content, added := sub.Files[p]; added {
			if present && now == GitBlobSHA(content) {
				continue // already what the author wants
			}
			if !same {
				conflicts = append(conflicts, p)
			} else {
				additions = append(additions, addition{p, content})
			}
		} else {
			if !present {
				continue // already deleted
			}
			if !same {
				conflicts = append(conflicts, p)
			} else {
				deletions = append(deletions, p)
			}
		}
	}
	if len(conflicts) > 0 {
		entries, err := conflictEntries(gh, repo, conflicts, actual, sizes)
		if err != nil {
			return nil, err
		}
		where := baseBranch
		if exists {
			where = branch
		}
		return nil, &WriteError{Status: 409,
			Message: "these files changed on the branch since your workspace's copy, so your " +
				"version would overwrite someone else's change; nothing was committed: " + strings.Join(conflicts, ", "),
			Files: conflicts,
			Extra: Obj{{"branch", where}, {"head", head}, {"conflicts", entries}}}
	}

	hasChange := len(additions) > 0 || len(deletions) > 0
	if !exists && !hasChange {
		return nil, &WriteError{Status: 400, Message: "the change is already on the base branch; there is nothing to commit"}
	}
	if pr == nil && closed {
		return nil, &WriteError{Status: 409, Message: fmt.Sprintf("the pull request from %s was closed; nothing was committed", branch)}
	}

	if !exists {
		status, _, err := gh("POST", fmt.Sprintf("/repos/%s/git/refs", repo), Obj{{"ref", "refs/heads/" + branch}, {"sha", head}})
		if err != nil {
			return nil, err
		}
		if status != 201 {
			now, found, err := refSHA(gh, repo, branch)
			if err != nil {
				return nil, err
			}
			if !found || now != head {
				return nil, &WriteError{Status: 409, Message: fmt.Sprintf("branch %s appeared while the change was checked; run the submit "+
					"helper again", branch)}
			}
		}
	}

	commitSHA := head
	if hasChange {
		commitSHA, err = commit(gh, repo, branch, head, sub.Title, fmt.Sprintf("%s: %d", Trailer, rnd), additions, deletions)
		if err != nil {
			return nil, err
		}
	}

	note := ""
	if pr != nil {
		note = updateDescription(gh, repo, pr, sub.Description, issue)
	} else {
		body := pullBody(sub.Description, issue)
		status, data, err := gh("POST", fmt.Sprintf("/repos/%s/pulls", repo), Obj{
			{"title", sub.Title}, {"head", branch}, {"base", baseBranch}, {"body", body}, {"draft", true}})
		if err != nil {
			return nil, err
		}
		data, err = ok(status, data, "opening the pull request")
		if err != nil {
			return nil, err
		}
		m, isMap := data.(map[string]any)
		if !isMap {
			return nil, &KeyError{"number"}
		}
		pr = m
	}
	number, err := Index(pr, "number")
	if err != nil {
		return nil, err
	}
	protected := []string{}
	for _, p := range changed {
		if lim.IsProtected != nil && lim.IsProtected(p) {
			protected = append(protected, p)
		}
	}
	out := Obj{
		{"commit", commitSHA},
		{"pull_request", Obj{{"number", number}, {"url", pr["html_url"]}}},
		{"round", rnd},
		// False when the branch head already held every file: commit is then that head, and the
		// controller must not count this answer as the round's effect.
		{"changed", hasChange},
		{"protected", protected},
	}
	if note != "" {
		out = append(out, KV{"note", note})
	}
	return out, nil
}

// pullBody is the body of the author's pull request.
func pullBody(description string, issue int) string {
	description = strings.TrimRightFunc(description, unicode.IsSpace)
	body := descriptionMarker(description, issue) + fmt.Sprintf("\n\nCloses #%d", issue)
	if description != "" {
		body = description + "\n\n" + body
	}
	return body
}

// updateDescription gives an open pull request the description of this submit, when its body is still
// the one an earlier submit wrote. It returns what went wrong, "" when nothing did.
func updateDescription(gh GitHub, repo string, pr map[string]any, description string, issue int) string {
	old := Str(pr["body"])
	if strings.TrimSpace(description) == "" || !ownBody(old, issue) {
		return ""
	}
	body := pullBody(description, issue)
	if body == old {
		return ""
	}
	status, data, err := gh("PATCH", fmt.Sprintf("/repos/%s/pulls/%s", repo, Text(pr["number"])), Obj{{"body", body}})
	if err == nil {
		_, err = ok(status, data, "updating the pull request's description")
	}
	if err != nil {
		return "the change was accepted, but the pull request still shows the earlier description: " + err.Error()
	}
	return ""
}
