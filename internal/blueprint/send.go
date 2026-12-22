package blueprint

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// markerPrefix starts the hidden line at the end of every issue send creates. It names the send
// and the issue, so an issue whose creation answer was lost is found again and not created twice.
const markerPrefix = "<!-- kfactory-blueprint:"

func marker(sendID string, i *Issue) string {
	name := i.ID
	if name == "" {
		name = "_parent"
	}
	return markerPrefix + sendID + "/" + name + " -->"
}

// Runner runs gh with the given input and arguments and returns its standard output.
type Runner func(ctx context.Context, stdin []byte, args ...string) ([]byte, error)

// gh runs the user's own GitHub CLI, without a shell.
func gh(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "gh", args...)
	c.Env = append(c.Environ(), "GH_PROMPT_DISABLED=1")
	c.Stdin = bytes.NewReader(stdin)
	var errOut bytes.Buffer
	c.Stderr = &errOut
	out, err := c.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("the GitHub CLI (gh) is not installed: see https://cli.github.com, then run gh auth login")
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("gh: %w", ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("gh: %s", strings.Join(strings.Fields(errOut.String()), " "))
	}
	return out, nil
}

type sender struct {
	run   Runner
	now   func() time.Time
	pause func(context.Context) // before each write once a blueprint is large
	log   func(string)
}

// Sent is one issue on GitHub. ID is "" for the parent.
type Sent struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type ghIssue struct {
	ID          int64           `json:"id"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	URL         string          `json:"html_url"`
	State       string          `json:"state"`
	CreatedAt   time.Time       `json:"created_at"`
	PullRequest json.RawMessage `json:"pull_request"`
	User        struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (s *sender) api(ctx context.Context, method, path string, body, into any) error {
	args := []string{"api", "--method", method, path}
	var in []byte
	if body != nil {
		s.pause(ctx)
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = raw
		args = append(args, "--input", "-")
	}
	out, err := s.run(ctx, in, args...)
	if err != nil || into == nil {
		return err
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("gh api %s: unreadable answer: %w", path, err)
	}
	return nil
}

// list reads every page of issues.
func (s *sender) list(ctx context.Context, path string, more func([]ghIssue) bool) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for page := 1; ; page++ {
		var items []ghIssue
		if err := s.api(ctx, "GET", fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page), nil, &items); err != nil {
			return err
		}
		if len(items) == 0 || !more(items) || len(items) < 100 {
			return nil
		}
	}
}

// send creates the blueprint's issues, unless the file no longer holds the content named by
// approved. The order is: every issue without a label, the parent links, the dependencies, and
// last the trigger label, so the factory never starts on half a plan. Each step is repeatable.
func (s *sender) send(ctx context.Context, path, approved, label string) ([]Sent, error) {
	b, err := Load(path)
	if err != nil {
		return nil, err
	}
	if approved != "" && b.Hash() != approved {
		return nil, errChanged
	}
	if b.Sent {
		return nil, fmt.Errorf("this blueprint was already sent as #%d", b.all()[0].Number)
	}
	repo := "repos/" + b.Repository
	var info struct {
		HasIssues   bool            `json:"has_issues"`
		Archived    bool            `json:"archived"`
		Permissions map[string]bool `json:"permissions"`
	}
	if err := s.api(ctx, "GET", repo, nil, &info); err != nil {
		return nil, fmt.Errorf("nothing was created: %w", err)
	}
	switch {
	case info.Archived || !info.HasIssues:
		return nil, fmt.Errorf("nothing was created: %s takes no issues", b.Repository)
	case info.Permissions != nil && !info.Permissions["triage"] && !info.Permissions["push"]:
		return nil, fmt.Errorf("nothing was created: your GitHub login may not set labels on %s, and the factory starts only on a labelled issue", b.Repository)
	}

	created, err := s.create(ctx, path, repo, b)
	if err != nil {
		return nil, resumable(err)
	}
	if b.Feature != nil {
		if err := s.link(ctx, repo, b, created); err != nil {
			return nil, resumable(err)
		}
	}
	first := b.all()[0]
	if err := s.api(ctx, "POST", fmt.Sprintf("%s/issues/%d/labels", repo, first.Number), map[string]any{"labels": []string{label}}, nil); err != nil {
		return nil, resumable(fmt.Errorf("the label %s on #%d: %w", label, first.Number, err))
	}
	s.log(fmt.Sprintf("labelled #%d %s", first.Number, label))
	b.Sent = true
	var out []Sent
	for _, i := range b.all() {
		out = append(out, Sent{i.ID, i.Number, created[i.ID].URL})
	}
	if err := b.record(path); err != nil {
		// Everything is on GitHub: saying it failed would invite a second send.
		s.log("the blueprint was sent, but the file could not be marked as sent: " + err.Error())
	}
	return out, nil
}

func resumable(err error) error {
	return fmt.Errorf("stopped before the factory was started: %w. Send again to go on: nothing is created twice", err)
}

// create makes the missing issues and gives every issue as GitHub has it, by id.
func (s *sender) create(ctx context.Context, path, repo string, b *Blueprint) (map[string]ghIssue, error) {
	out := map[string]ghIssue{}
	found := map[string]ghIssue{}
	if b.SendID == "" {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, err
		}
		b.SendID = fmt.Sprintf("%010d-%s", s.now().Unix(), hex.EncodeToString(random[:]))
		if err := b.record(path); err != nil { // before anything is created under it
			return nil, err
		}
	} else if err := s.lost(ctx, repo, b, found); err != nil {
		return nil, err
	}
	for _, i := range b.all() {
		if i.Number != 0 {
			var got ghIssue
			if err := s.api(ctx, "GET", fmt.Sprintf("%s/issues/%d", repo, i.Number), nil, &got); err != nil {
				return nil, err
			}
			if !strings.Contains(got.Body, marker(b.SendID, i)) {
				return nil, fmt.Errorf("#%d is not the issue this blueprint created for %s: correct its number in the file", i.Number, i.name())
			}
			out[i.ID] = got
			s.kept(got, i)
			continue
		}
		got, ok := found[i.ID]
		if ok {
			s.kept(got, i)
		} else {
			// No label: the trigger comes last.
			body := map[string]any{"title": i.Title, "body": i.Body + "\n\n" + marker(b.SendID, i)}
			if err := s.api(ctx, "POST", repo+"/issues", body, &got); err != nil {
				return nil, fmt.Errorf("creating %s: %w", i.name(), err)
			}
			if got.Number == 0 || got.ID == 0 {
				return nil, fmt.Errorf("creating %s: GitHub's answer has no issue number", i.name())
			}
			s.log(fmt.Sprintf("created #%d for %s", got.Number, i.name()))
		}
		i.Number = got.Number
		out[i.ID] = got
		if err := b.record(path); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (i *Issue) name() string {
	if i.ID == "" {
		return "the parent"
	}
	return i.ID
}

// kept says when an issue of an earlier attempt holds another text than the file does now.
func (s *sender) kept(got ghIssue, i *Issue) {
	text, _, _ := strings.Cut(strings.ReplaceAll(got.Body, "\r\n", "\n"), markerPrefix)
	if got.Title != i.Title || strings.TrimSpace(text) != i.Body {
		s.log(fmt.Sprintf("#%d was created earlier and keeps its text on GitHub, which differs from the file: edit it there", got.Number))
	}
}

// lost finds the issues of an earlier attempt that have no number in the file: GitHub made them,
// but the answer never came or could not be written down. The issue list is used and not search,
// which lags behind. Only the user's own issues count, as anyone can copy a marker.
func (s *sender) lost(ctx context.Context, repo string, b *Blueprint, found map[string]ghIssue) error {
	want := map[string]*Issue{}
	for _, i := range b.all() {
		if i.Number == 0 {
			want[marker(b.SendID, i)] = i
		}
	}
	if len(want) == 0 {
		return nil
	}
	var me struct {
		Login string `json:"login"`
	}
	if err := s.api(ctx, "GET", "user", nil, &me); err != nil {
		return err
	}
	stamp, _, _ := strings.Cut(b.SendID, "-")
	began, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return err
	}
	oldest := time.Unix(began, 0).Add(-time.Hour) // the two clocks may differ
	return s.list(ctx, repo+"/issues?state=all&sort=created&direction=desc", func(items []ghIssue) bool {
		for _, got := range items {
			if got.CreatedAt.Before(oldest) {
				return false
			}
			if got.PullRequest != nil || me.Login == "" || got.User.Login != me.Login {
				continue
			}
			for m, i := range want {
				if strings.HasSuffix(strings.TrimSpace(got.Body), m) {
					// The oldest wins, should there ever be two.
					found[i.ID] = got
				}
			}
		}
		return true
	})
}

// link adds the sub-issue links and then the dependencies that are not there yet.
func (s *sender) link(ctx context.Context, repo string, b *Blueprint, created map[string]ghIssue) error {
	existing := func(path string) (map[int64]bool, error) {
		have := map[int64]bool{}
		err := s.list(ctx, path, func(items []ghIssue) bool {
			for _, i := range items {
				have[i.ID] = true
			}
			return true
		})
		return have, err
	}
	subs := fmt.Sprintf("%s/issues/%d/sub_issues", repo, b.Feature.Number)
	have, err := existing(subs)
	if err != nil {
		return err
	}
	for _, i := range b.Issues {
		if id := created[i.ID].ID; !have[id] {
			if err := s.api(ctx, "POST", subs, map[string]any{"sub_issue_id": id}, nil); err != nil {
				return fmt.Errorf("linking #%d to its parent: %w", i.Number, err)
			}
		}
	}
	s.log(fmt.Sprintf("linked %s to #%d", plural(len(b.Issues), "sub-issue"), b.Feature.Number))
	for _, i := range b.Issues {
		if len(i.WaitsFor) == 0 {
			continue
		}
		path := fmt.Sprintf("%s/issues/%d/dependencies/blocked_by", repo, i.Number)
		have, err := existing(path)
		if err != nil {
			return err
		}
		for _, w := range i.WaitsFor {
			if id := created[w].ID; !have[id] {
				if err := s.api(ctx, "POST", path, map[string]any{"issue_id": id}, nil); err != nil {
					return fmt.Errorf("the dependency of #%d on #%d: %w", i.Number, created[w].Number, err)
				}
			}
		}
		s.log(fmt.Sprintf("#%d waits for %s", i.Number, plural(len(i.WaitsFor), "issue")))
	}
	return nil
}

func newSender(run Runner, b *Blueprint, log func(string)) *sender {
	writes := len(b.all()) + len(b.Issues)
	for _, i := range b.Issues {
		writes += len(i.WaitsFor)
	}
	pause := func(context.Context) {}
	if writes > 40 { // GitHub limits how fast content is created
		pause = func(ctx context.Context) {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
	return &sender{run: run, now: time.Now, pause: pause, log: log}
}
