package controller

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

// The fake world of the end-to-end tests: Kubernetes (Agents, Secrets, ConfigMaps) in memory
// behind the Kube interface, and GitHub (REST and GraphQL), kagent (gRPC-Web sessions and A2A
// tasks) behind one http.RoundTripper, with the clock moved by hand. The fake agents act
// on GitHub the way the MCP server would make them act (labels, commits, statuses, reviews), at
// the moment a turn is sent. Nothing here touches a network, a cluster or GitHub.

const repoName = "o/r"
const now0 = 1_900_000_000.0
const cve = "CVE-2099-1234"

var appOfInstallation = map[int64]string{11: "author", 12: "reviewer", 13: "merger", 14: "gate"}
var installationOfApp = map[string]int64{"author": 11, "reviewer": 12, "merger": 13, "gate": 14}

func shaOf(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

type clock struct{ t float64 }

type fUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type fLabel struct {
	Name string `json:"name"`
}

type fRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

// fItem is an issue or a pull request (they share GitHub's numbers).
type fItem struct {
	Number   int      `json:"number"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	State    string   `json:"state"`
	User     fUser    `json:"user"`
	Labels   []fLabel `json:"labels"`
	HTMLURL  string   `json:"html_url"`
	Updated  string   `json:"updated_at"`
	isPR     bool
	Draft    bool    `json:"-"`
	MergedAt *string `json:"-"`
	NodeID   string  `json:"-"`
	Head     fRef    `json:"-"`
	Base     fRef    `json:"-"`
	Reason   string  `json:"state_reason,omitempty"`
	basedOn  string  // the commit of a feature branch the head holds
	conflict bool    // GitHub reports a conflict with the base
}

func (i *fItem) json() map[string]any {
	raw, _ := json.Marshal(i)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if i.isPR {
		m["draft"] = i.Draft
		m["merged_at"] = i.MergedAt
		m["node_id"] = i.NodeID
		m["head"] = i.Head
		m["base"] = i.Base
	}
	return m
}

type fComment struct {
	ID          int64  `json:"id"`
	Body        string `json:"body"`
	User        fUser  `json:"user"`
	CreatedAt   string `json:"created_at"`
	HTMLURL     string `json:"html_url,omitempty"`
	Association string `json:"author_association,omitempty"`
}

type fEvent struct {
	Event string `json:"event"`
	Label fLabel `json:"label"`
	Actor fUser  `json:"actor"`
	At    string `json:"created_at,omitempty"`
}

type fCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
	} `json:"commit"`
}

func newCommit(sha, message string) *fCommit {
	c := &fCommit{SHA: sha}
	c.Commit.Message = message
	return c
}

type fStatus struct {
	Creator     fUser   `json:"creator"`
	Context     string  `json:"context"`
	State       string  `json:"state"`
	Description string  `json:"description"`
	CreatedAt   string  `json:"created_at"`
	TargetURL   *string `json:"target_url"`
}

type fReview struct {
	ID       int64  `json:"id"`
	CommitID string `json:"commit_id"`
	User     fUser  `json:"user"`
	Body     string `json:"body"`
	State    string `json:"state"`
	HTMLURL  string `json:"html_url"`
}

type fTask struct {
	session, state, agent, text string
}

type send struct{ agent, session, text string }

type world struct {
	t     *testing.T
	clock *clock
	// repo is the repository the fake GitHub serves; tokenRepos the names a token must cover.
	repo       string
	tokenRepos string
	// Kubernetes
	agents           map[string]map[string]any
	harnesses        map[string]map[string]any // GetHarness and CreateHarness; newWorld adds kfactory (claude)
	harnessCalls     int                       // GetHarness and CreateHarness calls
	agentOrder       []string
	secrets          map[string]map[string]string
	configmaps       map[string]map[string]string
	configmapWrites  [][2]string
	agentSpecPatches []struct {
		name string
		spec map[string]any
	}
	lag              bool // kagent has not yet seen a spec change
	failConfigMapPut bool // writes to ConfigMaps answer 500
	// GitHub
	commits        map[string]*fCommit
	branches       map[string]string
	items          map[int]*fItem
	comments       map[int][]*fComment
	events         map[int][]fEvent
	prCommits      map[int][]string
	statuses       map[string][]*fStatus
	reviews        map[int][]*fReview
	reviewComments map[int64][]map[string]any
	contents       map[[2]string]string // (path, sha) -> text
	requested      map[int][]string
	merges         []map[string]any
	updates        []map[string]any
	graphqlCalls   []string
	minted         []struct {
		app   string
		perms map[string]any
	}
	ghCalls      [][3]string // method, path, app
	nextNumber   int
	nextID       int64
	behindBy     int
	baseConflict bool
	mergeAnswer  *struct {
		status int
		body   map[string]any
	}
	githubHook func(method, path string, query url.Values, body map[string]any, app string) (int, any, bool)
	// kagent
	sessions        map[string]string
	sessionCount    int
	agentUIDs       int
	tasks           map[string]*fTask
	taskOrder       []string
	sends           []send
	deletedSessions []string
	refused         [][2]string
	sessionRequests map[string]string
	hold            func(agent, text string) bool
	// scripts for the fake agents
	specScript    []string
	route         string
	ci            map[int]map[string]string // round -> context -> state ("" for none); default all success
	verdicts      map[[2]string]string      // (role, round) -> verdict; default pass
	findings      int
	patchLine     string
	authorScript  map[int][]string
	gateLogin     string // who the gate comments as
	declineReason func(number int, head string) string
	files         []map[string]any
	act           func(agent, text string)
	setStatus     func(sha, context, state, description string)
	// feature branches
	subs      map[int][]int       // issue -> its sub-issues
	blockedBy map[int][]int       // issue -> the issues it is blocked by
	elsewhere map[int]string      // issue -> the other repository it is in
	branchLog map[string][]string // branch -> its commits since it was made
	routes    map[int]string      // issue -> what the router says, instead of route
}

func newWorld(t *testing.T, c *clock) *world {
	w := &world{t: t, clock: c, repo: repoName, tokenRepos: `["r"]`,
		agents: map[string]map[string]any{}, secrets: map[string]map[string]string{}, configmaps: map[string]map[string]string{},
		harnesses: map[string]map[string]any{"kfactory": {"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Harness",
			"metadata": map[string]any{"name": "kfactory"}, "spec": map[string]any{"claude": map[string]any{},
				"substrate": map[string]any{"workerPoolRef": map[string]any{"name": "kfactory-pool"}}}}},
		commits: map[string]*fCommit{}, branches: map[string]string{}, items: map[int]*fItem{}, comments: map[int][]*fComment{},
		events: map[int][]fEvent{}, prCommits: map[int][]string{}, statuses: map[string][]*fStatus{}, reviews: map[int][]*fReview{},
		reviewComments: map[int64][]map[string]any{}, contents: map[[2]string]string{}, requested: map[int][]string{},
		nextNumber: 1, nextID: 1000,
		sessions: map[string]string{}, tasks: map[string]*fTask{}, sessionRequests: map[string]string{},
		specScript: []string{"accept"}, route: "class=low",
		ci: map[int]map[string]string{}, verdicts: map[[2]string]string{}, authorScript: map[int][]string{}, gateLogin: "kfactory-author[bot]",
		subs: map[int][]int{}, blockedBy: map[int][]int{}, elsewhere: map[int]string{}, branchLog: map[string][]string{}, routes: map[int]string{},
	}
	main := shaOf("main-0")
	w.commits[main] = newCommit(main, "initial")
	w.branches["main"] = main
	// The repository starts with the starter definition, as kfactory init writes it.
	files, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	for p, text := range files {
		w.contents[[2]string{p, main}] = text
	}
	w.declineReason = func(int, string) string { return "The reviewer asks for a change the criteria do not need." }
	w.act = w.defaultAct
	w.setStatus = w.defaultSetStatus
	return w
}

// pushMain makes a new default branch head: the old head's files with files changed ("" with
// remove true removes).
func (w *world) pushMain(files map[string]*string) string {
	old := w.branches["main"]
	sha := shaOf(fmt.Sprintf("main-%d", len(w.commits)))
	w.commits[sha] = newCommit(sha, "change main")
	for k, text := range w.contents {
		if k[1] == old {
			w.contents[[2]string{k[0], sha}] = text
		}
	}
	for p, text := range files {
		if text == nil {
			delete(w.contents, [2]string{p, sha})
		} else {
			w.contents[[2]string{p, sha}] = *text
		}
	}
	w.branches["main"] = sha
	return sha
}

func (w *world) stamp() string { return iso(w.clock.t) }

func (w *world) nid() int64 {
	w.nextID++
	return w.nextID
}

func (w *world) newIssue(title, body, labeler string) int {
	if title == "" {
		title = "Add a greeting"
	}
	if body == "" {
		body = "Please add a greeting."
	}
	if labeler == "" {
		labeler = "alice"
	}
	n := w.nextNumber
	w.nextNumber++
	w.items[n] = &fItem{Number: n, Title: title, Body: body, State: "open", User: fUser{labeler, "User"},
		Labels: []fLabel{{"kfactory"}}, HTMLURL: fmt.Sprintf("https://github.com/%s/issues/%d", repoName, n)}
	w.comments[n] = []*fComment{}
	w.events[n] = []fEvent{{Event: "labeled", Label: fLabel{"kfactory"}, Actor: fUser{labeler, "User"}}}
	return n
}

func (w *world) labelsOf(n int) []string {
	var out []string
	for _, l := range w.items[n].Labels {
		out = append(out, l.Name)
	}
	return out
}

func (w *world) hasLabel(n int, name string) bool { return slices.Contains(w.labelsOf(n), name) }

func (w *world) addLabel(n int, name string) {
	if !w.hasLabel(n, name) {
		w.items[n].Labels = append(w.items[n].Labels, fLabel{name})
	}
}

func (w *world) removeLabel(n int, name string) {
	var keep []fLabel
	for _, l := range w.items[n].Labels {
		if l.Name != name {
			keep = append(keep, l)
		}
	}
	w.items[n].Labels = keep
}

func (w *world) comment(n int, body, login string, bot bool) *fComment {
	typ := "User"
	if bot {
		typ = "Bot"
	}
	c := &fComment{ID: w.nid(), Body: body, User: fUser{login, typ}, CreatedAt: w.stamp()}
	w.comments[n] = append(w.comments[n], c)
	return c
}

func (w *world) defaultSetStatus(sha, context, state, description string) {
	app := "reviewer"
	if context == cDecision || context == cDefinition {
		app = "merger"
	}
	w.statuses[sha] = append(w.statuses[sha], &fStatus{Creator: fUser{"kfactory-" + app + "[bot]", "Bot"}, Context: context, State: state, Description: description, CreatedAt: w.stamp()})
}

func (w *world) prForIssue(n int) *fItem {
	var found *fItem
	numbers := make([]int, 0, len(w.items))
	for k := range w.items {
		numbers = append(numbers, k)
	}
	sort.Ints(numbers)
	for _, k := range numbers {
		if p := w.items[k]; p.isPR && p.Head.Ref == fmt.Sprintf("kfactory/issue-%d", n) {
			found = p
		}
	}
	return found
}

func (w *world) latest(sha string) map[string]*fStatus {
	out := map[string]*fStatus{}
	for _, s := range w.statuses[sha] {
		out[s.Context] = s
	}
	return out
}

func (w *world) gateOn(n int) bool {
	p := w.prForIssue(n)
	if p == nil {
		return false
	}
	_, ok := w.latest(p.Head.SHA)[cDecision]
	return ok
}

// release ends every held turn; with act false the turn ends without doing anything.
func (w *world) release(act bool) {
	w.hold = nil
	for _, id := range w.taskOrder {
		t := w.tasks[id]
		if t.state == "TASK_STATE_WORKING" {
			t.state = "TASK_STATE_COMPLETED"
			if act {
				w.act(t.agent, t.text)
			}
		}
	}
}

func (w *world) turns(role string) []send {
	var out []send
	for _, s := range w.sends {
		if role == "" || strings.HasPrefix(s.agent, role+"-") {
			out = append(out, s)
		}
	}
	return out
}

// agentsBy is the Agents whose label (lRole, lKind) is value, in creation order.
func (w *world) agentsBy(label, value string) []map[string]any {
	var out []map[string]any
	for _, name := range w.agentOrder {
		if a := w.agents[name]; labelsOf(a)[label] == value {
			out = append(out, a)
		}
	}
	return out
}

func labelsOf(a map[string]any) map[string]any {
	m := a["metadata"].(map[string]any)
	l, _ := m["labels"].(map[string]any)
	return l
}

func notesOf(a map[string]any) map[string]any {
	m := a["metadata"].(map[string]any)
	n, ok := m["annotations"].(map[string]any)
	if !ok {
		n = map[string]any{}
		m["annotations"] = n
	}
	return n
}

func nameOf(a map[string]any) string { return a["metadata"].(map[string]any)["name"].(string) }

func inlineOf(a map[string]any) map[string]any {
	return a["spec"].(map[string]any)["template"].(map[string]any)["inline"].(map[string]any)
}

func (w *world) prCommitsOf(n int) []Commit {
	var out []Commit
	for _, s := range w.prCommits[n] {
		var c Commit
		c.SHA = s
		c.Commit.Message = w.commits[s].Commit.Message
		out = append(out, c)
	}
	return out
}

// defaultAct is what a turn does on GitHub through the MCP server.
func (w *world) defaultAct(agentName, text string) {
	agent := w.agents[agentName]
	labels, notes := labelsOf(agent), notesOf(agent)
	role, kind := labels[lRole].(string), labels[lKind].(string)
	n, _ := strconv.Atoi(labels[lIssue].(string))
	switch kind {
	case "gate":
		what := "accept"
		if len(w.specScript) > 0 {
			what, w.specScript = w.specScript[0], w.specScript[1:]
		}
		switch what {
		case "ask":
			w.comment(n, questionsHeading+"\n\nWhich language should the greeting be in?", w.gateLogin, true)
			w.addLabel(n, "kfactory:needs-info")
		case "accept":
			w.comment(n, criteriaHeading+"\n\n- it greets", w.gateLogin, true)
			w.addLabel(n, "kfactory:ready")
		}
		// "nothing": the turn ends with no effect
	case "author":
		rnd, _ := strconv.Atoi(notes[aRound].(string))
		what := "commit"
		if script := w.authorScript[rnd]; len(script) > 0 {
			what, w.authorScript[rnd] = script[0], script[1:]
		}
		pr := w.prForIssue(n)
		switch what {
		case "decline":
			reason := w.declineReason(pr.Number, pr.Head.SHA)
			c := w.comment(pr.Number, fmt.Sprintf("**kfactory author: no change in round %d**\n\n%s", rnd, reason), "kfactory-author[bot]", true)
			c.HTMLURL = fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-%d", repoName, pr.Number, c.ID)
		case "forged":
			w.comment(pr.Number, fmt.Sprintf("**kfactory author: no change in round %d**\n\nforged", rnd), "mallory", false)
		case "commit":
			if strings.HasPrefix(str(notes[aTurnFor]), "resolve-") {
				w.baseConflict = false
				pr.conflict = false
				if pr.Base.Ref == "main" {
					w.behindBy = 0
				}
				pr.basedOn = w.branches[pr.Base.Ref]
			}
			w.authorCommit(n, rnd, str(notes[aBase]))
		}
		// "same": the server answered with the commit already at the head; nothing changes
	case "router":
		route := w.route
		if own := w.routes[n]; own != "" {
			route = own
		}
		w.setStatus(labels[lHead].(string), cRoute, "success", route)
	case "reviewer":
		head := labels[lHead].(string)
		prN, _ := strconv.Atoi(labels[lPR].(string))
		rnd := prRound(w.prCommitsOf(prN))
		verdict := w.verdicts[[2]string{role, strconv.Itoa(rnd)}]
		if verdict == "" {
			verdict = "pass"
		}
		review := &fReview{ID: w.nid(), CommitID: head, User: fUser{"kfactory-reviewer[bot]", "Bot"},
			Body: fmt.Sprintf("**kfactory %s review: %s**\n\nDetails.", role, verdict), State: "COMMENTED",
			HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d#review-%d", repoName, prN, w.nextID)}
		if role == "security" && verdict == "pass" && w.patchLine != "" {
			review.Body = strings.Replace(review.Body, "\n\n", "\n"+w.patchLine+"\n\n", 1)
		}
		w.reviews[prN] = append(w.reviews[prN], review)
		count := 0
		if role == "security" || role == "appsec" {
			count = w.findings
		}
		w.reviewComments[review.ID] = []map[string]any{}
		for i := 0; i < count; i++ {
			w.reviewComments[review.ID] = append(w.reviewComments[review.ID], map[string]any{"id": i})
		}
		state := "failure"
		if verdict == "pass" {
			state = "success"
		}
		w.setStatus(head, "kfactory/"+role, state, verdict)
	}
}

func (w *world) authorCommit(n, rnd int, base string) {
	if base == "" {
		base = "main"
	}
	branch := fmt.Sprintf("kfactory/issue-%d", n)
	message := fmt.Sprintf("Round %d change for #%d\n\nKfactory-Round: %d", rnd, n, rnd)
	sha := shaOf(fmt.Sprintf("%s-%d-%d", branch, rnd, len(w.commits)))
	w.commits[sha] = newCommit(sha, message)
	w.branches[branch] = sha
	pr := w.prForIssue(n)
	if pr == nil {
		number := w.nextNumber
		w.nextNumber++
		pr = &fItem{Number: number, State: "open", Draft: true, NodeID: fmt.Sprintf("PR_%d", number), isPR: true,
			Title: fmt.Sprintf("Fix #%d", n), Body: fmt.Sprintf("Work for the issue.\n\nCloses #%d", n), Labels: []fLabel{},
			Head: fRef{branch, sha}, Base: fRef{base, w.branches[base]}, basedOn: w.branches[base],
			HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", repoName, number), User: fUser{"kfactory-author[bot]", "Bot"}}
		w.items[number] = pr
		w.comments[number] = []*fComment{}
		w.prCommits[number] = []string{}
	}
	pr.Head.SHA = sha
	w.prCommits[pr.Number] = append(w.prCommits[pr.Number], sha)
	ci, ok := w.ci[rnd]
	if !ok {
		ci = map[string]string{"ci": "success", "security-scan": "success"}
	}
	for _, context := range slices.Sorted(maps.Keys(ci)) {
		if state := ci[context]; state != "" {
			w.setStatus(sha, context, state, "")
		}
	}
}

// issueJSON is an issue with what GitHub says about its sub-issues and dependencies.
func (w *world) issueJSON(n int) map[string]any {
	m := w.items[n].json()
	if w.items[n].isPR {
		return m
	}
	repo := "https://api.github.com/repos/" + w.repo
	m["repository_url"] = repo
	if other := w.elsewhere[n]; other != "" {
		m["repository_url"] = "https://api.github.com/repos/" + other
	}
	m["sub_issues_summary"] = map[string]any{"total": len(w.subs[n])}
	m["issue_dependencies_summary"] = map[string]any{"total_blocked_by": len(w.blockedBy[n])}
	for parent, subs := range w.subs {
		if slices.Contains(subs, n) {
			m["parent_issue_url"] = fmt.Sprintf("%s/issues/%d", repo, parent)
		}
	}
	return m
}

// newSub makes an unlabelled sub-issue of parent, blocked by the given issues.
func (w *world) newSub(parent int, title string, blockedBy ...int) int {
	n := w.newIssue(title, "", "")
	w.items[n].Labels, w.events[n] = []fLabel{}, []fEvent{}
	w.subs[parent] = append(w.subs[parent], n)
	w.blockedBy[n] = blockedBy
	return n
}

// retarget points a pull request at another base, as a person does.
func (w *world) retarget(pr *fItem, base string) {
	pr.Base.Ref = base
	w.events[pr.Number] = append(w.events[pr.Number], fEvent{Event: "base_ref_changed"})
}

// pullAt is the pull request at a head, nil without one.
func (w *world) pullAt(head string) *fItem {
	for _, p := range w.items {
		if p.isPR && p.Head.SHA == head {
			return p
		}
	}
	return nil
}

// behindFeature is how many commits of a feature branch the pull request at head lacks.
func (w *world) behindFeature(branch, head string) int {
	if p := w.pullAt(head); p != nil {
		return len(w.branchLog[branch]) - 1 - slices.Index(w.branchLog[branch], p.basedOn)
	}
	w.t.Errorf("compare %s...%s: no such pull request", branch, head)
	return 0
}

// mergeInto squashes a pull request into its feature branch. The issue stays open: closing words
// only work for the default branch.
func (w *world) mergeInto(pr *fItem, message string) {
	branch := pr.Base.Ref
	sha := shaOf(fmt.Sprintf("squash-%d", len(w.commits)))
	w.commits[sha] = newCommit(sha, message)
	w.branches[branch] = sha
	w.branchLog[branch] = append(w.branchLog[branch], sha)
	stamp := w.stamp()
	pr.State, pr.MergedAt = "closed", &stamp
}

// openPull opens the pull request the controller asks for. CI passes on its head.
func (w *world) openPull(body map[string]any) *fItem {
	number := w.nextNumber
	w.nextNumber++
	branch, base := str(body["head"]), str(body["base"])
	pr := &fItem{Number: number, State: "open", Draft: body["draft"] == true, NodeID: fmt.Sprintf("PR_%d", number), isPR: true,
		Title: str(body["title"]), Body: str(body["body"]), Labels: []fLabel{}, Head: fRef{branch, w.branches[branch]},
		Base: fRef{base, w.branches[base]}, HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", repoName, number),
		User: fUser{"kfactory-author[bot]", "Bot"}}
	w.items[number], w.comments[number] = pr, []*fComment{}
	w.prCommits[number] = slices.Clone(w.branchLog[branch])
	for _, context := range []string{"ci", "security-scan"} {
		w.setStatus(pr.Head.SHA, context, "success", "")
	}
	return pr
}

// personCommit: a person pushes a commit without a Kfactory-Round trailer; CI passes.
func (w *world) personCommit(n int) string {
	pr := w.prForIssue(n)
	sha := shaOf(fmt.Sprintf("person-%d", len(w.commits)))
	w.commits[sha] = newCommit(sha, "A person's change")
	w.branches[pr.Head.Ref] = sha
	pr.Head.SHA = sha
	w.prCommits[pr.Number] = append(w.prCommits[pr.Number], sha)
	for _, context := range []string{"ci", "security-scan"} {
		w.setStatus(sha, context, "success", "")
	}
	return sha
}

// ---- Kube

func deepCopy(v map[string]any) map[string]any {
	raw, _ := json.Marshal(v)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func (w *world) PutSecret(name string, data map[string]string) error {
	s, ok := w.secrets[name]
	if !ok {
		s = map[string]string{}
		w.secrets[name] = s
	}
	for k, v := range data {
		s[k] = v
	}
	return nil
}

func (w *world) ListAgents() ([]map[string]any, error) {
	out := []map[string]any{}
	for _, name := range w.agentOrder {
		out = append(out, deepCopy(w.agents[name]))
	}
	return out, nil
}

func (w *world) CreateAgent(body map[string]any) (bool, error) {
	name, _, _ := meta(body)
	if _, ok := w.agents[name]; ok {
		return false, nil
	}
	obj := deepCopy(body)
	w.agentUIDs++
	obj["metadata"].(map[string]any)["uid"] = fmt.Sprintf("uid-%d", w.agentUIDs)
	obj["metadata"].(map[string]any)["generation"] = 1.0
	obj["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "observedGeneration": 1.0}}}
	w.agents[name] = obj
	w.agentOrder = append(w.agentOrder, name)
	return true, nil
}

func (w *world) PatchAgent(name string, labels, annotations, spec map[string]any) (map[string]any, error) {
	a, ok := w.agents[name]
	if !ok {
		return nil, fmt.Errorf("patching Agent %s: Kubernetes answered 404: not found", name)
	}
	m := a["metadata"].(map[string]any)
	for kind, values := range map[string]map[string]any{"labels": labels, "annotations": annotations} {
		target, _ := m[kind].(map[string]any)
		if target == nil {
			target = map[string]any{}
			m[kind] = target
		}
		for k, v := range values {
			if v == nil {
				delete(target, k)
			} else {
				target[k] = v
			}
		}
	}
	if len(spec) > 0 {
		// a merge patch: a list is replaced whole. kagent is Ready for the new generation at
		// once, unless a test set lag (then only after observe()).
		w.agentSpecPatches = append(w.agentSpecPatches, struct {
			name string
			spec map[string]any
		}{name, deepCopy(spec)})
		s := a["spec"].(map[string]any)
		for k, v := range deepCopy(spec) {
			s[k] = v
		}
		g, _ := number(m["generation"])
		m["generation"] = g + 1
		if !w.lag {
			w.observe()
		}
	}
	return deepCopy(a), nil
}

func (w *world) GetConfigMap(name string) (map[string]string, bool, error) {
	cm, ok := w.configmaps[name]
	if !ok {
		return nil, false, nil
	}
	out := map[string]string{}
	for k, v := range cm {
		out[k] = v
	}
	return out, true, nil
}

func (w *world) PutConfigMap(name string, data map[string]string) error {
	if w.failConfigMapPut {
		return errors.New("ConfigMap " + name + ": Kubernetes answered 500: etcd is down")
	}
	cm, ok := w.configmaps[name]
	if ok {
		w.configmapWrites = append(w.configmapWrites, [2]string{"PATCH", name})
	} else {
		w.configmapWrites = append(w.configmapWrites, [2]string{"POST", name})
		cm = map[string]string{}
		w.configmaps[name] = cm
	}
	for k, v := range data {
		cm[k] = v
	}
	return nil
}

func (w *world) DeleteAgent(name string) error {
	if _, ok := w.agents[name]; !ok {
		return nil
	}
	delete(w.agents, name)
	for i, n := range w.agentOrder {
		if n == name {
			w.agentOrder = append(w.agentOrder[:i:i], w.agentOrder[i+1:]...)
			break
		}
	}
	return nil
}

// observe: kagent catches up with every spec change, Ready for the current generation.
func (w *world) observe() {
	for _, a := range w.agents {
		g := a["metadata"].(map[string]any)["generation"]
		cond := a["status"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
		cond["observedGeneration"] = g
	}
}

// ---- HTTP

func (w *world) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	status, header, raw := w.http(req.Method, req.URL, body, req.Header)
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(raw)), Request: req,
		ContentLength: int64(len(raw))}, nil
}

func (w *world) http(method string, u *url.URL, body []byte, headers http.Header) (int, http.Header, []byte) {
	switch u.Host {
	case "kagent.test":
		return w.kagent(u.Path, body)
	case "gh.test":
		var parsed map[string]any
		if len(body) > 0 {
			_ = json.Unmarshal(body, &parsed)
		}
		status, answer := w.github(method, u.Path, u.Query(), parsed, headers)
		var raw []byte
		if answer != nil {
			raw, _ = json.Marshal(answer)
		}
		out := http.Header{}
		if method == "GET" && status == 200 {
			sum := md5.Sum(raw)
			etag := `"` + hex.EncodeToString(sum[:]) + `"`
			out.Set("ETag", etag)
			if headers.Get("If-None-Match") == etag {
				return 304, out, nil
			}
		}
		return status, out, raw
	}
	w.t.Errorf("unexpected request %s %s", method, u)
	return 500, nil, nil
}

func (w *world) kagent(p string, body []byte) (int, http.Header, []byte) {
	if strings.HasPrefix(p, "/kagent.api.v1.SessionService/") {
		method := p[strings.LastIndex(p, "/")+1:]
		message := body[5:]
		var answer []byte
		switch method {
		case "CreateSession":
			ref, _ := readField(message, 5)
			agentB, _ := readField(ref, 2)
			reqB, _ := readField(message, 3)
			sid, ok := w.sessionRequests[string(reqB)]
			if !ok {
				w.sessionCount++
				sid = fmt.Sprintf("s%d", w.sessionCount)
				w.sessionRequests[string(reqB)] = sid
				w.sessions[sid] = string(agentB)
			}
			answer = field(1, fieldString(1, sid))
		case "DeleteSession":
			sid, _ := readField(message, 1)
			w.deletedSessions = append(w.deletedSessions, string(sid))
			answer = []byte{}
		default:
			w.t.Errorf("unexpected kagent method %s", method)
		}
		h := http.Header{}
		h.Set("grpc-status", "0")
		return 200, h, grpcWebFrame(answer)
	}
	agent := p[strings.LastIndex(p, "/")+1:]
	var rpc map[string]any
	_ = json.Unmarshal(body, &rpc)
	params := rpc["params"].(map[string]any)
	reply := func(v map[string]any) (int, http.Header, []byte) {
		v["jsonrpc"], v["id"] = "2.0", rpc["id"]
		raw, _ := json.Marshal(v)
		return 200, nil, raw
	}
	switch rpc["method"] {
	case "SendMessage":
		msg := params["message"].(map[string]any)
		sid := msg["contextId"].(string)
		if w.sessions[sid] != agent {
			w.t.Errorf("send to session %s of %s from %s", sid, w.sessions[sid], agent)
		}
		for _, id := range w.taskOrder {
			if t := w.tasks[id]; t.session == sid && t.state == "TASK_STATE_WORKING" {
				w.refused = append(w.refused, [2]string{agent, sid})
				return reply(map[string]any{"error": map[string]any{"message": "resource conflict",
					"data": []any{map[string]any{"metadata": map[string]any{"reason": "KAGENT_TURN_ACTIVE"}}}}})
			}
		}
		text := msg["parts"].([]any)[0].(map[string]any)["text"].(string)
		taskID := fmt.Sprintf("t%d", len(w.tasks)+1)
		w.sends = append(w.sends, send{agent, sid, text})
		w.taskOrder = append(w.taskOrder, taskID)
		if w.hold != nil && w.hold(agent, text) { // the turn stays active until release()
			w.tasks[taskID] = &fTask{session: sid, state: "TASK_STATE_WORKING", agent: agent, text: text}
		} else {
			w.tasks[taskID] = &fTask{session: sid, state: "TASK_STATE_COMPLETED", agent: agent}
			w.act(agent, text)
		}
		return reply(map[string]any{"result": map[string]any{"task": map[string]any{"id": taskID}}})
	case "GetTask":
		id := params["id"].(string)
		t := w.tasks[id]
		return reply(map[string]any{"result": map[string]any{"task": map[string]any{"id": id,
			"status": map[string]any{"state": t.state, "message": map[string]any{"parts": []any{map[string]any{"text": "done"}}}}}}})
	}
	w.t.Errorf("unexpected A2A method %v", rpc["method"])
	return 500, nil, nil
}

func appOf(headers http.Header) string {
	token := headers.Get("Authorization")
	if i := strings.Index(token, " "); i >= 0 {
		token = token[i+1:]
	}
	if strings.HasPrefix(token, "jwt-") {
		return token // fake JWT, including the App name for installation checks
	}
	if strings.HasPrefix(token, "ghs-") {
		return strings.Split(token, "-")[1]
	}
	return "?"
}

func toAny[T any](items []T) []any {
	out := make([]any, len(items))
	for i, x := range items {
		out[i] = x
	}
	return out
}

func (w *world) github(method, p string, query url.Values, body map[string]any, headers http.Header) (int, any) {
	app := appOf(headers)
	w.ghCalls = append(w.ghCalls, [3]string{method, p, app})
	if w.githubHook != nil {
		if status, answer, done := w.githubHook(method, p, query, body, app); done {
			return status, answer
		}
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	pg := 1
	if v := query.Get("page"); v != "" {
		pg, _ = strconv.Atoi(v)
	}
	listing := func(items []any) (int, any) {
		if pg == 1 {
			return 200, items
		}
		return 200, []any{}
	}
	fail := func() (int, any) {
		w.t.Errorf("unexpected GitHub call %s %s", method, p)
		return 500, map[string]any{"message": "unexpected"}
	}

	if p == "/graphql" {
		node := body["variables"].(map[string]any)["id"].(string)
		w.graphqlCalls = append(w.graphqlCalls, app+" "+node)
		for _, it := range w.items {
			if it.NodeID == node {
				it.Draft = false
			}
		}
		return 200, map[string]any{"data": map[string]any{"markPullRequestReadyForReview": map[string]any{"pullRequest": map[string]any{"isDraft": false}}}}
	}
	if len(segs) == 4 && segs[0] == "app" && segs[1] == "installations" && segs[3] == "access_tokens" {
		id, _ := strconv.ParseInt(segs[2], 10, 64)
		appName := appOfInstallation[id]
		w.minted = append(w.minted, struct {
			app   string
			perms map[string]any
		}{appName, body["permissions"].(map[string]any)})
		if repos, _ := json.Marshal(body["repositories"]); string(repos) != w.tokenRepos {
			w.t.Errorf("token for repositories %s", repos)
		}
		return 201, map[string]any{"token": fmt.Sprintf("ghs-%s-%d", appName, len(w.minted)), "expires_at": "2030-01-01T00:00:00Z"}
	}
	if len(segs) < 3 || segs[0] != "repos" || segs[1]+"/"+segs[2] != w.repo {
		return fail()
	}
	rest := segs[3:]
	if len(rest) == 1 && rest[0] == "installation" {
		appName := strings.SplitN(headers.Get("Authorization"), "jwt-", 2)[1]
		return 200, map[string]any{"id": installationOfApp[appName], "app_slug": "kfactory-" + appName}
	}
	if len(rest) == 0 {
		return 200, map[string]any{"default_branch": "main", "private": true}
	}
	switch rest[0] {
	case "commits":
		ref := rest[1]
		sha := ref
		if b, ok := w.branches[ref]; ok {
			sha = b
		}
		if len(rest) == 2 {
			if c, ok := w.commits[sha]; ok {
				return 200, c
			}
			return 404, map[string]any{"message": "No commit found"}
		}
		switch rest[2] {
		case "statuses":
			list := w.statuses[sha]
			out := []any{}
			for i := len(list) - 1 - (pg-1)*page; i >= 0 && len(out) < page; i-- {
				out = append(out, list[i])
			}
			return 200, out
		case "check-runs":
			return 200, map[string]any{"total_count": 0, "check_runs": []any{}}
		}
	case "statuses":
		if method == "POST" {
			if app != "merger" {
				w.t.Errorf("status %v set with the %s token, not the merger's", body["context"], app)
			}
			w.setStatus(rest[1], str(body["context"]), str(body["state"]), str(body["description"]))
			w.latest(rest[1])[str(body["context"])].Creator = fUser{"kfactory-" + app + "[bot]", "Bot"}
			return 201, map[string]any{}
		}
	case "compare":
		base, head, _ := strings.Cut(strings.Join(rest[1:], "/"), "...") // a branch name may hold slashes
		behind := w.behindBy
		if base != "main" {
			behind = w.behindFeature(base, head)
		}
		if b, ok := w.branches[base]; ok {
			base = b
		}
		mergeBase, ahead := base, 2
		if p := w.pullAt(head); p == nil { // a commit of a feature branch, or of the default branch
			ahead = 0
			for _, log := range w.branchLog {
				ahead = max(ahead, slices.Index(log, head)+1)
			}
		} else if strings.HasPrefix(str(strings.Join(rest[1:], "/")), "kfactory/") {
			mergeBase = p.basedOn
		}
		return 200, map[string]any{"merge_base_commit": map[string]any{"sha": mergeBase}, "ahead_by": ahead, "behind_by": behind}
	case "git":
		if method == "POST" && len(rest) == 2 && rest[1] == "refs" {
			branch := strings.TrimPrefix(str(body["ref"]), "refs/heads/")
			if _, ok := w.branches[branch]; ok {
				return 422, map[string]any{"message": "Reference already exists"}
			}
			w.branches[branch] = str(body["sha"])
			return 201, map[string]any{}
		}
		if method == "GET" && len(rest) > 3 && rest[1] == "ref" && rest[2] == "heads" {
			if sha, ok := w.branches[strings.Join(rest[3:], "/")]; ok {
				return 200, map[string]any{"object": map[string]any{"sha": sha}}
			}
			return 404, map[string]any{"message": "Not Found"}
		}
	case "contents":
		key := [2]string{strings.Join(rest[1:], "/"), query.Get("ref")}
		text, ok := w.contents[key]
		if !ok {
			return 404, map[string]any{"message": "Not Found"}
		}
		return 200, map[string]any{"content": base64.StdEncoding.EncodeToString([]byte(text))}
	case "issues":
		if len(rest) == 1 {
			if query.Get("labels") != "kfactory" || query.Get("state") != "open" {
				w.t.Errorf("issue list query %v", query)
			}
			var out []any
			for _, n := range slices.Sorted(maps.Keys(w.items)) {
				i := w.items[n]
				if i.State == "open" && slices.Contains(w.labelsOf(n), "kfactory") {
					out = append(out, w.issueJSON(n))
				}
			}
			return listing(out)
		}
		n, _ := strconv.Atoi(rest[1])
		if len(rest) == 2 {
			if method == "PATCH" {
				w.items[n].State, w.items[n].Reason = str(body["state"]), str(body["state_reason"])
			}
			return 200, w.issueJSON(n)
		}
		related := func(numbers []int) (int, any) {
			var out []any
			for _, k := range numbers {
				out = append(out, w.issueJSON(k))
			}
			return listing(out)
		}
		switch {
		case rest[2] == "sub_issues":
			return related(w.subs[n])
		case rest[2] == "dependencies" && rest[3] == "blocked_by":
			return related(w.blockedBy[n])
		case rest[2] == "comments" && method == "POST":
			return 201, w.comment(n, str(body["body"]), "kfactory-author[bot]", true)
		case rest[2] == "comments":
			return listing(toAny(w.comments[n]))
		case rest[2] == "events":
			return listing(toAny(w.events[n]))
		case rest[2] == "labels" && method == "POST":
			for _, name := range body["labels"].([]any) {
				w.addLabel(n, name.(string))
			}
			return 200, w.items[n].Labels
		case rest[2] == "labels" && method == "DELETE":
			name, _ := url.PathUnescape(rest[3])
			before := len(w.items[n].Labels)
			w.removeLabel(n, name)
			if len(w.items[n].Labels) < before {
				return 200, []any{}
			}
			return 404, []any{}
		}
	case "pulls":
		if len(rest) == 1 && method == "POST" {
			return 201, w.openPull(body).json()
		}
		if len(rest) == 1 {
			if base := query.Get("base"); base != "" {
				var out []any
				for _, n := range slices.Sorted(maps.Keys(w.items)) {
					if p := w.items[n]; p.isPR && p.Base.Ref == base && p.State == query.Get("state") {
						out = append(out, p.json())
					}
				}
				return listing(out)
			}
			head := query.Get("head")
			if !strings.HasPrefix(head, "o:") || query.Get("state") != "all" {
				w.t.Errorf("pull list query %v", query)
			}
			ref := strings.SplitN(head, ":", 2)[1]
			var out []any
			for _, n := range slices.Sorted(maps.Keys(w.items)) {
				if p := w.items[n]; p.isPR && p.Head.Ref == ref {
					item := p.json()
					var requested []fUser
					for _, login := range w.requested[n] {
						requested = append(requested, fUser{login, "User"})
					}
					item["requested_reviewers"] = requested
					out = append(out, item)
				}
			}
			return listing(out)
		}
		n, _ := strconv.Atoi(rest[1])
		pr := w.items[n]
		if len(rest) == 2 && method == "GET" {
			data := pr.json()
			data["mergeable"] = !w.baseConflict && !pr.conflict
			data["base"] = fRef{pr.Base.Ref, w.branches[pr.Base.Ref]}
			return 200, data
		}
		switch {
		case rest[2] == "commits":
			var out []any
			for _, s := range w.prCommits[n] {
				out = append(out, w.commits[s])
			}
			return listing(out)
		case rest[2] == "files":
			files := w.files
			if files == nil {
				files = []map[string]any{{"filename": "docs/greeting.md", "status": "modified", "additions": 3, "deletions": 1}}
			}
			return listing(toAny(withPatches(files)))
		case rest[2] == "reviews" && len(rest) == 3:
			if method == "POST" {
				if app != "merger" {
					w.t.Errorf("approval with the %s token", app)
				}
				review := &fReview{ID: w.nid(), CommitID: str(body["commit_id"]), State: "APPROVED", Body: str(body["body"]),
					User: fUser{"kfactory-merger[bot]", "Bot"}}
				w.reviews[n] = append(w.reviews[n], review)
				return 200, review
			}
			return listing(toAny(w.reviews[n]))
		case rest[2] == "reviews" && len(rest) == 5 && rest[4] == "comments":
			id, _ := strconv.ParseInt(rest[3], 10, 64)
			return listing(toAny(w.reviewComments[id]))
		case rest[2] == "requested_reviewers":
			for _, r := range body["reviewers"].([]any) {
				w.requested[n] = append(w.requested[n], r.(string))
			}
			return 201, map[string]any{}
		case rest[2] == "merge":
			if app != "merger" {
				w.t.Errorf("merge with the %s token", app)
			}
			w.merges = append(w.merges, body)
			if w.mergeAnswer != nil {
				return w.mergeAnswer.status, w.mergeAnswer.body
			}
			if str(body["sha"]) != pr.Head.SHA {
				return 409, map[string]any{"message": "Head branch was modified"}
			}
			if pr.Base.Ref != "main" {
				w.mergeInto(pr, str(body["commit_title"])+"\n\n"+str(body["commit_message"]))
				return 200, map[string]any{"sha": w.branches[pr.Base.Ref], "merged": true, "message": "Pull Request successfully merged"}
			}
			stamp := w.stamp()
			pr.State, pr.MergedAt = "closed", &stamp
			issue, _ := strconv.Atoi(pr.Body[strings.LastIndex(pr.Body, "#")+1:])
			w.items[issue].State = "closed"
			return 200, map[string]any{"sha": strings.Repeat("m", 40), "merged": true, "message": "Pull Request successfully merged"}
		case rest[2] == "update-branch":
			w.updates = append(w.updates, body)
			if pr.Base.Ref == "main" {
				w.behindBy = 0
			}
			pr.basedOn = w.branches[pr.Base.Ref]
			sha := shaOf(fmt.Sprintf("update-%d", len(w.commits)))
			w.commits[sha] = newCommit(sha, "Merge branch '"+pr.Base.Ref+"' into "+pr.Head.Ref)
			pr.Head.SHA = sha
			w.branches[pr.Head.Ref] = sha
			w.prCommits[n] = append(w.prCommits[n], sha)
			for _, context := range []string{"ci", "security-scan"} {
				w.setStatus(sha, context, "success", "")
			}
			return 202, map[string]any{"message": "Updating pull request branch."}
		}
	}
	return fail()
}

// ---- harness

type harness struct {
	t     *testing.T
	clock *clock
	world *world
	ctrl  *Controller
	logs  []string
	auto  []string
	cfg   *Config
	logMu sync.Mutex
	// locked stands between the controller and the world when several workers use it.
	locked *lockedWorld
}

func testConfig(t *testing.T) *Config {
	t.Helper()
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte("sa-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Config{Namespace: "kf", Repos: []string{repoName}, Repo: repoName, Owner: "o", Name: "r", ReviewBot: "kfactory-reviewer[bot]",
		Apps:      map[string]App{"author": {ID: "101"}, "reviewer": {ID: "102"}, "merger": {ID: "103"}},
		GitHubAPI: "https://gh.test", GitHubGraphQL: "https://gh.test/graphql", KubeAPI: "http://kube.test",
		KagentURL: "http://kagent.test", KagentTokenFile: tok, Poll: 15, Resync: 300,
		Refresh: 1800, TurnTimeout: 1800, ReadyTimeout: 360, MaxAttempts: 3, RetryBackoff: 60,
		AutoClasses: []string{}, GatewayURL: "http://gw.test",
		ModelConfigs: map[string]string{"default": "kfactory-model", "security": "kfactory-security-model"}}
}

func newHarness(t *testing.T, auto ...string) *harness {
	h := &harness{t: t, clock: &clock{now0}, auto: auto}
	h.world = newWorld(t, h.clock)
	h.cfg = testConfig(t)
	h.cfg.AutoClasses = append([]string{}, auto...)
	h.ctrl = h.newController()
	return h
}

func (h *harness) newController() *Controller {
	c := New(h.cfg, h.world, &http.Client{Transport: h.world})
	if h.locked != nil {
		c = New(h.cfg, h.locked, &http.Client{Transport: h.locked})
	}
	c.now = func() float64 { return h.clock.t }
	c.appJWT = func(app string) (string, error) { return "jwt-" + app, nil }
	c.logf = func(s string) {
		h.logMu.Lock()
		defer h.logMu.Unlock()
		h.logs = append(h.logs, s)
	}
	if err := c.refreshTokens(); err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) poll(times int, step float64) {
	for i := 0; i < times; i++ {
		h.clock.t += step
		if err := h.ctrl.reconcile(); err != nil {
			h.logs = append(h.logs, "tick error: "+err.Error())
		}
	}
}

func (h *harness) pollUntil(cond func() bool, step float64) {
	h.t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		h.poll(1, step)
	}
	h.t.Fatalf("condition not reached; log tail:\n%s", h.tail(30))
}

func (h *harness) tail(n int) string {
	start := max(0, len(h.logs)-n)
	return strings.Join(h.logs[start:], "\n")
}

func (h *harness) hasLog(sub string) bool {
	for _, l := range h.logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func (h *harness) assertNoTurnTwice() {
	h.t.Helper()
	seen := map[[2]string]bool{}
	for _, s := range h.world.sends {
		k := [2]string{s.agent, s.text}
		if seen[k] {
			h.t.Errorf("turn sent twice: %v", s)
		}
		seen[k] = true
	}
}

func (h *harness) assertMergerTokenOnlyForGateApprovalMerge() {
	h.t.Helper()
	for _, c := range h.world.ghCalls {
		method, p, app := c[0], c[1], c[2]
		if app != "merger" {
			continue
		}
		ok := (method == "POST" && strings.Contains(p, "/statuses/")) || (method == "POST" && strings.HasSuffix(p, "/reviews")) ||
			(method == "PUT" && strings.HasSuffix(p, "/merge"))
		if !ok {
			h.t.Errorf("merger token used for %s %s", method, p)
		}
	}
}

// commentsWhere is the comments on n whose body matches s (strings.HasPrefix or strings.Contains).
func (w *world) commentsWhere(n int, match func(body, s string) bool, s string) []*fComment {
	var out []*fComment
	for _, c := range w.comments[n] {
		if match(c.Body, s) {
			out = append(out, c)
		}
	}
	return out
}

func (w *world) bundle(n int) string {
	b := w.commentsWhere(n, strings.Contains, "proof bundle")
	if len(b) == 0 {
		w.t.Fatalf("no proof bundle on #%d", n)
	}
	return b[0].Body
}

func sp(s string) *string { return &s }

func (w *world) GetHarness(name string) (map[string]any, bool, error) {
	w.harnessCalls++
	h, ok := w.harnesses[name]
	if !ok {
		return nil, false, nil
	}
	return deepCopy(h), true, nil
}

func (w *world) CreateHarness(body map[string]any) (bool, error) {
	w.harnessCalls++
	name, _, _ := meta(body)
	if _, ok := w.harnesses[name]; ok {
		return false, nil
	}
	w.harnesses[name] = deepCopy(body)
	return true, nil
}

// withPatches gives each file that names no patch one that fits its line counts, as GitHub does.
func withPatches(files []map[string]any) []map[string]any {
	out := make([]map[string]any, len(files))
	for i, f := range files {
		out[i] = maps.Clone(f)
		if _, ok := f["patch"]; !ok {
			out[i]["patch"] = "@@ -1 +1 @@" + strings.Repeat("\n-old", f["deletions"].(int)) + strings.Repeat("\n+new", f["additions"].(int))
		}
	}
	return out
}
