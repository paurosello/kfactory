package writepath

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GitHub is the one way this package reaches GitHub: (method, path, body) -> (status, JSON).
// A path of "/graphql" means GitHub's GraphQL endpoint. An HTTP error status is data, not an
// error; err is only for a GitHub that cannot be reached. JSON objects are map[string]any and
// numbers json.Number (as Decode gives them).
type GitHub func(method, path string, body any) (status int, data any, err error)

// KeyError is the error for a GitHub answer that lacks a field the code indexes: the server
// does not handle it, so the write path answers 500 and a tool answers with the key in quotes.
type KeyError struct{ Key string }

func (e *KeyError) Error() string { return "'" + e.Key + "'" }

// Get is the value of key k when v is an object, else nil.
func Get(v any, k string) any {
	switch m := v.(type) {
	case map[string]any:
		return m[k]
	case Obj:
		x, _ := m.Get(k)
		return x
	}
	return nil
}

// Index is the value of key k in v, or a *KeyError when v is not an object or has no key k.
func Index(v any, k string) (any, error) {
	switch m := v.(type) {
	case map[string]any:
		if x, ok := m[k]; ok {
			return x, nil
		}
	case Obj:
		if x, ok := m.Get(k); ok {
			return x, nil
		}
	}
	return nil, &KeyError{k}
}

// Path is Index along several keys.
func Path(v any, keys ...string) (any, error) {
	var err error
	for _, k := range keys {
		if v, err = Index(v, k); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// Str is v when it is a string, else "".
func Str(v any) string {
	s, _ := v.(string)
	return s
}

// Text is the text of a JSON value: a string as is, a number or boolean as written, "" for null,
// and anything else as compact JSON.
func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return x.String()
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	return Compact(v)
}

// Truthy reports whether a JSON value is set: not null, false, 0, "", [] or {}.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case int:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case Obj:
		return len(x) > 0
	}
	return true
}

// Int returns v as an integer when it is one (booleans and fractions excluded).
func Int(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		if strings.ContainsAny(x.String(), ".eE") {
			return 0, false
		}
		n, err := strconv.ParseInt(x.String(), 10, 64)
		return n, err == nil
	case int:
		return int64(x), true
	case int64:
		return x, true
	}
	return 0, false
}

// List returns v as a list, or nil.
func List(v any) []any {
	l, _ := v.([]any)
	return l
}

// Quote percent-encodes s, leaving letters, digits, "_.-~" and the bytes in safe as they are.
func Quote(s, safe string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("_.-~", c) >= 0 ||
			strings.IndexByte(safe, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func q(s string) string { return Quote(s, "/") }

// Runes returns at most the first n characters of s.
func Runes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// LastRunes returns at most the last n characters of s.
func LastRunes(s string, n int) string {
	c := utf8.RuneCountInString(s)
	if c <= n {
		return s
	}
	skip := c - n
	i := 0
	for j := range s {
		if i == skip {
			return s[j:]
		}
		i++
	}
	return ""
}

func ok(status int, data any, what string) (any, error) {
	if status >= 200 && status < 300 {
		return data, nil
	}
	msg := ""
	if m, isMap := data.(map[string]any); isMap {
		if v, has := m["message"]; has {
			msg = Text(v)
		}
	}
	return nil, &WriteError{Status: 502, Message: strings.TrimSpace(fmt.Sprintf("GitHub answered %d to %s: %s", status, what, msg))}
}

func refSHA(gh GitHub, repo, branch string) (string, bool, error) {
	status, data, err := gh("GET", fmt.Sprintf("/repos/%s/git/ref/heads/%s", repo, q(branch)), nil)
	if err != nil {
		return "", false, err
	}
	if status == 404 {
		return "", false, nil
	}
	data, err = ok(status, data, "reading branch "+branch)
	if err != nil {
		return "", false, err
	}
	sha, err := Path(data, "object", "sha")
	if err != nil {
		return "", false, err
	}
	return Text(sha), true, nil
}

var trailerRE = regexp.MustCompile(`(?m)^Kfactory-Round:[ \t]*([0-9]+)[ \t]*$`)

// Trailer is the commit message trailer every commit of the write path carries.
const Trailer = "Kfactory-Round"

// LastRound is the newest Kfactory-Round trailer in a commit message, or 0.
func LastRound(message string) int {
	found := trailerRE.FindAllStringSubmatch(message, -1)
	if len(found) == 0 {
		return 0
	}
	n, err := strconv.Atoi(found[len(found)-1][1])
	if err != nil {
		return 0
	}
	return n
}

// The pull request of a feature branch (one built from sub-issues) names the branch's head at the
// moment it was opened. The commits up to there are the sub-issues': their rounds are not its own.
var featureHeadRE = regexp.MustCompile(`(?m)^<!-- kfactory:feature-head ([0-9a-f]{40}) -->[ \t\r]*$`)

// markerStart starts every marker of the controller's in a comment or a pull request body.
const markerStart = "<!-- kfactory:"

// FeatureHeadMarker is the line that names head in the pull request of a feature branch.
func FeatureHeadMarker(head string) string { return markerStart + "feature-head " + head + " -->" }

// FeatureHead is the commit named in a pull request body's marker, "" without one.
func FeatureHead(body string) string {
	m := featureHeadRE.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

var descriptionRE = regexp.MustCompile(`(?m)^<!-- kfactory:description ([0-9a-f]{16}) -->$`)

// descriptionMarker is the line in the author's pull request that tells the write path's own body
// from one a person edited: a hash of everything else in the body.
func descriptionMarker(description string, issue int) string {
	return fmt.Sprintf("%sdescription %s -->", markerStart, bodyHash(fmt.Sprintf("%s\n\nCloses #%d", description, issue)))
}

// bodyHash ignores line ends and blank space around and between the parts, which GitHub's editor changes.
func bodyHash(text string) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(text), " ")))
	return hex.EncodeToString(sum[:])[:16]
}

// ownBody says whether a pull request's body is still exactly what the write path wrote.
func ownBody(body string, issue int) bool {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	m := descriptionRE.FindStringSubmatchIndex(body)
	return m != nil && body[m[2]:m[3]] == bodyHash(body[:m[0]]+"\n"+body[m[1]:]) &&
		strings.HasSuffix(strings.TrimSpace(body), fmt.Sprintf("Closes #%d", issue))
}

// featureHead is FeatureHead of a pull request as GitHub gives it, "" for nil.
func featureHead(pr map[string]any) string { return FeatureHead(Str(pr["body"])) }

// branchLastRound is the newest round on the branch, looking no further back than the commit since.
func branchLastRound(gh GitHub, repo, baseBranch, head, since string) (int, error) {
	status, data, err := gh("GET", fmt.Sprintf("/repos/%s/compare/%s...%s", repo, q(baseBranch), head), nil)
	if err != nil {
		return 0, err
	}
	data, err = ok(status, data, "comparing the branch with its base")
	if err != nil {
		return 0, err
	}
	last := lastComparedRound(data, since)
	if since != "" {
		last = max(last, 1) // a feature branch's pull request is round 1 as its sub-issues left it
	}
	return last, nil
}

func lastComparedRound(data any, since string) int {
	commits := List(Get(data, "commits"))
	for i := len(commits) - 1; i >= 0; i-- { // GitHub lists oldest first
		if since != "" && Get(commits[i], "sha") == since {
			break
		}
		if n := LastRound(Str(Get(Get(commits[i], "commit"), "message"))); n != 0 {
			return n
		}
	}
	return 0
}

func size(v any) (int64, bool) {
	n, isInt := Int(v)
	if !isInt || n < 0 {
		return 0, false
	}
	return n, true
}

// headBlobs gives, per path, the blob sha on the commit, "tree" or another type for a non-file,
// and no entry when the path is absent. sizes gets the blob sizes GitHub gave.
func headBlobs(gh GitHub, repo, head string, paths []string, sizes map[string]int64) (map[string]string, error) {
	status, data, err := gh("GET", fmt.Sprintf("/repos/%s/git/commits/%s", repo, head), nil)
	if err != nil {
		return nil, err
	}
	data, err = ok(status, data, "reading the branch head")
	if err != nil {
		return nil, err
	}
	treeSHA, err := Path(data, "tree", "sha")
	if err != nil {
		return nil, err
	}
	status, data, err = gh("GET", fmt.Sprintf("/repos/%s/git/trees/%s?recursive=1", repo, Text(treeSHA)), nil)
	if err != nil {
		return nil, err
	}
	data, err = ok(status, data, "reading the branch head's tree")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if !Truthy(Get(data, "truncated")) {
		entries := map[string]any{}
		for _, e := range List(Get(data, "tree")) {
			p, err := Index(e, "path")
			if err != nil {
				return nil, err
			}
			entries[Text(p)] = e
		}
		for _, p := range paths {
			e, found := entries[p]
			if !found {
				continue
			}
			if Get(e, "type") == "blob" {
				sha, err := Index(e, "sha")
				if err != nil {
					return nil, err
				}
				out[p] = Text(sha)
				if n, isSize := size(Get(e, "size")); isSize {
					sizes[p] = n
				}
			} else if t, has := e.(map[string]any)["type"]; has {
				out[p] = Text(t)
			} else {
				out[p] = "tree"
			}
		}
		return out, nil
	}
	for _, p := range paths { // a huge tree: ask for each path
		status, data, err := gh("GET", fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, q(p), head), nil)
		if err != nil {
			return nil, err
		}
		if status == 404 {
			continue
		}
		data, err = ok(status, data, "reading "+p)
		if err != nil {
			return nil, err
		}
		if m, isMap := data.(map[string]any); isMap && m["type"] == "file" {
			out[p] = Text(m["sha"])
			if n, isSize := size(m["size"]); isSize {
				sizes[p] = n
			}
		} else {
			out[p] = "tree"
		}
	}
	return out, nil
}

// pullRequest is the open pull request from branch (or nil), and whether a closed one exists.
func pullRequest(gh GitHub, repo, branch string) (map[string]any, bool, error) {
	owner, _, _ := strings.Cut(repo, "/")
	status, data, err := gh("GET", fmt.Sprintf("/repos/%s/pulls?state=all&per_page=100&head=%s", repo,
		Quote(owner+":"+branch, "")), nil)
	if err != nil {
		return nil, false, err
	}
	data, err = ok(status, data, "listing pull requests")
	if err != nil {
		return nil, false, err
	}
	var prs []map[string]any
	for _, p := range List(data) {
		m, _ := p.(map[string]any)
		if m != nil && Get(m["head"], "ref") == branch {
			prs = append(prs, m)
		}
	}
	for _, p := range prs {
		if p["state"] == "open" {
			return p, false, nil
		}
	}
	return nil, len(prs) > 0, nil
}

const mutation = `mutation($input: CreateCommitOnBranchInput!) {
  createCommitOnBranch(input: $input) { commit { oid url } }
}`

var movedRE = regexp.MustCompile(`(?i)expected|head|oid|stale|moved`)

type addition struct {
	path    string
	content []byte
}

func commit(gh GitHub, repo, branch, head, headline, body string, additions []addition, deletions []string) (string, error) {
	adds := []any{}
	for _, a := range additions {
		adds = append(adds, Obj{{"path", a.path}, {"contents", base64.StdEncoding.EncodeToString(a.content)}})
	}
	dels := []any{}
	for _, p := range deletions {
		dels = append(dels, Obj{{"path", p}})
	}
	variables := Obj{{"input", Obj{
		{"branch", Obj{{"repositoryNameWithOwner", repo}, {"branchName", branch}}},
		{"expectedHeadOid", head},
		{"message", Obj{{"headline", headline}, {"body", body}}},
		{"fileChanges", Obj{{"additions", adds}, {"deletions", dels}}},
	}}}
	status, data, err := gh("POST", "/graphql", Obj{{"query", mutation}, {"variables", variables}})
	if err != nil {
		return "", err
	}
	m, _ := data.(map[string]any)
	errors := List(m["errors"])
	oid := Get(Get(Get(m["data"], "createCommitOnBranch"), "commit"), "oid")
	if status == 200 && len(errors) == 0 && Truthy(oid) {
		return Text(oid), nil
	}
	var msgs []string
	for _, e := range errors {
		if em, isMap := e.(map[string]any); isMap {
			if v, has := em["message"]; has {
				msgs = append(msgs, Text(v))
			} else {
				msgs = append(msgs, "")
			}
		}
	}
	text := Runes(strings.Join(msgs, " "), 400)
	if movedRE.MatchString(text) && strings.Contains(strings.ToLower(text), "branch") {
		return "", &WriteError{Status: 409, Message: "the branch moved while the commit was being made; nothing was committed. " +
			"Run the submit helper again."}
	}
	detail := text
	if detail == "" {
		if v, has := m["message"]; has {
			detail = Text(v)
		}
	}
	return "", &WriteError{Status: 502, Message: strings.TrimSpace(fmt.Sprintf("GitHub refused the commit (%d): %s", status, detail))}
}
