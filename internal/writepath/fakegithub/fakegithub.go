// Package fakegithub is an in-memory GitHub (REST and the createCommitOnBranch mutation) for the
// write path, server and submit.sh tests: commits with whole trees, refs, pull requests, statuses,
// reviews, issue comments and labels, GitHub Actions jobs and their logs. It is only as faithful
// to GitHub as those tests need: it has not been checked against GitHub itself.
package fakegithub

import (
	"archive/tar"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/paurosello/kfactory/internal/writepath"
)

// Repo and Branch are the names the tests use.
const (
	Repo   = "acme/shop"
	Branch = "kfactory/issue-7"
)

// Commit is one commit of the model: the whole tree, the message and the parents.
type Commit struct {
	Tree    map[string][]byte
	Message string
	Parents []string
}

// Call is one recorded request.
type Call struct {
	Token, Method, Path string
	Body                any // as decoded from JSON, nil for none
}

// Route is a fixed answer for one (method, path).
type Route func(body any) (int, any)

// FakeGitHub is the model. Lock Mu around direct changes while a server is running.
type FakeGitHub struct {
	Mu             sync.Mutex
	Repo           string
	Commits        map[string]*Commit
	Refs           map[string]string
	Pulls          []map[string]any
	Statuses       map[string][]map[string]any // sha -> statuses, newest first
	Reviews        map[int][]map[string]any    // pull request number -> reviews
	ReviewComments map[int][]map[string]any    // review id -> comments
	IssueComments  map[int][]map[string]any    // issue number -> comments
	IssueLabels    map[int][]string
	Jobs           map[int]map[string]any // GitHub Actions job id -> job (its steps)
	JobLogs        map[int]string         // GitHub Actions job id -> its log, as plain text
	Routes         map[[2]string]Route
	Calls          []Call
	TruncateTrees  bool
	BeforeGraphQL  func()
	nextID         int
}

// DefaultFiles is the tree of the default branch's first commit.
func DefaultFiles() map[string][]byte {
	return map[string][]byte{"README.md": []byte("hello\n"), "old.txt": []byte("old\n"), "app/main.py": []byte("print(1)\n")}
}

// New makes a repository whose main branch holds files (DefaultFiles when nil).
func New(repo string, files map[string][]byte) *FakeGitHub {
	if files == nil {
		files = DefaultFiles()
	}
	g := &FakeGitHub{Repo: repo, Commits: map[string]*Commit{}, Refs: map[string]string{},
		Statuses: map[string][]map[string]any{}, Reviews: map[int][]map[string]any{},
		ReviewComments: map[int][]map[string]any{}, IssueComments: map[int][]map[string]any{},
		IssueLabels: map[int][]string{}, Jobs: map[int]map[string]any{}, JobLogs: map[int]string{}, Routes: map[[2]string]Route{}, nextID: 1000}
	g.Refs["main"] = g.MakeCommit(files, "initial", nil)
	return g
}

// Blob is git's blob sha of content.
func Blob(content []byte) string { return writepath.GitBlobSHA(content) }

// MakeCommit adds a commit and returns its sha.
func (g *FakeGitHub) MakeCommit(tree map[string][]byte, message string, parents []string) string {
	keys := make([]string, 0, len(tree))
	for k := range tree {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha1.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%q:%s;", k, hex.EncodeToString(tree[k]))
	}
	fmt.Fprintf(h, "|%q|%q", message, parents)
	sha := hex.EncodeToString(h.Sum(nil))
	cp := map[string][]byte{}
	for k, v := range tree {
		cp[k] = v
	}
	g.Commits[sha] = &Commit{Tree: cp, Message: message, Parents: append([]string{}, parents...)}
	return sha
}

// CommitOn commits changes and deletions on branch and returns the new head.
func (g *FakeGitHub) CommitOn(branch string, changes map[string][]byte, message string, deletions ...string) string {
	head := g.Refs[branch]
	tree := map[string][]byte{}
	for k, v := range g.Commits[head].Tree {
		tree[k] = v
	}
	for k, v := range changes {
		tree[k] = v
	}
	for _, p := range deletions {
		delete(tree, p)
	}
	g.Refs[branch] = g.MakeCommit(tree, message, []string{head})
	return g.Refs[branch]
}

// MergeInto is what update-branch does: a merge commit without a trailer on the branch head.
func (g *FakeGitHub) MergeInto(branch, other, message string) string {
	head := g.Refs[branch]
	tree := map[string][]byte{}
	for k, v := range g.Commits[g.Refs[other]].Tree {
		tree[k] = v
	}
	for k, v := range g.Commits[head].Tree {
		tree[k] = v
	}
	g.Refs[branch] = g.MakeCommit(tree, message, []string{head, g.Refs[other]})
	return g.Refs[branch]
}

// TreeOf is the tree of a ref or a commit sha.
func (g *FakeGitHub) TreeOf(ref string) map[string][]byte {
	if sha, isRef := g.Refs[ref]; isRef {
		ref = sha
	}
	return g.Commits[ref].Tree
}

func (g *FakeGitHub) ancestors(sha string) map[string]bool {
	seen := map[string]bool{}
	todo := []string{sha}
	for len(todo) > 0 {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[s] {
			continue
		}
		seen[s] = true
		if c := g.Commits[s]; c != nil {
			todo = append(todo, c.Parents...)
		}
	}
	return seen
}

// AddPR adds an open (or other state) pull request from Branch and returns it.
func (g *FakeGitHub) AddPR(number int, state string, draft bool) map[string]any {
	head, has := g.Refs[Branch]
	if !has {
		head = g.Refs["main"]
	}
	pr := map[string]any{"number": number, "state": state, "draft": draft, "title": "t", "body": "b",
		"html_url": fmt.Sprintf("https://github.example/%s/pull/%d", g.Repo, number),
		"user":     map[string]any{"login": "kfactory-author[bot]"},
		"head":     map[string]any{"ref": Branch, "sha": head},
		"base":     map[string]any{"ref": "main", "repo": map[string]any{"default_branch": "main"}}}
	g.Pulls = append(g.Pulls, pr)
	return pr
}

func (g *FakeGitHub) newID() int {
	g.nextID++
	return g.nextID
}

// GraphQLCalls are the recorded calls to /graphql.
func (g *FakeGitHub) GraphQLCalls() []Call {
	g.Mu.Lock()
	defer g.Mu.Unlock()
	var out []Call
	for _, c := range g.Calls {
		if c.Path == "/graphql" {
			out = append(out, c)
		}
	}
	return out
}

// CallsSnapshot is a copy of the recorded calls.
func (g *FakeGitHub) CallsSnapshot() []Call {
	g.Mu.Lock()
	defer g.Mu.Unlock()
	return append([]Call{}, g.Calls...)
}

// GitHub is the function the write path takes, with the token "tok".
func (g *FakeGitHub) GitHub() writepath.GitHub {
	return func(method, path string, body any) (int, any, error) {
		return g.Request("tok", method, path, body)
	}
}

// wire sends v through JSON and back, as a real answer or request would travel.
func wire(v any) any {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	out, err := writepath.Decode(raw)
	if err != nil {
		panic(err)
	}
	return out
}

func m(v any) map[string]any {
	x, _ := v.(map[string]any)
	return x
}

func page(q url.Values) int {
	n, err := strconv.Atoi(q.Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func pageOf(items []map[string]any, p int) []map[string]any {
	lo, hi := (p-1)*100, p*100
	if lo > len(items) {
		lo = len(items)
	}
	if hi > len(items) {
		hi = len(items)
	}
	return append([]map[string]any{}, items[lo:hi]...)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// Request answers one call; every call is recorded.
func (g *FakeGitHub) Request(token, method, path string, body any) (int, any, error) {
	g.Mu.Lock()
	defer g.Mu.Unlock()
	body = wire(body)
	g.Calls = append(g.Calls, Call{token, method, path, body})
	if r, has := g.Routes[[2]string{method, path}]; has {
		g.Mu.Unlock()
		status, data := r(body)
		g.Mu.Lock()
		return status, wire(data), nil
	}
	if path == "/graphql" {
		status, data := g.graphql(m(body))
		return status, wire(data), nil
	}
	status, data := g.rest(method, path, body)
	return status, wire(data), nil
}

func notFound() (int, any) { return 404, map[string]any{"message": "Not Found"} }

func (g *FakeGitHub) refresh(pr map[string]any) {
	head := m(pr["head"])
	if sha, has := g.Refs[head["ref"].(string)]; has {
		head["sha"] = sha
	}
}

func (g *FakeGitHub) rest(method, rawPath string, body any) (int, any) {
	u, err := url.Parse(rawPath)
	if err != nil {
		return notFound()
	}
	q := u.Query()
	p := u.Path // url.Parse unquotes the path
	pre := "/repos/" + g.Repo
	if !strings.HasPrefix(p, pre) {
		return notFound()
	}
	p = p[len(pre):]
	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	switch {
	case method == "GET" && p == "":
		return 200, map[string]any{"full_name": g.Repo, "default_branch": "main"}
	case method == "GET" && strings.HasPrefix(p, "/git/ref/heads/"):
		b := p[len("/git/ref/heads/"):]
		sha, has := g.Refs[b]
		if !has {
			return notFound()
		}
		return 200, map[string]any{"ref": "refs/heads/" + b, "object": map[string]any{"type": "commit", "sha": sha}}
	case method == "POST" && p == "/git/refs":
		b := strings.TrimPrefix(m(body)["ref"].(string), "refs/heads/")
		if _, has := g.Refs[b]; has {
			return 422, map[string]any{"message": "Reference already exists"}
		}
		g.Refs[b] = m(body)["sha"].(string)
		return 201, map[string]any{"ref": m(body)["ref"], "object": map[string]any{"sha": m(body)["sha"]}}
	case method == "GET" && strings.HasPrefix(p, "/git/commits/"):
		sha := p[len("/git/commits/"):]
		c := g.Commits[sha]
		if c == nil {
			return notFound()
		}
		return 200, map[string]any{"sha": sha, "message": c.Message, "tree": map[string]any{"sha": sha}}
	case method == "GET" && strings.HasPrefix(p, "/git/trees/"):
		sha := p[len("/git/trees/"):]
		if g.Commits[sha] == nil {
			return notFound()
		}
		tree := g.Commits[sha].Tree
		paths := make([]string, 0, len(tree))
		for fp := range tree {
			paths = append(paths, fp)
		}
		sort.Strings(paths)
		entries := []any{}
		dirs := map[string]bool{}
		for _, fp := range paths {
			content := tree[fp]
			entries = append(entries, map[string]any{"path": fp, "type": "blob", "mode": "100644", "sha": Blob(content),
				"size": len(content)})
			parts := strings.Split(fp, "/")
			for i := 1; i < len(parts); i++ {
				dirs[strings.Join(parts[:i], "/")] = true
			}
		}
		dl := make([]string, 0, len(dirs))
		for d := range dirs {
			dl = append(dl, d)
		}
		sort.Strings(dl)
		for _, d := range dl {
			entries = append(entries, map[string]any{"path": d, "type": "tree", "mode": "040000", "sha": strings.Repeat("0", 40)})
		}
		if g.TruncateTrees {
			return 200, map[string]any{"sha": "x", "tree": entries[:min(1, len(entries))], "truncated": true}
		}
		return 200, map[string]any{"sha": "x", "tree": entries, "truncated": false}
	case method == "GET" && strings.HasPrefix(p, "/contents/"):
		fp := p[len("/contents/"):]
		ref := q.Get("ref")
		if ref == "" {
			ref = "main"
		}
		tree := g.TreeOf(ref)
		if content, has := tree[fp]; has {
			return 200, map[string]any{"type": "file", "path": fp, "sha": Blob(content), "size": len(content),
				"encoding": "base64", "content": base64.StdEncoding.EncodeToString(content)}
		}
		for k := range tree {
			if strings.HasPrefix(k, fp+"/") {
				return 200, []any{map[string]any{"type": "file"}}
			}
		}
		return notFound()
	case method == "GET" && strings.HasPrefix(p, "/git/blobs/"):
		sha := p[len("/git/blobs/"):]
		for _, c := range g.Commits {
			for _, content := range c.Tree {
				if Blob(content) == sha {
					return 200, map[string]any{"sha": sha, "size": len(content), "encoding": "base64",
						"content": encodebytes(content)}
				}
			}
		}
		return notFound()
	case method == "GET" && strings.HasPrefix(p, "/compare/"):
		a, b, _ := strings.Cut(p[len("/compare/"):], "...")
		if s, has := g.Refs[a]; has {
			a = s
		}
		if s, has := g.Refs[b]; has {
			b = s
		}
		baseAnc := g.ancestors(a)
		ahead := map[string]bool{}
		for s := range g.ancestors(b) {
			if !baseAnc[s] {
				ahead[s] = true
			}
		}
		var order []string
		todo := []string{b}
		inOrder := map[string]bool{}
		for len(todo) > 0 {
			s := todo[0]
			todo = todo[1:]
			if ahead[s] && !inOrder[s] {
				order = append(order, s)
				inOrder[s] = true
				todo = append(todo, g.Commits[s].Parents...)
			}
		}
		for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
			order[i], order[j] = order[j], order[i]
		}
		status := "diverged"
		if g.ancestors(b)[a] && len(order) > 0 {
			status = "ahead"
		} else if a == b {
			status = "identical"
		}
		commits := []any{}
		for _, s := range order {
			commits = append(commits, map[string]any{"sha": s, "commit": map[string]any{"message": g.Commits[s].Message}})
		}
		return 200, map[string]any{"status": status, "ahead_by": len(order), "commits": commits}
	case method == "GET" && p == "/pulls":
		head := q.Get("head")
		ref, hasRef := "", false
		if _, r, cut := strings.Cut(head, ":"); cut {
			ref, hasRef = r, true
		}
		state := q.Get("state")
		if state == "" {
			state = "open"
		}
		out := []any{}
		for _, pr := range g.Pulls {
			if (!hasRef || m(pr["head"])["ref"] == ref) && (state == "all" || pr["state"] == state) {
				g.refresh(pr)
				out = append(out, pr)
			}
		}
		return 200, out
	case method == "POST" && p == "/pulls":
		b := m(body)
		n := 40 + len(g.Pulls)
		draft, _ := b["draft"].(bool)
		pr := map[string]any{"number": n, "state": "open", "draft": draft, "title": b["title"], "body": b["body"],
			"html_url": fmt.Sprintf("https://github.example/%s/pull/%d", g.Repo, n),
			"user":     map[string]any{"login": "kfactory-author[bot]"},
			"head":     map[string]any{"ref": b["head"], "sha": g.Refs[b["head"].(string)]},
			"base":     map[string]any{"ref": b["base"], "repo": map[string]any{"default_branch": "main"}}}
		g.Pulls = append(g.Pulls, pr)
		return 201, pr
	case method == "GET" && len(segs) == 2 && segs[0] == "pulls":
		n := atoi(segs[1])
		for _, pr := range g.Pulls {
			if writepath.Text(wire(pr["number"])) == strconv.Itoa(n) {
				g.refresh(pr)
				return 200, pr
			}
		}
		return notFound()
	case method == "PATCH" && len(segs) == 2 && segs[0] == "pulls":
		for _, pr := range g.Pulls {
			if writepath.Text(wire(pr["number"])) == segs[1] {
				for k, v := range m(body) {
					pr[k] = v
				}
				return 200, pr
			}
		}
		return notFound()
	case method == "POST" && strings.HasPrefix(p, "/statuses/"):
		sha := p[len("/statuses/"):]
		st := map[string]any{}
		for k, v := range m(body) {
			st[k] = v
		}
		g.Statuses[sha] = append([]map[string]any{st}, g.Statuses[sha]...)
		return 201, st
	case method == "GET" && strings.HasPrefix(p, "/commits/") && strings.HasSuffix(p, "/statuses"):
		sha := strings.TrimSuffix(p[len("/commits/"):], "/statuses")
		return 200, pageOf(g.Statuses[sha], page(q))
	case method == "GET" && len(segs) == 3 && segs[0] == "pulls" && segs[2] == "reviews":
		return 200, pageOf(g.Reviews[atoi(segs[1])], page(q))
	case method == "POST" && len(segs) == 3 && segs[0] == "pulls" && segs[2] == "reviews":
		n := atoi(segs[1])
		rid := g.newID()
		b := m(body)
		review := map[string]any{"id": rid, "state": "COMMENTED", "body": b["body"], "commit_id": b["commit_id"],
			"user": map[string]any{"login": "kfactory-review[bot]"}, "html_url": fmt.Sprintf("https://github.example/r/%d", rid)}
		g.Reviews[n] = append(g.Reviews[n], review)
		var cs []map[string]any
		for _, c := range writepath.List(b["comments"]) {
			cc := map[string]any{}
			for k, v := range m(c) {
				cc[k] = v
			}
			cc["pull_request_review_id"] = rid
			cs = append(cs, cc)
		}
		g.ReviewComments[rid] = cs
		return 200, review
	case method == "GET" && len(segs) == 5 && segs[0] == "pulls" && segs[2] == "reviews" && segs[4] == "comments":
		return 200, append([]map[string]any{}, g.ReviewComments[atoi(segs[3])]...)
	case method == "GET" && len(segs) == 3 && segs[0] == "pulls" && segs[2] == "comments":
		var out []map[string]any
		ids := make([]int, 0, len(g.ReviewComments))
		for id := range g.ReviewComments {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			out = append(out, g.ReviewComments[id]...)
		}
		if page(q) != 1 {
			out = nil
		}
		return 200, append([]map[string]any{}, out...)
	case method == "POST" && len(segs) == 3 && segs[0] == "issues" && segs[2] == "comments":
		n := atoi(segs[1])
		c := map[string]any{"id": g.newID(), "body": m(body)["body"], "user": map[string]any{"login": "kfactory-author[bot]"},
			"html_url": fmt.Sprintf("https://github.example/c/%d", n)}
		g.IssueComments[n] = append(g.IssueComments[n], c)
		return 201, c
	case method == "GET" && len(segs) == 3 && segs[0] == "issues" && segs[2] == "comments":
		return 200, pageOf(g.IssueComments[atoi(segs[1])], page(q))
	case method == "GET" && len(segs) == 3 && segs[0] == "issues" && segs[2] == "labels":
		out := []any{}
		for _, l := range g.IssueLabels[atoi(segs[1])] {
			out = append(out, map[string]any{"name": l})
		}
		return 200, out
	case method == "POST" && len(segs) == 3 && segs[0] == "issues" && segs[2] == "labels":
		n := atoi(segs[1])
		for _, l := range writepath.List(m(body)["labels"]) {
			g.IssueLabels[n] = append(g.IssueLabels[n], l.(string))
		}
		out := []any{}
		for _, l := range g.IssueLabels[n] {
			out = append(out, map[string]any{"name": l})
		}
		return 200, out
	case method == "GET" && len(segs) == 3 && segs[0] == "actions" && segs[1] == "jobs":
		if job, has := g.Jobs[atoi(segs[2])]; has {
			return 200, job
		}
		return notFound()
	case method == "GET" && len(segs) == 4 && segs[0] == "actions" && segs[1] == "jobs" && segs[3] == "logs":
		// GitHub answers 302 to the plain-text log; the server's client follows it.
		if text, has := g.JobLogs[atoi(segs[2])]; has {
			return 200, text
		}
		return notFound()
	}
	return 404, map[string]any{"message": fmt.Sprintf("fake has no route for %s %s", method, rawPath)}
}

// encodebytes is base64 in lines of 76 characters a line, each line ending in "\n".
func encodebytes(b []byte) string {
	s := base64.StdEncoding.EncodeToString(b)
	var out strings.Builder
	for i := 0; i < len(s); i += 76 {
		out.WriteString(s[i:min(i+76, len(s))])
		out.WriteByte('\n')
	}
	return out.String()
}

func (g *FakeGitHub) graphql(body map[string]any) (int, any) {
	if g.BeforeGraphQL != nil {
		g.Mu.Unlock()
		g.BeforeGraphQL()
		g.Mu.Lock()
	}
	inp := m(m(body["variables"])["input"])
	b := m(inp["branch"])
	branch, _ := b["branchName"].(string)
	head, has := g.Refs[branch]
	if b["repositoryNameWithOwner"] != g.Repo || !has {
		return 200, map[string]any{"data": nil, "errors": []any{map[string]any{"message": "Could not resolve to a Ref"}}}
	}
	if inp["expectedHeadOid"] != head {
		return 200, map[string]any{"data": nil, "errors": []any{map[string]any{"message": fmt.Sprintf(
			"Expected branch to point to %q but it did not. Pull and try again.", inp["expectedHeadOid"])}}}
	}
	tree := map[string][]byte{}
	for k, v := range g.Commits[head].Tree {
		tree[k] = v
	}
	fc := m(inp["fileChanges"])
	for _, d := range writepath.List(fc["deletions"]) {
		p := m(d)["path"].(string)
		if _, has := tree[p]; !has {
			return 200, map[string]any{"data": nil, "errors": []any{map[string]any{"message": "A path was requested for deletion which does not exist"}}}
		}
		delete(tree, p)
	}
	for _, a := range writepath.List(fc["additions"]) {
		content, err := base64.StdEncoding.DecodeString(m(a)["contents"].(string))
		if err != nil {
			return 200, map[string]any{"data": nil, "errors": []any{map[string]any{"message": "bad base64"}}}
		}
		tree[m(a)["path"].(string)] = content
	}
	msg := m(inp["message"])
	text := msg["headline"].(string)
	if bd, _ := msg["body"].(string); bd != "" {
		text += "\n\n" + bd
	}
	sha := g.MakeCommit(tree, text, []string{head})
	g.Refs[branch] = sha
	return 200, map[string]any{"data": map[string]any{"createCommitOnBranch": map[string]any{"commit": map[string]any{"oid": sha, "url": "u"}}}}
}

// File is one files/<path> member of a submit tar.
type File struct {
	Path    string
	Content []byte
}

// TarSpec describes a submit tar for MakeTar. Zero values give its
// defaults: title "Fix the thing", description "It is fixed.\n".
type TarSpec struct {
	Title       string
	Description *string
	Files       []File
	Deleted     []string
	Base        []File // Path and, in Content, the blob sha
	Extra       []func(*tar.Writer)
	RawTitle    []byte
	Prefix      string
}

// Desc is a helper for TarSpec.Description.
func Desc(s string) *string { return &s }

// Add writes one regular member.
func Add(tw *tar.Writer, name string, data []byte) {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		panic(err)
	}
	if _, err := tw.Write(data); err != nil {
		panic(err)
	}
}

// MakeTar builds the tar.
func MakeTar(s TarSpec) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	title := s.Title
	if title == "" {
		title = "Fix the thing"
	}
	desc := "It is fixed.\n"
	if s.Description != nil {
		desc = *s.Description
	}
	raw := []byte(title + "\n")
	if s.RawTitle != nil {
		raw = s.RawTitle
	}
	Add(tw, s.Prefix+".kfactory-submit/title", raw)
	Add(tw, s.Prefix+".kfactory-submit/description", []byte(desc))
	var del, base strings.Builder
	for _, p := range s.Deleted {
		del.WriteString(p + "\n")
	}
	for _, b := range s.Base {
		base.WriteString(string(b.Content) + "\t" + b.Path + "\n")
	}
	Add(tw, s.Prefix+".kfactory-submit/deleted", []byte(del.String()))
	Add(tw, s.Prefix+".kfactory-submit/base", []byte(base.String()))
	for _, f := range s.Files {
		Add(tw, s.Prefix+"files/"+f.Path, f.Content)
	}
	for _, fn := range s.Extra {
		fn(tw)
	}
	if err := tw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// B is a base entry: the blob sha of content for path.
func B(path string, content []byte) File { return File{path, []byte(Blob(content))} }

// F is a files/ entry.
func F(path, content string) File { return File{path, []byte(content)} }
