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
	c.SysProcAttr = ownGroup()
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
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
	User struct {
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
	if ctx.Err() != nil {
		return errors.New("interrupted")
	}
	// An interrupt stops between requests: a request that was cut off may or may not have counted.
	out, err := s.run(context.WithoutCancel(ctx), in, args...)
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
// last the trigger label, so the factory never starts on half a plan. Each step is repeatable. A
// send that goes on where another stopped first compares GitHub with the file.
func (s *sender) send(ctx context.Context, path, approved, label string) ([]Sent, error) {
	release, err := lock(path)
	if err != nil {
		return nil, err
	}
	defer release()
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

	first := b.all()[0]
	created, have, started := map[string]ghIssue{}, links{}, false
	if b.SendID != "" {
		if created, err = s.earlier(ctx, path, repo, b); err != nil {
			return nil, resumable(err)
		}
		var differ []string
		if have, differ, err = s.compare(ctx, repo, b, created); err != nil {
			return nil, resumable(err)
		}
		started = created[first.ID].labelled(label)
		switch {
		case started:
			s.log(fmt.Sprintf("#%d has the label %s already: the factory may have started", first.Number, label))
			for _, d := range differ {
				s.log("GitHub differs from the file: " + d)
			}
		case len(differ) > 0:
			return nil, fmt.Errorf("the factory was not started: an earlier send created issues that differ from the file.\n- %s\nMake the two agree, by a change on GitHub or in the file, then send again", strings.Join(differ, "\n- "))
		}
	}
	if err := s.create(ctx, path, repo, b, created); err != nil {
		return nil, resumable(err)
	}
	if b.Feature != nil {
		if err := s.link(ctx, repo, b, created, have); err != nil {
			return nil, resumable(err)
		}
	}
	if !started {
		if err := s.label(ctx, repo, first.Number, label); err != nil {
			return nil, err
		}
	}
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

// label starts the factory. When the answer is an error, the issue tells whether it did.
func (s *sender) label(ctx context.Context, repo string, number int, label string) error {
	path := fmt.Sprintf("%s/issues/%d", repo, number)
	err := s.api(ctx, "POST", path+"/labels", map[string]any{"labels": []string{label}}, nil)
	if err != nil {
		err = fmt.Errorf("the label %s on #%d: %w", label, number, err)
		var now ghIssue
		if s.api(ctx, "GET", path, nil, &now) != nil {
			return fmt.Errorf("the factory may have started: %w. Everything else is done. Send again to go on: nothing is created twice", err)
		}
		if !now.labelled(label) {
			return resumable(err)
		}
	}
	s.log(fmt.Sprintf("labelled #%d %s", number, label))
	return nil
}

func (i ghIssue) labelled(label string) bool {
	for _, l := range i.Labels {
		if strings.EqualFold(l.Name, label) {
			return true
		}
	}
	return false
}

// partial is whether an earlier send began and did not end.
func (b *Blueprint) partial() bool { return b.SendID != "" && !b.Sent }

const partialNote = "An earlier send of this file did not end, so some of its issues may be on GitHub already. Send this same file again to go on: nothing is created twice."

// create makes the issues that are not in created, and adds them to it.
func (s *sender) create(ctx context.Context, path, repo string, b *Blueprint, created map[string]ghIssue) error {
	if b.SendID == "" {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		b.SendID = fmt.Sprintf("%010d-%s", s.now().Unix(), hex.EncodeToString(random[:]))
		if err := b.record(path); err != nil { // before anything is created under it
			return err
		}
	}
	for _, i := range b.all() {
		if _, ok := created[i.ID]; ok {
			continue
		}
		// No label: the trigger comes last.
		var got ghIssue
		if err := s.api(ctx, "POST", repo+"/issues", map[string]any{"title": i.Title, "body": b.text(i)}, &got); err != nil {
			return fmt.Errorf("creating %s: %w", i.name(), err)
		}
		if got.Number == 0 || got.ID == 0 {
			return fmt.Errorf("creating %s: GitHub's answer has no issue number", i.name())
		}
		s.log(fmt.Sprintf("created #%d for %s", got.Number, i.name()))
		i.Number = got.Number
		created[i.ID] = got
		if err := b.record(path); err != nil {
			return err
		}
	}
	return nil
}

// text is an issue's body as it is sent.
func (b *Blueprint) text(i *Issue) string { return i.Body + "\n\n" + marker(b.SendID, i) }

// earlier gives the issues an earlier attempt created, by id, and writes down the numbers the
// file does not have.
func (s *sender) earlier(ctx context.Context, path, repo string, b *Blueprint) (map[string]ghIssue, error) {
	found := map[string]ghIssue{}
	if err := s.lost(ctx, repo, b, found); err != nil {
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
			found[i.ID] = got
		} else if got, ok := found[i.ID]; ok {
			i.Number = got.Number
		}
	}
	return found, b.record(path)
}

// links are the ids of the issues GitHub links already.
type links struct {
	subs  map[int64]bool            // to the parent
	waits map[string]map[int64]bool // that an issue waits for, by our id
}

// compare says where the issues of an earlier attempt differ from the file, one line each, and
// gives their links. What is only missing on GitHub is no difference: send adds it.
func (s *sender) compare(ctx context.Context, repo string, b *Blueprint, created map[string]ghIssue) (links, []string, error) {
	var differ []string
	say := func(format string, args ...any) { differ = append(differ, fmt.Sprintf(format, args...)) }
	for _, i := range b.all() {
		got, ok := created[i.ID]
		if !ok {
			continue
		}
		if got.Title != i.Title {
			say("#%d (%s) has another title: %q", got.Number, i.name(), got.Title)
		}
		if strings.TrimSpace(strings.ReplaceAll(got.Body, "\r\n", "\n")) != b.text(i) {
			say("#%d (%s) has another text", got.Number, i.name())
		}
		if got.State == "closed" {
			say("#%d (%s) is closed", got.Number, i.name())
		}
	}
	have := links{waits: map[string]map[int64]bool{}}
	if b.Feature == nil {
		return have, differ, nil
	}
	// read lists the linked issues and calls extra for those the file does not name.
	read := func(path string, wanted []string, extra func(ghIssue)) (map[int64]bool, error) {
		known, ids := map[int64]bool{}, map[int64]bool{}
		for _, id := range wanted {
			if got, ok := created[id]; ok {
				known[got.ID] = true
			}
		}
		err := s.list(ctx, path, func(items []ghIssue) bool {
			for _, i := range items {
				ids[i.ID] = true
				if !known[i.ID] {
					extra(i)
				}
			}
			return true
		})
		return ids, err
	}
	var err error
	if parent, ok := created[""]; ok {
		var all []string
		for _, i := range b.Issues {
			all = append(all, i.ID)
		}
		have.subs, err = read(fmt.Sprintf("%s/issues/%d/sub_issues", repo, parent.Number), all, func(x ghIssue) {
			say("#%d (%s) is a sub-issue of #%d, and the file does not have it", x.Number, x.Title, parent.Number)
		})
		if err != nil {
			return have, nil, err
		}
	}
	for _, i := range b.Issues {
		if got, ok := created[i.ID]; ok {
			have.waits[i.ID], err = read(fmt.Sprintf("%s/issues/%d/dependencies/blocked_by", repo, got.Number), i.WaitsFor, func(x ghIssue) {
				say("#%d (%s) waits for #%d, and in the file it does not", got.Number, i.name(), x.Number)
			})
			if err != nil {
				return have, nil, err
			}
		}
	}
	return have, differ, nil
}

func (i *Issue) name() string {
	if i.ID == "" {
		return "the parent"
	}
	return i.ID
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
				if strings.Contains(got.Body, m) {
					// The oldest wins, should there ever be two.
					found[i.ID] = got
				}
			}
		}
		return true
	})
}

// link adds the sub-issue links and then the dependencies that are not there yet.
func (s *sender) link(ctx context.Context, repo string, b *Blueprint, created map[string]ghIssue, have links) error {
	for _, i := range b.Issues {
		if id := created[i.ID].ID; !have.subs[id] {
			if err := s.api(ctx, "POST", fmt.Sprintf("%s/issues/%d/sub_issues", repo, b.Feature.Number), map[string]any{"sub_issue_id": id}, nil); err != nil {
				return fmt.Errorf("linking #%d to its parent: %w", i.Number, err)
			}
		}
	}
	s.log(fmt.Sprintf("linked %s to #%d", plural(len(b.Issues), "sub-issue"), b.Feature.Number))
	for _, i := range b.Issues {
		if len(i.WaitsFor) == 0 {
			continue
		}
		for _, w := range i.WaitsFor {
			if id := created[w].ID; !have.waits[i.ID][id] {
				if err := s.api(ctx, "POST", fmt.Sprintf("%s/issues/%d/dependencies/blocked_by", repo, i.Number), map[string]any{"issue_id": id}, nil); err != nil {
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
