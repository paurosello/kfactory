package blueprint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/paurosello/kfactory/internal/definition"
)

// fakeGH is GitHub behind gh: it keeps issues, links and labels, and can fail at the nth call,
// before the call does anything or after it (the answer is lost).
type fakeGH struct {
	t       *testing.T
	issues  []*fakeIssue
	calls   []string // the writes, in order
	count   int
	failAt  int
	lost    bool
	repo    map[string]any
	created time.Time
}

type fakeIssue struct {
	number      int
	id          int64
	title, body string
	login       string
	at          time.Time
	labels      []string
	subs, waits []int64
	pull        bool
}

func newFake(t *testing.T) *fakeGH {
	f := &fakeGH{t: t, created: time.Unix(1797932504, 0),
		repo: map[string]any{"has_issues": true, "permissions": map[string]bool{"push": true}}}
	for range 3 { // the repository already has some
		f.add("Old", "old", "someone")
	}
	return f
}

func (f *fakeGH) add(title, body, login string) *fakeIssue {
	n := len(f.issues) + 1
	i := &fakeIssue{number: n, id: int64(9000 + n), title: title, body: body, login: login, at: f.created}
	f.issues = append(f.issues, i)
	return i
}

func (i *fakeIssue) json() map[string]any {
	m := map[string]any{"id": i.id, "number": i.number, "title": i.title, "body": i.body, "state": "open",
		"created_at": i.at.UTC().Format(time.RFC3339), "user": map[string]any{"login": i.login},
		"html_url": fmt.Sprintf("https://github.com/example-org/shop/issues/%d", i.number)}
	if i.pull {
		m["pull_request"] = map[string]any{}
	}
	return m
}

var issuePath = regexp.MustCompile(`^repos/example-org/shop/issues/(\d+)(?:/(.+))?$`)

func (f *fakeGH) run(_ context.Context, stdin []byte, args ...string) ([]byte, error) {
	f.count++
	if f.count == f.failAt && !f.lost {
		return nil, errors.New("gh: HTTP 502")
	}
	out := f.do(stdin, args)
	if f.count == f.failAt {
		return nil, errors.New("gh: connection reset")
	}
	return json.Marshal(out)
}

func (f *fakeGH) do(stdin []byte, args []string) any {
	f.t.Helper()
	if len(args) < 4 || args[0] != "api" || args[1] != "--method" {
		f.t.Fatalf("gh %q", args)
	}
	method, path, query := args[2], args[3], ""
	path, query, _ = strings.Cut(path, "?")
	var in struct {
		Title, Body string
		Labels      []string
		SubIssueID  int64 `json:"sub_issue_id"`
		IssueID     int64 `json:"issue_id"`
	}
	if method == "POST" {
		if !slices.Equal(args[4:], []string{"--input", "-"}) {
			f.t.Fatalf("gh %q", args)
		}
		if err := json.Unmarshal(stdin, &in); err != nil {
			f.t.Fatal(err)
		}
	}
	page := func(all []*fakeIssue) any {
		n := 1
		if m := regexp.MustCompile(`[?&]page=(\d+)`).FindStringSubmatch("&" + query); m != nil {
			n, _ = strconv.Atoi(m[1])
		}
		out := []any{}
		for k, i := range all {
			if k/100 == n-1 {
				out = append(out, i.json())
			}
		}
		return out
	}
	byID := func(ids []int64) (out []*fakeIssue) {
		for _, i := range f.issues {
			if slices.Contains(ids, i.id) {
				out = append(out, i)
			}
		}
		return
	}
	switch {
	case path == "user":
		return map[string]any{"login": "pat"}
	case path == "repos/example-org/shop":
		return f.repo
	case path == "repos/example-org/shop/issues" && method == "GET":
		newest := slices.Clone(f.issues)
		slices.Reverse(newest)
		return page(newest)
	case path == "repos/example-org/shop/issues":
		if in.Labels != nil {
			f.t.Error("an issue was created with a label")
		}
		f.calls = append(f.calls, "create "+in.Title)
		return f.add(in.Title, in.Body, "pat").json()
	}
	m := issuePath.FindStringSubmatch(path)
	if m == nil {
		f.t.Fatalf("gh %q", args)
	}
	n, _ := strconv.Atoi(m[1])
	i := f.issues[n-1]
	switch method + " " + m[2] {
	case "GET ":
		return i.json()
	case "GET sub_issues":
		return page(byID(i.subs))
	case "GET dependencies/blocked_by":
		return page(byID(i.waits))
	case "POST sub_issues":
		if slices.Contains(i.subs, in.SubIssueID) || len(byID([]int64{in.SubIssueID})) != 1 {
			f.t.Errorf("sub-issue %d linked twice or unknown", in.SubIssueID)
		}
		i.subs = append(i.subs, in.SubIssueID)
		f.calls = append(f.calls, fmt.Sprintf("sub #%d", n))
	case "POST dependencies/blocked_by":
		if slices.Contains(i.waits, in.IssueID) || len(byID([]int64{in.IssueID})) != 1 {
			f.t.Errorf("dependency %d added twice or unknown", in.IssueID)
		}
		i.waits = append(i.waits, in.IssueID)
		f.calls = append(f.calls, fmt.Sprintf("wait #%d", n))
	case "POST labels":
		i.labels = in.Labels
		f.calls = append(f.calls, fmt.Sprintf("label #%d", n))
	default:
		f.t.Fatalf("gh %q", args)
	}
	return map[string]any{}
}

func (f *fakeGH) send(path string) ([]Sent, []string, error) {
	var logs []string
	s := &sender{run: f.run, now: func() time.Time { return f.created }, pause: func(context.Context) {},
		log: func(l string) { logs = append(logs, l) }}
	sent, err := s.send(context.Background(), path, "", "kfactory")
	return sent, logs, err
}

func (f *fakeGH) complete(t *testing.T) {
	t.Helper()
	if len(f.issues) != 8 {
		t.Fatalf("%d issues, want 3 old ones, a parent and 4", len(f.issues))
	}
	parent, store, csv, expire, button := f.issues[3], f.issues[4], f.issues[5], f.issues[6], f.issues[7]
	if !slices.Equal(parent.subs, []int64{store.id, csv.id, expire.id, button.id}) || !slices.Equal(csv.waits, []int64{store.id}) ||
		!slices.Equal(expire.waits, []int64{store.id}) || !slices.Equal(button.waits, []int64{csv.id, expire.id}) || store.waits != nil {
		t.Fatalf("links: %+v", f.issues[3:])
	}
	if !slices.Equal(parent.labels, []string{"kfactory"}) || !strings.HasPrefix(f.calls[len(f.calls)-1], "label #4") {
		t.Fatalf("the label must come last, on the parent: %v", f.calls)
	}
	for _, i := range f.issues[4:] {
		if i.labels != nil {
			t.Errorf("#%d has a label", i.number)
		}
	}
}

func TestSendOrder(t *testing.T) {
	f, path := newFake(t), write(t, plan)
	sent, _, err := f.send(path)
	if err != nil {
		t.Fatal(err)
	}
	f.complete(t)
	want := []string{"create Let customers export their orders", "create Store export jobs", "create Build the CSV file for an export",
		"create Expire old exports", "create Export button", "sub #4", "sub #4", "sub #4", "sub #4", "wait #6", "wait #7", "wait #8", "wait #8", "label #4"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("%q", f.calls)
	}
	if len(sent) != 5 || sent[0] != (Sent{"", 4, "https://github.com/example-org/shop/issues/4"}) || sent[2].ID != "csv" || sent[2].Number != 6 {
		t.Errorf("%+v", sent)
	}
	if b := load(t, path); !b.Sent || b.Feature.Number != 4 || b.Issues[3].Number != 8 {
		t.Errorf("%+v", b)
	}
	before := len(f.calls)
	if _, _, err := f.send(path); err == nil || !strings.Contains(err.Error(), "already sent as #4") || len(f.calls) != before {
		t.Errorf("a second send: %v", err)
	}
}

func TestSendSingle(t *testing.T) {
	f, path := newFake(t), write(t, single)
	sent, _, err := f.send(path)
	if err != nil || len(sent) != 1 || sent[0].Number != 4 {
		t.Fatalf("%v %v", sent, err)
	}
	if !slices.Equal(f.calls, []string{`create Show when "Pay now" is ready to use`, "label #4"}) {
		t.Errorf("%q", f.calls)
	}
}

// A failure at every call, with and without the call's effect, then a second send.
func TestSendResumes(t *testing.T) {
	probe := newFake(t)
	if _, _, err := probe.send(write(t, plan)); err != nil {
		t.Fatal(err)
	}
	for _, lost := range []bool{false, true} {
		for at := 1; at <= probe.count; at++ {
			t.Run(fmt.Sprintf("call %d lost=%v", at, lost), func(t *testing.T) {
				f, path := newFake(t), write(t, plan)
				f.failAt, f.lost = at, lost
				if _, _, err := f.send(path); err == nil {
					t.Fatal("the failure was not reported")
				}
				if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "label") }) != (lost && at == probe.count) {
					t.Fatalf("label before the plan was complete: %v", f.calls)
				}
				if _, logs, err := f.send(path); err != nil {
					t.Fatal(err)
				} else if strings.Contains(strings.Join(logs, "\n"), "differs") {
					t.Errorf("%q", logs)
				}
				f.complete(t)
			})
		}
	}
}

func TestSendDoesNotTakeAnotherPersonsIssue(t *testing.T) {
	f, path := newFake(t), write(t, single)
	f.failAt = 2 // the create
	if _, _, err := f.send(path); err == nil {
		t.Fatal("no error")
	}
	b := load(t, path)
	f.add("Copy", "x\n\n"+marker(b.SendID, &b.Issues[0]), "mallory")
	f.add("Pull", "x\n\n"+marker(b.SendID, &b.Issues[0]), "pat").pull = true
	f.add("Old", "x\n\n"+marker(b.SendID, &b.Issues[0]), "pat").at = f.created.Add(-2 * time.Hour)
	slices.SortStableFunc(f.issues, func(a, b *fakeIssue) int { return a.at.Compare(b.at) })
	for n, i := range f.issues {
		i.number, i.id = n+1, int64(9001+n)
	}
	sent, _, err := f.send(path)
	if err != nil || sent[0].Number != 7 {
		t.Fatalf("%v, %v", sent, err)
	}
}

func TestSendRefusals(t *testing.T) {
	for name, repo := range map[string]map[string]any{
		"takes no issues": {"has_issues": false},
		"set labels":      {"has_issues": true, "permissions": map[string]bool{"pull": true}},
	} {
		f := newFake(t)
		f.repo = repo
		path := write(t, plan)
		if _, _, err := f.send(path); err == nil || !strings.Contains(err.Error(), name) || f.calls != nil {
			t.Errorf("%s: %v, %v", name, err, f.calls)
		}
		if raw, _ := os.ReadFile(path); string(raw) != plan {
			t.Errorf("%s: the file was written", name)
		}
	}
	f, path := newFake(t), write(t, plan)
	s := newSender(f.run, load(t, path), func(string) {})
	if _, err := s.send(context.Background(), path, "another hash", "kfactory"); !errors.Is(err, errChanged) || f.count != 0 {
		t.Errorf("%v after %d calls", err, f.count)
	}
	// Numbers pointing at issues that are not this blueprint's.
	copied := strings.Replace(single, "version: 1", "version: 1\nsendId: 1797932504-0123456789abcdef", 1)
	path = write(t, strings.Replace(copied, "    title:", "    number: 2\n    title:", 1))
	if _, _, err := f.send(path); err == nil || !strings.Contains(err.Error(), "#2 is not the issue") || f.calls != nil {
		t.Errorf("%v, %v", err, f.calls)
	}
}

func TestSendSaysWhenTextDiffers(t *testing.T) {
	f, path := newFake(t), write(t, plan)
	f.failAt = 4 // parent and the first issue exist
	if _, _, err := f.send(path); err == nil {
		t.Fatal("no error")
	}
	raw, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(raw), "title: Let customers", "title: Let all customers", 1)), 0644)
	_, logs, err := f.send(path)
	if err != nil || !strings.Contains(strings.Join(logs, "\n"), "#4 was created earlier and keeps its text") {
		t.Errorf("%v %q", err, logs)
	}
}

func repository(t *testing.T, remote string, change func(map[string]string)) string {
	t.Helper()
	root := t.TempDir()
	files, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(files)
	}
	for p, text := range files {
		full := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(full), 0755)
		if err := os.WriteFile(full, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	return root
}

func TestCheckout(t *testing.T) {
	b := load(t, write(t, plan))
	custom := func(files map[string]string) {
		files[".kfactory/factory.yaml"] = strings.Replace(files[".kfactory/factory.yaml"], "trigger: kfactory", "trigger: build-me", 1) + "features: {}\n"
		delete(files, definition.IssueSpecPath)
	}
	for _, remote := range []string{"https://github.com/Example-Org/shop.git", "git@github.com:example-org/shop.git", "ssh://git@github.com/example-org/shop", "https://user@github.com/example-org/shop/"} {
		c := inspect(repository(t, remote, custom), b)
		if !c.Known || c.Label != "build-me" || c.HasSpec {
			t.Errorf("%s: %+v", remote, c)
		}
		all := strings.Join(c.Warnings, "\n")
		if !strings.Contains(all, "no issue spec") || !strings.Contains(all, "features.enabled") {
			t.Errorf("%s: %q", remote, all)
		}
	}
	c := inspect(repository(t, "https://github.com/example-org/shop.git", nil), b)
	if len(c.Warnings) == 0 || !strings.Contains(c.Warnings[0], "one ordinary issue") {
		t.Errorf("%+v", c)
	}
	c = inspect(repository(t, "https://github.com/example-org/workshop.git", custom), b)
	if c.Known || c.Label != "kfactory" || len(c.Warnings) != 1 {
		t.Errorf("another repository: %+v", c)
	}
	if c = inspect(t.TempDir(), b); c.Known || c.Label != "kfactory" {
		t.Errorf("no checkout: %+v", c)
	}
}
