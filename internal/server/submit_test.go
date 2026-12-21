package server

// The tests of submit.sh. They run the embedded submit.sh for real with every POSIX
// shell found (/bin/sh, dash, busybox sh) in a throwaway git workspace (a depth-1 clone) under
// t.TempDir(), against a local HTTP server standing in for the gateway: it answers as the server
// does when asked for the status in the body, from a fixed reply or from the real write path over
// the in-memory GitHub. Skipped when git, tar or curl/wget is missing. The helper uses curl when
// present; its wget paths run only where curl is missing (not on the machine these were written on).
// TestSubmitSHAgainstTheRealHandler sends the helper's request through the
// server's own handler instead.

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	wp "github.com/paurosello/kfactory/internal/writepath"
	fg "github.com/paurosello/kfactory/internal/writepath/fakegithub"
)

type received struct {
	path   string
	header http.Header
	body   []byte
}

type gateway struct {
	mu       sync.Mutex
	received []received
	backend  *fg.FakeGitHub // nil: answer reply
	status   int
	reply    wp.Obj
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.received = append(g.received, received{r.URL.Path, r.Header.Clone(), body})
	backend, status, answer := g.backend, g.status, g.reply
	g.mu.Unlock()
	if backend != nil { // the real write path over a fake GitHub
		tarBytes, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(body), nil)))
		if err != nil {
			panic(err)
		}
		status = 200
		answer, err = wp.Apply(backend.GitHub(), "acme/shop", 7, fg.Branch, "main", nil, tarBytes, wp.DefaultLimits())
		if err != nil {
			we := err.(*wp.WriteError)
			status, answer = we.Status, we.Answer()
		}
	}
	// as the server answers when asked for the status in the body: always 200, status on line 1
	data := wp.StatusInBody(status, answer)
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(200)
	io.WriteString(w, data)
}

// set changes the answer: a fixed status and reply, or the write path over backend.
func (g *gateway) set(status int, reply wp.Obj, backend *fg.FakeGitHub) {
	g.mu.Lock()
	g.status, g.reply, g.backend = status, reply, backend
	g.mu.Unlock()
}

func refOf(gh *fg.FakeGitHub, name string) string {
	gh.Mu.Lock()
	defer gh.Mu.Unlock()
	return gh.Refs[name]
}

func pullsOf(gh *fg.FakeGitHub) []map[string]any {
	gh.Mu.Lock()
	defer gh.Mu.Unlock()
	return append([]map[string]any{}, gh.Pulls...)
}

func (g *gateway) clear() {
	g.mu.Lock()
	g.received = nil
	g.mu.Unlock()
}

func (g *gateway) got() []received {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]received{}, g.received...)
}

type submitFixture struct {
	t                         *testing.T
	tmp, src, ws, desc, data  string
	script, conflicts         string
	env                       []string
	clones                    int
	gw                        *gateway
	oldReadme, oldTxt, oldOne string
}

func shells(t *testing.T) [][]string {
	var out [][]string
	for _, s := range [][]string{{"/bin/sh"}, {"dash"}, {"busybox", "sh"}} {
		if _, err := exec.LookPath(s[0]); err == nil {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		t.Skip("no POSIX shell found")
	}
	return out
}

func newSubmitFixture(t *testing.T) *submitFixture {
	t.Helper()
	for _, tool := range []string{"git", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("git, tar and curl or wget are needed: " + tool + " is missing")
		}
	}
	_, curl := exec.LookPath("curl")
	_, wget := exec.LookPath("wget")
	if curl != nil && wget != nil {
		t.Skip("git, tar and curl or wget are needed: neither curl nor wget is present")
	}
	f := &submitFixture{t: t, tmp: t.TempDir()}
	f.gw = &gateway{status: 200, reply: wp.Obj{{K: "commit", V: strings.Repeat("c", 40)},
		{K: "pull_request", V: wp.Obj{{K: "number", V: 3}}}, {K: "round", V: 1}, {K: "protected", V: []any{}}}}
	srv := httptest.NewServer(f.gw)
	t.Cleanup(srv.Close)
	for _, kv := range os.Environ() {
		if !strings.Contains(strings.ToLower(strings.SplitN(kv, "=", 2)[0]), "proxy") {
			f.env = append(f.env, kv)
		}
	}
	f.setEnv("HOME", f.tmp)
	f.setEnv("GIT_CONFIG_NOSYSTEM", "1")
	f.setEnv("NO_PROXY", "*")
	f.setEnv("KFACTORY_GATEWAY", srv.URL+"/")
	f.setEnv("GIT_AUTHOR_NAME", "t")
	f.setEnv("GIT_AUTHOR_EMAIL", "t@example.com")
	f.setEnv("GIT_COMMITTER_NAME", "t")
	f.setEnv("GIT_COMMITTER_EMAIL", "t@example.com")
	f.src = filepath.Join(f.tmp, "src")
	if err := os.MkdirAll(filepath.Join(f.src, "dir with space"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write(f.src, "README.md", "hello\n")
	f.write(f.src, "old.txt", "old\n")
	f.write(f.src, "dir with space/file one.txt", "one\n")
	f.write(f.src, "run.sh", "#!/bin/sh\n")
	os.Chmod(filepath.Join(f.src, "run.sh"), 0o755)
	f.git(f.src, "init", "-q", "-b", "main")
	f.git(f.src, "add", ".")
	f.git(f.src, "commit", "-q", "-m", "first")
	f.write(f.src, "README.md", "hello 2\n")
	f.git(f.src, "commit", "-q", "-am", "second")
	f.clone()
	f.desc = filepath.Join(f.tmp, "description.md")
	f.write(f.tmp, "description.md", "Fixes the thing.\n")
	// run as the sandbox does, from its own directory: conflicts land next to it
	f.data = filepath.Join(f.tmp, "data")
	os.MkdirAll(f.data, 0o755)
	f.script = filepath.Join(f.data, "submit.sh")
	if err := os.WriteFile(f.script, submitSH, 0o644); err != nil {
		t.Fatal(err)
	}
	f.conflicts = filepath.Join(f.data, "conflicts")
	return f
}

func (f *submitFixture) setEnv(k, v string) {
	for i, kv := range f.env {
		if strings.HasPrefix(kv, k+"=") {
			f.env[i] = k + "=" + v
			return
		}
	}
	f.env = append(f.env, k+"="+v)
}

// clone is a fresh depth-1 workspace, as the sandbox gets it, and a gateway with nothing received.
func (f *submitFixture) clone() {
	f.t.Helper()
	f.clones++
	f.ws = filepath.Join(f.tmp, "ws"+string(rune('0'+f.clones)))
	f.git(f.tmp, "clone", "-q", "--depth", "1", "file://"+f.src, f.ws)
	if n := f.git(f.ws, "rev-list", "--count", "HEAD"); n != "1" {
		f.t.Fatal(n)
	}
	f.gw.clear()
}

func (f *submitFixture) write(dir, name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *submitFixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, f.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		f.t.Fatalf("git %v: %v %s", args, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func (f *submitFixture) blob(revPath string) string { return f.git(f.ws, "rev-parse", revPath) }

type run struct {
	code           int
	stdout, stderr string
}

func (f *submitFixture) runSubmit(shell []string, title string) run {
	f.t.Helper()
	if title == "" {
		title = "Fix the thing"
	}
	args := append(append([]string{}, shell[1:]...), f.script, title, f.desc)
	cmd := exec.Command(shell[0], args...)
	cmd.Dir, cmd.Env = f.ws, f.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		f.t.Fatal("submit.sh ran for more than 60 s")
	}
	code := 0
	if ee, isExit := err.(*exec.ExitError); isExit {
		code = ee.ExitCode()
	} else if err != nil {
		f.t.Fatal(err)
	}
	return run{code, stdout.String(), stderr.String()}
}

func (f *submitFixture) submitted() string {
	cmd := exec.Command("git", "rev-parse", "-q", "--verify", "refs/kfactory/submitted")
	cmd.Dir, cmd.Env = f.ws, f.env
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func (f *submitFixture) receivedTar() map[string][]byte {
	f.t.Helper()
	got := f.gw.got()
	if len(got) != 1 {
		f.t.Fatalf("%d requests", len(got))
	}
	req := got[0]
	if req.path != "/author/change" || req.header.Get("Content-Type") != "application/x-tar" {
		f.t.Fatalf("%s %s", req.path, req.header.Get("Content-Type"))
	}
	// only the placeholder: the sandbox has no credential, its egress swaps this for the identity
	if a := req.header.Get("Authorization"); a != "Bearer kagent-credential-injected" {
		f.t.Fatal(a)
	}
	if req.header.Get("Content-Transfer-Encoding") != "base64" || req.header.Get("X-Kfactory-Status-In-Body") != "1" {
		f.t.Fatal(req.header)
	}
	raw, err := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(req.body), nil)))
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(raw))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			f.t.Fatal(err)
		}
		name := strings.TrimPrefix(h.Name, "./")
		if strings.HasPrefix(filepath.Base(name), "._") {
			f.t.Fatal(name)
		}
		switch h.Typeflag {
		case tar.TypeReg:
			data, _ := io.ReadAll(tr)
			out[name] = data
		case tar.TypeDir:
		default:
			f.t.Fatalf("%s: type %c", name, h.Typeflag)
		}
	}
	return out
}

func (f *submitFixture) makeChange() {
	ws := f.ws
	f.oldReadme = f.blob("HEAD:README.md")
	f.oldTxt = f.blob("HEAD:old.txt")
	f.oldOne = f.blob("HEAD:dir with space/file one.txt")
	f.write(ws, "README.md", "hello 3\n")
	os.MkdirAll(filepath.Join(ws, "docs"), 0o755)
	f.write(ws, "docs/new file.md", "new\n")
	f.git(ws, "add", ".")
	f.git(ws, "commit", "-q", "-m", "one")
	f.git(ws, "rm", "-q", "old.txt")
	f.write(ws, "dir with space/file one.txt", "one, changed\n")
	f.git(ws, "commit", "-q", "-am", "two")
}

func filesKeys(files map[string][]byte) []string {
	var out []string
	for k := range files {
		if strings.HasPrefix(k, "files/") {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func sourceFiles() map[string][]byte {
	return map[string][]byte{"README.md": []byte("hello 2\n"), "old.txt": []byte("old\n"),
		"dir with space/file one.txt": []byte("one\n"), "run.sh": []byte("#!/bin/sh\n")}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSubmitAddModifyDeleteAndSpaces(t *testing.T) {
	for _, shell := range shells(t) {
		t.Run(shell[0], func(t *testing.T) {
			f := newSubmitFixture(t)
			f.makeChange()
			head := f.git(f.ws, "rev-parse", "HEAD")
			r := f.runSubmit(shell, "")
			if r.code != 0 || !jsonHas(r.stdout, `"round": 1`) {
				t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
			}
			files := f.receivedTar()
			if string(files[".kfactory-submit/title"]) != "Fix the thing\n" ||
				string(files[".kfactory-submit/description"]) != "Fixes the thing.\n" ||
				string(files[".kfactory-submit/deleted"]) != "old.txt\n" {
				t.Fatal(files)
			}
			base := strings.Split(strings.TrimSpace(string(files[".kfactory-submit/base"])), "\n")
			sort.Strings(base)
			want := []string{f.oldReadme + "\tREADME.md", f.oldTxt + "\told.txt", f.oldOne + "\tdir with space/file one.txt"}
			sort.Strings(want)
			if !reflect.DeepEqual(base, want) {
				t.Fatal(base)
			}
			if string(files["files/README.md"]) != "hello 3\n" || string(files["files/docs/new file.md"]) != "new\n" ||
				string(files["files/dir with space/file one.txt"]) != "one, changed\n" || len(filesKeys(files)) != 3 {
				t.Fatal(filesKeys(files))
			}
			if f.submitted() != head {
				t.Fatal(f.submitted())
			}

			// The next submit sends only what came after the accepted one.
			f.gw.clear()
			f.write(f.ws, "README.md", "hello 4\n")
			f.git(f.ws, "commit", "-q", "-am", "three")
			if r := f.runSubmit(shell, "Round two"); r.code != 0 {
				t.Fatal(r.stderr)
			}
			files = f.receivedTar()
			if got := string(files[".kfactory-submit/base"]); got != f.blob(head+":README.md")+"\tREADME.md\n" {
				t.Fatal(got)
			}
			if len(files[".kfactory-submit/deleted"]) != 0 || !reflect.DeepEqual(filesKeys(files), []string{"files/README.md"}) {
				t.Fatal(filesKeys(files))
			}
		})
	}
}

// The helper's tar, fed to the write path over an in-memory GitHub holding the same files.
func TestTarIsAcceptedByWritepath(t *testing.T) {
	f := newSubmitFixture(t)
	f.makeChange()
	if r := f.runSubmit(shells(t)[0], ""); r.code != 0 {
		t.Fatal(r.stderr)
	}
	gh := fg.New("acme/shop", sourceFiles())
	raw, _ := base64.StdEncoding.DecodeString(string(bytes.Join(bytes.Fields(f.gw.got()[0].body), nil)))
	ans, err := wp.Apply(gh.GitHub(), "acme/shop", 7, fg.Branch, "main", nil, raw, wp.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	tree := gh.TreeOf(fg.Branch)
	if rnd, _ := ans.Get("round"); rnd != 1 {
		t.Fatal(rnd)
	}
	if string(tree["docs/new file.md"]) != "new\n" || string(tree["dir with space/file one.txt"]) != "one, changed\n" {
		t.Fatal(tree)
	}
	if _, has := tree["old.txt"]; has {
		t.Fatal("old.txt kept")
	}
}

func TestDeletionOnly(t *testing.T) {
	f := newSubmitFixture(t)
	f.git(f.ws, "rm", "-q", "old.txt")
	f.git(f.ws, "commit", "-q", "-m", "rm")
	if r := f.runSubmit(shells(t)[0], ""); r.code != 0 {
		t.Fatal(r.stderr)
	}
	files := f.receivedTar()
	if string(files[".kfactory-submit/deleted"]) != "old.txt\n" || len(filesKeys(files)) != 0 {
		t.Fatal(files)
	}
}

func TestRefusedAnswerKeepsTheRef(t *testing.T) {
	for _, shell := range shells(t) {
		t.Run(shell[0], func(t *testing.T) {
			f := newSubmitFixture(t)
			f.makeChange()
			f.gw.set(409, wp.Obj{{K: "error", V: "these files changed"}, {K: "files", V: []any{"README.md"}}}, nil)
			r := f.runSubmit(shell, "")
			if r.code != 1 || !jsonHas(r.stdout, `"files": ["README.md"]`) || !strings.Contains(r.stderr, "409") {
				t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
			}
			if f.submitted() != "" {
				t.Fatal("ref moved")
			}
		})
	}
}

func TestUnchangedAnswerSaysNothingChanged(t *testing.T) {
	f := newSubmitFixture(t)
	f.makeChange()
	head := f.git(f.ws, "rev-parse", "HEAD")
	f.gw.set(200, wp.Obj{{K: "commit", V: strings.Repeat("c", 40)}, {K: "pull_request", V: wp.Obj{{K: "number", V: 3}}},
		{K: "round", V: 2}, {K: "changed", V: false}, {K: "protected", V: []any{}}}, nil)
	for _, shell := range shells(t) {
		t.Run(shell[0], func(t *testing.T) {
			f.t = t
			cmd := exec.Command("git", "update-ref", "-d", "refs/kfactory/submitted")
			cmd.Dir, cmd.Env = f.ws, f.env
			cmd.Run()
			r := f.runSubmit(shell, "")
			if r.code != 0 || !strings.Contains(r.stderr, "submit: nothing changed; the branch already has this content") ||
				strings.Contains(r.stderr, "accepted") {
				t.Fatalf("%d %s", r.code, r.stderr)
			}
			if f.submitted() != head {
				t.Fatal(f.submitted())
			}
		})
	}
}

// The second workspace submits what the first already put on the branch: success, nothing changed.
func TestSameChangeTwiceThroughTheWritePath(t *testing.T) {
	for _, shell := range shells(t) {
		t.Run(shell[0], func(t *testing.T) {
			f := newSubmitFixture(t)
			gh := fg.New("acme/shop", sourceFiles())
			f.gw.set(200, nil, gh)
			var head string
			for _, attempt := range []string{"first", "second"} {
				f.clone()
				f.makeChange()
				r := f.runSubmit(shell, "")
				if r.code != 0 {
					t.Fatal(r.stdout + r.stderr)
				}
				if attempt == "first" {
					if !strings.Contains(r.stderr, "submit: accepted (4 files)") || !jsonHas(r.stdout, `"changed": true`) {
						t.Fatal(r.stdout + r.stderr)
					}
					head = refOf(gh, fg.Branch)
				} else {
					if !strings.Contains(r.stderr, "submit: nothing changed; the branch already has this content") ||
						!jsonHas(r.stdout, `"changed": false`) || refOf(gh, fg.Branch) != head {
						t.Fatal(r.stdout + r.stderr)
					}
				}
			}
		})
	}
}

// 409 with the branch's content, merge in the workspace, submit again: accepted, nothing lost.
func TestConflictRoundTrip(t *testing.T) {
	for _, shell := range shells(t) {
		t.Run(shell[0], func(t *testing.T) {
			f := newSubmitFixture(t)
			gh := fg.New("acme/shop", sourceFiles())
			gh.Refs[fg.Branch] = gh.Refs["main"]
			// someone else, on the branch: edits a file, deletes one, adds a binary one
			gh.CommitOn(fg.Branch, map[string][]byte{"dir with space/file one.txt": []byte("one\ntheirs\n"),
				"bin.dat": {0, 1}}, "a person's change", "old.txt")
			f.gw.set(200, nil, gh)
			ws := f.ws
			f.write(ws, "dir with space/file one.txt", "mine\none\n")
			f.write(ws, "old.txt", "old, mine\n")
			f.write(ws, "bin.dat", "mine\n")
			f.write(ws, "README.md", "readme, mine\n")
			f.git(ws, "add", ".")
			f.git(ws, "commit", "-q", "-m", "mine")

			r := f.runSubmit(shell, "")
			if r.code != 1 || f.submitted() != "" {
				t.Fatalf("%d %s", r.code, r.stderr)
			}
			if n := strings.Count(r.stdout, "\nsubmit: conflict: "); n != 3 {
				t.Fatal(r.stdout)
			}
			for _, want := range []string{
				"submit: conflict: dir with space/file one.txt: changed on the branch; its current content (11 bytes",
				filepath.Join(f.conflicts, "dir with space/file one.txt"),
				"submit: conflict: old.txt: deleted on the branch",
				"submit: conflict: bin.dat: changed on the branch (2 bytes",
				"(binary)",
				"submit: the branch head is now " + refOf(gh, fg.Branch),
				"run this helper again",
			} {
				if !strings.Contains(r.stdout, want) {
					t.Fatalf("missing %q in %s", want, r.stdout)
				}
			}
			if strings.Contains(r.stdout, "kfactory-conflict") {
				t.Fatal(r.stdout)
			}
			if got := readFile(t, filepath.Join(f.conflicts, "dir with space/file one.txt")); got != "one\ntheirs\n" {
				t.Fatal(got)
			}
			entries, _ := os.ReadDir(f.conflicts)
			if len(entries) != 1 || entries[0].Name() != "dir with space" { // only text content
				t.Fatal(entries)
			}

			// Submitting again without merging changes nothing: the same refusal.
			r = f.runSubmit(shell, "")
			if r.code != 1 || !strings.Contains(r.stderr, "nothing was committed since the last refused submit") {
				t.Fatalf("%d %s", r.code, r.stderr)
			}

			// Merge: keep both edits, keep old.txt, drop the change to the binary file.
			f.write(ws, "dir with space/file one.txt", "mine\none\ntheirs\n")
			f.git(ws, "rm", "-q", "bin.dat")
			f.git(ws, "commit", "-q", "-am", "merge the branch")
			if r := f.runSubmit(shell, ""); r.code != 0 {
				t.Fatal(r.stdout + r.stderr)
			}
			tree := gh.TreeOf(fg.Branch)
			if string(tree["dir with space/file one.txt"]) != "mine\none\ntheirs\n" || string(tree["old.txt"]) != "old, mine\n" ||
				!bytes.Equal(tree["bin.dat"], []byte{0, 1}) || string(tree["README.md"]) != "readme, mine\n" {
				t.Fatal(tree)
			}
			if f.submitted() != f.git(ws, "rev-parse", "HEAD") {
				t.Fatal("ref not moved")
			}
			if _, err := os.Stat(filepath.Join(ws, ".git", "kfactory-conflicts")); err == nil {
				t.Fatal("conflict state left behind")
			}
		})
	}
}

// Two conflicts, one merged: the other is still refused and the branch's version survives.
func TestUnmergedFileIsRefusedAgain(t *testing.T) {
	f := newSubmitFixture(t)
	sh := shells(t)[0]
	gh := fg.New("acme/shop", sourceFiles())
	gh.Refs[fg.Branch] = gh.Refs["main"]
	gh.CommitOn(fg.Branch, map[string][]byte{"README.md": []byte("hello 2\ntheirs\n"), "old.txt": []byte("old\ntheirs\n")},
		"a person's change")
	f.gw.set(200, nil, gh)
	f.write(f.ws, "README.md", "mine\nhello 2\n")
	f.write(f.ws, "old.txt", "mine\nold\n")
	f.git(f.ws, "commit", "-q", "-am", "mine")
	r := f.runSubmit(sh, "")
	if r.code != 1 || !jsonHas(r.stdout, `"files": ["README.md", "old.txt"]`) {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}

	f.write(f.ws, "README.md", "mine\nhello 2\ntheirs\n") // only README.md is merged
	f.git(f.ws, "commit", "-q", "-am", "merge README")
	r = f.runSubmit(sh, "")
	if r.code != 1 || !jsonHas(r.stdout, `"files": ["old.txt"]`) {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	if string(gh.TreeOf(fg.Branch)["old.txt"]) != "old\ntheirs\n" {
		t.Fatal("the branch's old.txt was overwritten")
	}
	if got := readFile(t, filepath.Join(f.conflicts, "old.txt")); got != "old\ntheirs\n" {
		t.Fatal(got)
	}

	f.write(f.ws, "old.txt", "mine\nold\ntheirs\n")
	f.git(f.ws, "commit", "-q", "-am", "merge old")
	if r := f.runSubmit(sh, ""); r.code != 0 {
		t.Fatal(r.stdout + r.stderr)
	}
	tree := gh.TreeOf(fg.Branch)
	if string(tree["README.md"]) != "mine\nhello 2\ntheirs\n" || string(tree["old.txt"]) != "mine\nold\ntheirs\n" {
		t.Fatal(tree)
	}
	if _, err := os.Stat(f.conflicts); err == nil {
		t.Fatal("conflicts folder left behind")
	}
}

func TestSymlinkIsRefusedBeforeSending(t *testing.T) {
	f := newSubmitFixture(t)
	if err := os.Symlink("README.md", filepath.Join(f.ws, "link")); err != nil {
		t.Fatal(err)
	}
	f.git(f.ws, "add", "link")
	f.git(f.ws, "commit", "-q", "-m", "link")
	for _, shell := range shells(t) {
		r := f.runSubmit(shell, "")
		if r.code == 0 || !strings.Contains(r.stderr, "symlinks are not supported: link") {
			t.Fatalf("%s: %d %s", shell[0], r.code, r.stderr)
		}
	}
	if len(f.gw.got()) != 0 || f.submitted() != "" {
		t.Fatal("sent")
	}
}

func TestModeChangesAreRefused(t *testing.T) {
	f := newSubmitFixture(t)
	os.Chmod(filepath.Join(f.ws, "README.md"), 0o755)
	f.git(f.ws, "commit", "-q", "-am", "chmod")
	r := f.runSubmit(shells(t)[0], "")
	if r.code == 0 || !strings.Contains(r.stderr, "mode") || len(f.gw.got()) != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestExistingExecutableMayBeModified(t *testing.T) {
	f := newSubmitFixture(t)
	f.write(f.ws, "run.sh", "#!/bin/sh\necho hi\n")
	f.git(f.ws, "commit", "-q", "-am", "edit script")
	if r := f.runSubmit(shells(t)[0], ""); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if got := string(f.receivedTar()["files/run.sh"]); got != "#!/bin/sh\necho hi\n" {
		t.Fatal(got)
	}
}

func TestNothingToSubmitAndUncommittedChanges(t *testing.T) {
	f := newSubmitFixture(t)
	sh := shells(t)[0]
	r := f.runSubmit(sh, "")
	if r.code == 0 || !strings.Contains(r.stderr, "nothing to submit") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	f.write(f.ws, "README.md", "x\n")
	f.git(f.ws, "commit", "-q", "-am", "c")
	f.write(f.ws, "README.md", "y\n")
	if r := f.runSubmit(sh, ""); !strings.Contains(r.stderr, "uncommitted") {
		t.Fatal(r.stderr)
	}
	if len(f.gw.got()) != 0 {
		t.Fatal("sent")
	}
}

func TestUnreachableGateway(t *testing.T) {
	f := newSubmitFixture(t)
	f.write(f.ws, "README.md", "x\n")
	f.git(f.ws, "commit", "-q", "-am", "c")
	f.setEnv("KFACTORY_GATEWAY", "http://127.0.0.1:9")
	r := f.runSubmit(shells(t)[0], "")
	if r.code != 1 || f.submitted() != "" {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

// The helper's request through the server's own handler. A wrapper stands in
// for the sandbox's egress and the gateway: it swaps the placeholder credential for the session's
// JWT and adds the author App's token, as they would.
func TestSubmitSHAgainstTheRealHandler(t *testing.T) {
	h := newHarness(t)
	f := newSubmitFixture(t)
	// the author's first round: no branch, no pull request; the workspace is a clone of main
	h.gh = fg.New("acme/shop", sourceFiles())
	gh := h.gh
	h.s.github = func(token, method, path string, body any) (int, any, error) {
		if token != authorToken {
			t.Errorf("GitHub called with token %q", token)
		}
		return gh.Request(token, method, path, body)
	}
	h.kube.agents[1] = agent("author", "author-shop-7", agentOpts{round: 1})
	handler := h.s.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kagent-credential-injected" {
			t.Errorf("Authorization %q", r.Header.Get("Authorization"))
		}
		for k, v := range headers("author", "") {
			r.Header[k] = v
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.setEnv("KFACTORY_GATEWAY", srv.URL)
	f.makeChange()
	r := f.runSubmit(shells(t)[0], "")
	h.answers = append(h.answers, r.stdout, r.stderr)
	if r.code != 0 || !strings.Contains(r.stderr, "submit: accepted (4 files)") || !jsonHas(r.stdout, `"round": 1`) {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	tree := gh.TreeOf(fg.Branch)
	if string(tree["docs/new file.md"]) != "new\n" || string(tree["README.md"]) != "hello 3\n" {
		t.Fatal(tree)
	}
	if _, has := tree["old.txt"]; has {
		t.Fatal("old.txt kept")
	}
	if pulls := pullsOf(gh); len(pulls) != 1 || pulls[0]["draft"] != true {
		t.Fatal(pullsOf(gh))
	}
}
