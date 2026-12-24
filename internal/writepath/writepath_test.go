package writepath_test

// The write path against the in-memory GitHub of package fakegithub.

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/writepath"
	fg "github.com/paurosello/kfactory/internal/writepath/fakegithub"
)

const (
	repo   = fg.Repo
	issue  = 7
	branch = fg.Branch
)

func blob(b []byte) string { return fg.Blob(b) }

func protected(p string) bool { return strings.HasPrefix(p, ".kfactory/") || p == "Dockerfile" }

type harness struct {
	t        *testing.T
	gh       *fg.FakeGitHub
	mainHead string
}

func newHarness(t *testing.T) *harness {
	gh := fg.New(repo, nil)
	return &harness{t: t, gh: gh, mainHead: gh.Refs["main"]}
}

func (h *harness) limits(mod func(*writepath.Limits)) writepath.Limits {
	lim := writepath.DefaultLimits()
	lim.IsProtected = protected
	lim.Forbidden = []string{"svc.cluster.local"}
	if mod != nil {
		mod(&lim)
	}
	return lim
}

func rnd(n int) *int { return &n }

func (h *harness) apply(tarBytes []byte, round *int, mod func(*writepath.Limits)) (writepath.Obj, error) {
	return writepath.Apply(h.gh.GitHub(), repo, issue, branch, "main", round, tarBytes, h.limits(mod))
}

func (h *harness) mustApply(tarBytes []byte, round *int) writepath.Obj {
	h.t.Helper()
	ans, err := h.apply(tarBytes, round, nil)
	if err != nil {
		h.t.Fatalf("apply: %v", err)
	}
	return ans
}

func copyRefs(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// refused checks the refusal status and that nothing was written.
func (h *harness) refused(tarBytes []byte, status int, round *int, mod func(*writepath.Limits)) *writepath.WriteError {
	h.t.Helper()
	before, commits, pulls := copyRefs(h.gh.Refs), len(h.gh.GraphQLCalls()), len(h.gh.Pulls)
	_, err := h.apply(tarBytes, round, mod)
	var we *writepath.WriteError
	if !errors.As(err, &we) {
		h.t.Fatalf("want a WriteError %d, got %v", status, err)
	}
	if we.Status != status {
		h.t.Fatalf("status %d, want %d: %s", we.Status, status, we.Message)
	}
	if !reflect.DeepEqual(h.gh.Refs, before) {
		h.t.Fatalf("a refusal must not write")
	}
	if len(h.gh.GraphQLCalls()) != commits || len(h.gh.Pulls) != pulls {
		h.t.Fatalf("a refusal must not commit or open a pull request")
	}
	return we
}

func (h *harness) round1() writepath.Obj {
	h.t.Helper()
	return h.mustApply(fg.MakeTar(fg.TarSpec{
		Files:   []fg.File{fg.F("docs/a b.md", "new doc\n"), fg.F("README.md", "hello world\n"), fg.F("Dockerfile", "FROM x\n")},
		Deleted: []string{"old.txt"},
		Base:    []fg.File{fg.B("README.md", []byte("hello\n")), fg.B("old.txt", []byte("old\n"))},
	}), rnd(1))
}

func get(o writepath.Obj, k string) any {
	v, _ := o.Get(k)
	return v
}

func keys(o writepath.Obj) []string {
	var out []string
	for _, kv := range o {
		out = append(out, kv.K)
	}
	return out
}

func asInt(t *testing.T, v any) int {
	t.Helper()
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			t.Fatalf("not an int: %v", v)
		}
		return int(n)
	}
	t.Fatalf("not an int: %#v", v)
	return 0
}

func eq(t *testing.T, got, want any, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v, want %#v", what, got, want)
	}
}

func TestBlobSHAMatchesGit(t *testing.T) {
	eq(t, writepath.GitBlobSHA(nil), "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391", "empty")
	eq(t, writepath.GitBlobSHA([]byte("hello\n")), "ce013625030ba8dba906f756967f9e9ca394464a", "hello")
}

func TestRound1CreatesBranchCommitAndDraftPR(t *testing.T) {
	h := newHarness(t)
	ans := h.round1()
	eq(t, keys(ans), []string{"commit", "pull_request", "round", "changed", "protected"}, "keys")
	eq(t, get(ans, "round"), 1, "round")
	eq(t, get(ans, "changed"), true, "changed")
	eq(t, get(ans, "protected"), []string{"Dockerfile"}, "protected")
	head := h.gh.Refs[branch]
	eq(t, get(ans, "commit"), head, "commit")
	c := h.gh.Commits[head]
	eq(t, c.Parents, []string{h.mainHead}, "parents")
	eq(t, c.Message, "Fix the thing\n\nKfactory-Round: 1", "message")
	eq(t, string(c.Tree["docs/a b.md"]), "new doc\n", "new file")
	eq(t, string(c.Tree["README.md"]), "hello world\n", "modified file")
	if _, has := c.Tree["old.txt"]; has {
		t.Fatal("old.txt not deleted")
	}
	calls := h.gh.GraphQLCalls()
	eq(t, len(calls), 1, "graphql calls")
	inp := calls[0].Body.(map[string]any)["variables"].(map[string]any)["input"].(map[string]any)
	eq(t, inp["expectedHeadOid"], h.mainHead, "expectedHeadOid")
	eq(t, inp["branch"], map[string]any{"repositoryNameWithOwner": repo, "branchName": branch}, "branch")
	eq(t, inp["message"], map[string]any{"headline": "Fix the thing", "body": "Kfactory-Round: 1"}, "message")
	eq(t, len(h.gh.Pulls), 1, "pulls")
	pr := h.gh.Pulls[0]
	eq(t, pr["draft"], true, "draft")
	eq(t, pr["head"].(map[string]any)["ref"], branch, "head ref")
	eq(t, pr["base"].(map[string]any)["ref"], "main", "base ref")
	body := pr["body"].(string)
	if !strings.HasSuffix(body, "Closes #7") || !strings.HasPrefix(body, "It is fixed.") {
		t.Fatalf("body %q", body)
	}
	eq(t, asInt(t, get(get(ans, "pull_request").(writepath.Obj), "number")), pr["number"], "pr number")
	eq(t, h.gh.Refs["main"], h.mainHead, "main untouched")
}

func TestRound2CommitsOnBranchWithoutNewPR(t *testing.T) {
	h := newHarness(t)
	h.round1()
	ans := h.mustApply(fg.MakeTar(fg.TarSpec{Title: "Address review", Files: []fg.File{fg.F("README.md", "hello again\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), nil)
	eq(t, get(ans, "round"), 2, "round from the trailer")
	eq(t, len(h.gh.Pulls), 1, "pulls")
	eq(t, h.gh.Commits[h.gh.Refs[branch]].Message, "Address review\n\nKfactory-Round: 2", "message")
	eq(t, get(ans, "protected"), []string{}, "protected")
}

// The pull request shows the newest round's description, until a person edits it.
func TestLaterRoundsUpdateTheDescription(t *testing.T) {
	const path = "/repos/" + repo + "/pulls/40"
	round := func(h *harness, n int, description string) writepath.Obj {
		h.t.Helper()
		return h.mustApply(fg.MakeTar(fg.TarSpec{Description: &description, Files: []fg.File{fg.F("notes.md", fmt.Sprintf("v%d\n", n))},
			Base: base(n)}), rnd(n))
	}
	start := func(t *testing.T) (*harness, map[string]any) {
		h := newHarness(t)
		round(h, 1, "Uses A.\n")
		return h, h.gh.Pulls[0]
	}
	shows := func(t *testing.T, pr map[string]any, description string) {
		t.Helper()
		body := pr["body"].(string)
		if !strings.HasPrefix(body, description+"\n\n<!-- kfactory:description ") || !strings.HasSuffix(body, " -->\n\nCloses #7") {
			t.Errorf("body %q", body)
		}
	}

	t.Run("every round", func(t *testing.T) {
		h, pr := start(t)
		shows(t, pr, "Uses A.")
		for n, text := range []string{"Uses B.", "Uses C.\n\n    indented"} {
			ans := round(h, n+2, text)
			shows(t, pr, text)
			eq(t, get(ans, "note"), nil, "note")
		}
		eq(t, pr["title"], "Fix the thing", "title")
	})
	t.Run("line ends changed by GitHub", func(t *testing.T) {
		h, pr := start(t)
		pr["body"] = strings.ReplaceAll(pr["body"].(string), "\n", "\r\n")
		round(h, 2, "Uses B.")
		shows(t, pr, "Uses B.")
	})
	for name, edit := range map[string]func(string) string{
		"a person edited it":           func(b string) string { return strings.Replace(b, "Uses A.", "Uses A, see the wiki.", 1) },
		"a person added to the end":    func(b string) string { return b + "\n\nChecked by hand." },
		"opened by an earlier version": func(string) string { return "Uses A.\n\nCloses #7" },
		"emptied":                      func(string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			h, pr := start(t)
			want := edit(pr["body"].(string))
			pr["body"] = want
			round(h, 2, "Uses B.")
			eq(t, pr["body"], want, "body")
		})
	}
	t.Run("empty description", func(t *testing.T) {
		h, pr := start(t)
		round(h, 2, " \n")
		shows(t, pr, "Uses A.")
	})
	t.Run("a refused update does not fail the round, and the next one repairs it", func(t *testing.T) {
		h, pr := start(t)
		key := [2]string{"PATCH", path}
		h.gh.Routes[key] = func(any) (int, any) { return 500, map[string]any{"message": "boom"} }
		ans := round(h, 2, "Uses B.")
		if note, _ := get(ans, "note").(string); !strings.Contains(note, "earlier description") || get(ans, "changed") != true {
			t.Errorf("%v", ans)
		}
		shows(t, pr, "Uses A.")
		delete(h.gh.Routes, key)
		eq(t, get(round(h, 2, "Uses B."), "changed"), false, "changed")
		shows(t, pr, "Uses B.")
	})
}

// base is the blob notes.md has before round n.
func base(n int) []fg.File {
	if n == 1 {
		return nil
	}
	return []fg.File{fg.B("notes.md", []byte(fmt.Sprintf("v%d\n", n-1)))}
}

func TestRoundFromTrailerBehindAMergeCommit(t *testing.T) {
	h := newHarness(t)
	h.round1()
	h.gh.CommitOn("main", map[string][]byte{"other.txt": []byte("x\n")}, "someone else's change\n\nKfactory-Round: 9")
	h.gh.MergeInto(branch, "main", "Merge main")
	ans := h.mustApply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v3\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), nil)
	eq(t, get(ans, "round"), 2, "round")
}

func TestExplicitRoundAndSameRoundTwice(t *testing.T) {
	h := newHarness(t)
	h.round1()
	ans := h.mustApply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v2\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), rnd(2))
	eq(t, get(ans, "round"), 2, "round")
	ans = h.mustApply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v3\n")},
		Base: []fg.File{fg.B("README.md", []byte("v2\n"))}}), rnd(2))
	eq(t, get(ans, "round"), 2, "round again")
}

func TestStaleRoundRefused(t *testing.T) {
	h := newHarness(t)
	h.round1()
	h.mustApply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v2\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), rnd(3))
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v3\n")},
		Base: []fg.File{fg.B("README.md", []byte("v2\n"))}}), 409, rnd(2), nil)
}

func TestRetryOfAppliedChangeIsANoOp(t *testing.T) {
	h := newHarness(t)
	first := h.round1()
	calls := len(h.gh.GraphQLCalls())
	again := h.round1()
	eq(t, get(again, "commit"), get(first, "commit"), "commit")
	eq(t, get(again, "changed"), false, "changed")
	eq(t, len(h.gh.GraphQLCalls()), calls, "no new commit")
	eq(t, len(h.gh.Pulls), 1, "pulls")
}

func TestTreeEqualToTheHeadAnswersUnchanged(t *testing.T) {
	h := newHarness(t)
	h.round1()
	head := h.gh.Refs[branch]
	ans := h.mustApply(fg.MakeTar(fg.TarSpec{Title: "Nothing new", Files: []fg.File{fg.F("README.md", "hello world\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello\n"))}}), rnd(2))
	eq(t, []any{get(ans, "commit"), get(ans, "changed"), get(ans, "round")}, []any{head, false, 2}, "answer")
	eq(t, h.gh.Refs[branch], head, "head unchanged")
}

func TestPROpenedWhenMissingAfterCrash(t *testing.T) {
	h := newHarness(t)
	key := [2]string{"POST", "/repos/" + repo + "/pulls"}
	h.gh.Routes[key] = func(any) (int, any) { return 500, map[string]any{"message": "boom"} }
	_, err := h.apply(fg.MakeTar(fg.TarSpec{
		Files:   []fg.File{fg.F("docs/a b.md", "new doc\n"), fg.F("README.md", "hello world\n"), fg.F("Dockerfile", "FROM x\n")},
		Deleted: []string{"old.txt"},
		Base:    []fg.File{fg.B("README.md", []byte("hello\n")), fg.B("old.txt", []byte("old\n"))},
	}), rnd(1), nil)
	var we *writepath.WriteError
	if !errors.As(err, &we) || we.Status != 502 {
		t.Fatalf("want 502, got %v", err)
	}
	delete(h.gh.Routes, key)
	ans := h.round1() // the same tar again: nothing to commit, the pull request is opened
	eq(t, len(h.gh.Pulls), 1, "pulls")
	eq(t, get(ans, "commit"), h.gh.Refs[branch], "commit")
}

func TestTruncatedTreeFallsBackToContents(t *testing.T) {
	h := newHarness(t)
	h.gh.TruncateTrees = true
	ans := h.round1()
	eq(t, get(ans, "round"), 1, "round")
	found := false
	for _, c := range h.gh.Calls {
		if strings.Contains(c.Path, "/contents/") {
			found = true
		}
	}
	if !found {
		t.Fatal("the contents API was not used")
	}
}

func TestTarWithDotSlashNamesAndDirectories(t *testing.T) {
	h := newHarness(t)
	dirs := func(tw *tar.Writer) {
		if err := tw.WriteHeader(&tar.Header{Name: "./files/docs/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
	}
	ans := h.mustApply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/x.md", "x\n")}, Prefix: "./",
		Extra: []func(*tar.Writer){dirs}}), nil)
	eq(t, get(ans, "round"), 1, "round")
}

func TestBaseMismatchIs409NamingFiles(t *testing.T) {
	h := newHarness(t)
	err := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "mine\n"), fg.F("app/main.py", "print(2)\n")},
		Base: []fg.File{fg.B("README.md", []byte("something else\n")), fg.B("app/main.py", []byte("print(1)\n"))}}), 409, nil, nil)
	eq(t, err.Files, []string{"README.md"}, "files")
	eq(t, get(err.Answer(), "files"), []string{"README.md"}, "answer files")
}

func (h *harness) blobReads() []string {
	var out []string
	for _, c := range h.gh.Calls {
		if strings.Contains(c.Path, "/git/blobs/") {
			out = append(out, c.Path)
		}
	}
	return out
}

func TestConflictAnswerCarriesTheBranchContent(t *testing.T) {
	h := newHarness(t)
	h.round1()
	theirs := "hello from a person é\n"
	h.gh.CommitOn(branch, map[string][]byte{"README.md": []byte(theirs)}, "person")
	head := h.gh.Refs[branch]
	ans := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "mine\n"), fg.F("app/main.py", "print(2)\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n")), fg.B("app/main.py", []byte("print(1)\n"))}}), 409, nil, nil).Answer()
	eq(t, get(ans, "files"), []string{"README.md"}, "files")
	eq(t, get(ans, "head"), head, "head")
	eq(t, get(ans, "branch"), branch, "branch")
	want := []writepath.Obj{{{"path", "README.md"}, {"state", "text"}, {"sha", blob([]byte(theirs))},
		{"size", int64(len(theirs))}, {"content", theirs}}}
	eq(t, get(ans, "conflicts"), want, "conflicts")
	eq(t, h.blobReads(), []string{"/repos/" + repo + "/git/blobs/" + blob([]byte(theirs))}, "only the conflicting file is read")
	if strings.Contains(writepath.Compact(ans), "print(1)") {
		t.Fatal("another file's content is in the answer")
	}
}

func states(ans writepath.Obj) map[string]writepath.Obj {
	out := map[string]writepath.Obj{}
	for _, c := range get(ans, "conflicts").([]writepath.Obj) {
		out[get(c, "path").(string)] = c
	}
	return out
}

func TestConflictStates(t *testing.T) {
	h := newHarness(t)
	h.round1()
	big := bytes.Repeat([]byte("x"), writepath.ConflictFileCap+1)
	h.gh.CommitOn(branch, map[string][]byte{"bin.dat": {0, 1, 2}, "big.txt": big, "latin.txt": []byte("caf\xe9\n"),
		"app/main.py/inner.py": []byte("x\n")}, "person", "README.md", "app/main.py")
	ans := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "mine\n"), fg.F("bin.dat", "mine"),
		fg.F("big.txt", "mine"), fg.F("latin.txt", "mine"), fg.F("app/main.py", "print(2)\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n")), fg.B("app/main.py", []byte("print(1)\n"))}}), 409, nil, nil).Answer()
	by := states(ans)
	got := map[string]string{}
	for p, c := range by {
		got[p] = get(c, "state").(string)
		if _, has := c.Get("content"); has {
			t.Fatalf("%s has content", p)
		}
	}
	eq(t, got, map[string]string{"README.md": "deleted", "bin.dat": "binary", "big.txt": "too-large",
		"latin.txt": "binary", "app/main.py": "not-a-file"}, "states")
	eq(t, []any{get(by["big.txt"], "sha"), get(by["big.txt"], "size")}, []any{blob(big), int64(len(big))}, "big.txt")
	eq(t, get(by["README.md"], "sha"), nil, "README.md sha")
	if strings.Contains(strings.Join(h.blobReads(), " "), "/git/blobs/"+blob(big)) {
		t.Fatal("an oversized blob is not read")
	}
}

func TestConflictAnswerCaps(t *testing.T) {
	h := newHarness(t)
	h.round1()
	n := writepath.ConflictMaxFetch + 3
	theirs := map[string][]byte{}
	var files []fg.File
	for i := 0; i < n; i++ {
		theirs[fmt.Sprintf("f%d.txt", i)] = []byte(fmt.Sprintf("theirs %d\n", i))
		files = append(files, fg.F(fmt.Sprintf("f%d.txt", i), "mine\n"))
	}
	h.gh.CommitOn(branch, theirs, "person")
	tarBytes := fg.MakeTar(fg.TarSpec{Files: files})
	ans := h.refused(tarBytes, 409, nil, nil).Answer()
	eq(t, len(h.blobReads()), writepath.ConflictMaxFetch, "blob reads")
	count := func(ans writepath.Obj, state string) int {
		c := 0
		for _, e := range get(ans, "conflicts").([]writepath.Obj) {
			if get(e, "state") == state {
				c++
			}
		}
		return c
	}
	eq(t, count(ans, "text"), writepath.ConflictMaxFetch, "text")
	eq(t, count(ans, "answer-cap"), 3, "answer-cap")

	old := writepath.ConflictTotalCap
	writepath.ConflictTotalCap = 25
	defer func() { writepath.ConflictTotalCap = old }()
	ans = h.refused(tarBytes, 409, nil, nil).Answer()
	total := 0
	for _, e := range get(ans, "conflicts").([]writepath.Obj) {
		if get(e, "state") == "text" {
			total += len(get(e, "content").(string))
		}
	}
	eq(t, count(ans, "text"), 2, "texts under the total cap") // 9 or 10 bytes each: the third would pass 25
	if total > 25 {
		t.Fatalf("total %d", total)
	}
}

func TestStatusInBodySection(t *testing.T) {
	h := newHarness(t)
	h.round1()
	theirs := append([]byte("line one\n"), append(bytes.Repeat([]byte("y"), 200), '\n')...)
	h.gh.CommitOn(branch, map[string][]byte{"docs/a b.md": theirs}, "person", "README.md")
	err := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/a b.md", "mine\n"), fg.F("README.md", "mine\n")},
		Base: []fg.File{fg.B("docs/a b.md", []byte("new doc\n")), fg.B("README.md", []byte("hello world\n"))}}), 409, nil, nil)
	text := writepath.StatusInBody(err.Status, err.Answer())
	lines := strings.Split(text, "\n")
	eq(t, lines[0], "status=409", "status line")
	var slim map[string]any
	if e := json.Unmarshal([]byte(lines[1]), &slim); e != nil {
		t.Fatal(e)
	}
	eq(t, slim["files"], []any{"README.md", "docs/a b.md"}, "files")
	for _, c := range slim["conflicts"].([]any) {
		if _, has := c.(map[string]any)["content"]; has {
			t.Fatal("content in the JSON line")
		}
	}
	eq(t, lines[2], "kfactory-head "+h.gh.Refs[branch], "head line")
	eq(t, lines[3:6], []string{"kfactory-conflict deleted - -", "README.md", "kfactory-end"}, "deleted block")
	eq(t, lines[6:8], []string{fmt.Sprintf("kfactory-conflict text %s %d", blob(theirs), len(theirs)), "docs/a b.md"}, "text block")
	end := -1
	for i := 8; i < len(lines); i++ {
		if lines[i] == "kfactory-end" {
			end = i
			break
		}
	}
	for _, x := range lines[8:end] {
		if len(x) > 76 {
			t.Fatalf("line of %d characters", len(x))
		}
	}
	dec, e := base64.StdEncoding.DecodeString(strings.Join(lines[8:end], ""))
	if e != nil || !bytes.Equal(dec, theirs) {
		t.Fatalf("content %q %v", dec, e)
	}
	eq(t, lines[end+1:], []string{""}, "trailing newline")
	// every other answer keeps its two-line form
	eq(t, writepath.StatusInBody(400, writepath.Obj{{"error", "x"}}), "status=400\n{\"error\":\"x\"}\n", "two-line form")
}

func TestAddedPathThatExistsIs409(t *testing.T) {
	h := newHarness(t)
	err := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "mine\n")}}), 409, nil, nil)
	eq(t, err.Files, []string{"README.md"}, "files")
}

func TestDeletedFileChangedBySomeoneElseIs409(t *testing.T) {
	h := newHarness(t)
	err := h.refused(fg.MakeTar(fg.TarSpec{Deleted: []string{"old.txt"}, Base: []fg.File{fg.B("old.txt", []byte("older\n"))}}), 409, nil, nil)
	eq(t, err.Files, []string{"old.txt"}, "files")
}

func TestBranchMovedDuringCommitIs409(t *testing.T) {
	h := newHarness(t)
	h.round1()
	h.gh.BeforeGraphQL = func() {
		h.gh.Mu.Lock()
		defer h.gh.Mu.Unlock()
		h.gh.CommitOn(branch, map[string][]byte{"x.txt": []byte("x\n")}, "someone")
	}
	_, err := h.apply(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v2\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), nil, nil)
	var we *writepath.WriteError
	if !errors.As(err, &we) || we.Status != 409 {
		t.Fatalf("want 409, got %v", err)
	}
}

func TestClosedPullRequestIs409(t *testing.T) {
	h := newHarness(t)
	h.round1()
	h.gh.Pulls[0]["state"] = "closed"
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "v2\n")},
		Base: []fg.File{fg.B("README.md", []byte("hello world\n"))}}), 409, nil, nil)
}

func TestPathRules(t *testing.T) {
	for _, bad := range []string{"../x", "a/../b", "/etc/passwd", ".git/config", "sub/.git/hooks/x", ".github/workflows/ci.yml",
		"a//b", "./a", "a\\b"} {
		t.Run(bad, func(t *testing.T) {
			h := newHarness(t)
			err := h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F(bad, "x")}}), 400, nil, nil)
			want := bad
			if bad == "./a" {
				want = "a" // the name is reported without its leading "./"
			}
			if !strings.Contains(err.Message+" "+strings.Join(err.Files, " "), want) {
				t.Fatalf("%q not named in %q", want, err.Message)
			}
		})
	}
	h := newHarness(t)
	h.refused(fg.MakeTar(fg.TarSpec{Deleted: []string{".github/workflows/ci.yml"},
		Base: []fg.File{fg.B(".github/workflows/ci.yml", []byte("x"))}}), 400, nil, nil)
}

func hdr(name string, typ byte, link string) func(*tar.Writer) {
	return func(tw *tar.Writer) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: typ, Linkname: link, Mode: 0o644}); err != nil {
			panic(err)
		}
	}
}

func TestTarMemberTypes(t *testing.T) {
	extras := map[string]func(*tar.Writer){
		"symlink":  hdr("files/link", tar.TypeSymlink, "/etc/passwd"),
		"hardlink": hdr("files/hard", tar.TypeLink, "files/README.md"),
		"unknown":  func(tw *tar.Writer) { fg.Add(tw, "etc/passwd", []byte("x")) },
	}
	for name, extra := range extras {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/x.md", "x")}, Extra: []func(*tar.Writer){extra}}), 400, nil, nil)
		})
	}
	h := newHarness(t)
	dup := func(tw *tar.Writer) { fg.Add(tw, "files/docs/x.md", []byte("y")) }
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/x.md", "x")}, Extra: []func(*tar.Writer){dup}}), 400, nil, nil)
	h.refused(bytes.Repeat([]byte("not a tar at all"), 100), 400, nil, nil)
}

func TestSparseAndOversizedMembersAreRefusedBeforeReading(t *testing.T) {
	h := newHarness(t)
	// A GNU sparse member: Go's tar writer does not write one, so the header block is made here.
	sparse := func(tw *tar.Writer) {
		if err := tw.Flush(); err != nil {
			panic(err)
		}
	}
	tb := fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/x.md", "x")}, Extra: []func(*tar.Writer){sparse}})
	block := make([]byte, 512)
	copy(block, "files/sparse.bin")
	copy(block[100:], "0000644\x00")
	copy(block[124:], fmt.Sprintf("%011o\x00", 0))
	copy(block[136:], fmt.Sprintf("%011o\x00", 0))
	block[156] = 'S'
	copy(block[257:], "ustar  \x00")
	setChecksum(block)
	end := len(tb) - 1024 // before the two end-of-archive blocks
	withSparse := append(append(append([]byte{}, tb[:end]...), block...), make([]byte, 1024)...)
	if e := h.refused(withSparse, 400, nil, nil); !strings.Contains(e.Message, "only regular files") {
		t.Fatalf("sparse: %s", e.Message)
	}

	tb = fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("docs/x.md", "x")}})
	idx := bytes.LastIndex(tb, []byte("files/docs/x.md"))
	copy(tb[idx+124:idx+136], fmt.Sprintf("%011o\x00", int64(8)<<30))
	setChecksum(tb[idx : idx+512])
	if e := h.refused(tb, 400, nil, nil); !strings.Contains(e.Message, "claims more bytes") {
		t.Fatalf("oversized: %s", e.Message)
	}
}

func setChecksum(block []byte) {
	copy(block[148:156], "        ")
	sum := 0
	for _, b := range block[:512] {
		sum += int(b)
	}
	copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

func TestChangeAlreadyOnDefaultBranchMakesNoBranch(t *testing.T) {
	h := newHarness(t)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("README.md", "hello\n")}, Base: []fg.File{fg.B("README.md", []byte("hello\n"))}}), 400, nil, nil)
	if _, has := h.gh.Refs[branch]; has {
		t.Fatal("a branch was made")
	}
}

// A sub-issue's change goes into its parent's branch, which is ahead of the default branch.
func TestBaseOtherThanTheDefaultBranch(t *testing.T) {
	const feature = "kfactory/issue-3"
	h := newHarness(t)
	h.gh.Refs[feature] = h.mainHead
	base := h.gh.CommitOn(feature, map[string][]byte{"store.txt": []byte("store\n")}, "Store (#20)\n\nKfactory-Round: 3")
	apply := func(round *int, file, content string) (writepath.Obj, error) {
		return writepath.Apply(h.gh.GitHub(), repo, issue, branch, feature, round,
			fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F(file, content)}}), h.limits(nil))
	}
	_, err := apply(nil, "store.txt", "store\n")
	var we *writepath.WriteError
	if !errors.As(err, &we) || we.Status != 409 && we.Status != 400 {
		t.Fatalf("a change the base already holds: %v", err)
	}
	ans, err := apply(nil, "csv.txt", "a,b\n")
	if err != nil || get(ans, "round") != 1 { // the base's own trailer is not this branch's round
		t.Fatal(ans, err)
	}
	pr := h.gh.Pulls[0]
	if writepath.Get(pr["base"], "ref") != feature || h.gh.Commits[h.gh.Refs[branch]].Parents[0] != base {
		t.Fatal(pr["base"])
	}
	if _, next, err := writepath.BranchState(h.gh.GitHub(), repo, branch, feature); err != nil || next != 2 {
		t.Fatal(next, err)
	}
	if ans, err = apply(rnd(2), "csv.txt", "a,b\n"); err != nil || get(ans, "changed") != false {
		t.Fatal(ans, err)
	}
}

func TestLayoutConsistency(t *testing.T) {
	h := newHarness(t)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("a.txt", "x")}, Deleted: []string{"a.txt"}, Base: []fg.File{fg.B("a.txt", []byte("q"))}}), 400, nil, nil)
	h.refused(fg.MakeTar(fg.TarSpec{Deleted: []string{"old.txt"}}), 400, nil, nil)                                                      // no base entry
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("a.txt", "x")}, Base: []fg.File{fg.B("b.txt", []byte("q"))}}), 400, nil, nil) // stray base
	h.refused(fg.MakeTar(fg.TarSpec{}), 400, nil, nil)                                                                                  // nothing changed
}

func TestTitleRules(t *testing.T) {
	h := newHarness(t)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("d.md", "x")}, RawTitle: []byte("two\nlines\n")}), 400, nil, nil)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("d.md", "x")}, RawTitle: []byte("\n")}), 400, nil, nil)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("d.md", "x")}, Title: strings.Repeat("x", 300)}), 400, nil, nil)
}

func TestCaps(t *testing.T) {
	h := newHarness(t)
	var many []fg.File
	for i := 0; i < 6; i++ {
		many = append(many, fg.F(fmt.Sprintf("docs/%d.md", i), "x"))
	}
	h.refused(fg.MakeTar(fg.TarSpec{Files: many}), 413, nil, func(l *writepath.Limits) { l.MaxFiles = 5 })
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("big.bin", strings.Repeat("x", 2000))}}), 413, nil,
		func(l *writepath.Limits) { l.MaxBytes = 1000 })
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("d.md", "x")}, Description: fg.Desc(strings.Repeat("x", 50))}), 400, nil,
		func(l *writepath.Limits) { l.MaxDescription = 10 })
}

func TestForbiddenTextInDescription(t *testing.T) {
	h := newHarness(t)
	h.refused(fg.MakeTar(fg.TarSpec{Files: []fg.File{fg.F("d.md", "x")}, Description: fg.Desc("call gw.svc.cluster.local")}), 400, nil, nil)
}
