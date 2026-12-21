package tui

import (
	"cmp"
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// These tests drive the Bubble Tea model directly: Update with snapshot, key and window-size
// messages, and assertions on the text of View(). Nothing here runs a terminal or a cluster.

// fakeReader returns a fixed snapshot per context and records what it was asked for.
type fakeReader struct {
	calls []string
}

func (f *fakeReader) Read(_ context.Context, wanted string) Snapshot {
	f.calls = append(f.calls, wanted)
	return snapshot(cmp.Or(wanted, "one"))
}

func snapshot(ctx string) Snapshot {
	return Snapshot{Contexts: []string{"one", "two"}, Context: ctx, Cluster: fixtureCluster(), At: 0}
}

func plainRenderer() *lipgloss.Renderer {
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.Ascii)
	return r
}

func newTestModel() *Model {
	return newModel(&fakeReader{}, 5*time.Second, plainRenderer())
}

// fixtureModel is a model with the fixture applied, as at the end of a first read.
func fixtureModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m := newTestModel()
	at, _ := parseTime(fixtureNow)
	s := snapshot("one")
	s.At = at
	m.Update(snapshotMsg(s))
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "pgdown":
			msg = tea.KeyMsg{Type: tea.KeyPgDown}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		m.Update(msg)
	}
}

func view(m *Model) string { return ansi.Strip(m.View()) }

func mustContain(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Fatalf("missing %q in:\n%s", w, text)
		}
	}
}

func mustNotContain(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Fatalf("unexpected %q in:\n%s", n, text)
		}
	}
}

// ---- The handling of reads: first read, context switch, failed read ----

func TestTheFirstReadFillsTheWindowAndPicksTheBusiestRepository(t *testing.T) {
	m := newTestModel()
	m.apply(snapshot("one"))
	if m.loading || m.context != "one" || m.repo != "acme/shop" {
		t.Fatalf("loading %v context %q repo %q", m.loading, m.context, m.repo)
	}
}

func TestAReadOfTheContextJustLeftIsIgnoredUntilTheChosenOneArrives(t *testing.T) {
	m := newTestModel()
	m.apply(snapshot("one"))
	if cmd := m.chooseContext("two"); cmd == nil {
		t.Fatal("choosing a context starts no read")
	}
	if !m.loading || len(m.cluster.Repos) != 0 {
		t.Fatal("the old context's data is still shown")
	}
	m.apply(snapshot("one"))
	if !m.loading || len(m.cluster.Repos) != 0 {
		t.Fatal("a read of the context just left was taken")
	}
	m.apply(snapshot("two"))
	if m.loading || len(m.cluster.Repos) != 2 {
		t.Fatalf("loading %v repos %d", m.loading, len(m.cluster.Repos))
	}
}

func TestAFailedReadKeepsTheLastGoodOneAndShowsTheError(t *testing.T) {
	m := newTestModel()
	m.apply(snapshot("one"))
	failed := snapshot("one")
	failed.Cluster, failed.Err = Cluster{}, "listing Agents: timeout"
	m.apply(failed)
	if m.err != "listing Agents: timeout" || len(m.cluster.Repos) != 2 {
		t.Fatalf("err %q repos %d", m.err, len(m.cluster.Repos))
	}
	m.apply(snapshot("one"))
	if m.err != "" {
		t.Fatalf("err %q", m.err)
	}
}

// ---- Reads through Update ----

func TestInitReadsTheWantedContextAndASnapshotSchedulesTheNextRead(t *testing.T) {
	f := &fakeReader{}
	m := newModel(f, time.Second, plainRenderer())
	m.wantedContext = "two"
	msg := m.Init()()
	if len(f.calls) != 1 || f.calls[0] != "two" {
		t.Fatalf("calls %v", f.calls)
	}
	_, cmd := m.Update(msg)
	if cmd == nil || m.context != "two" || m.inflight != 0 {
		t.Fatalf("no tick scheduled; context %q inflight %d", m.context, m.inflight)
	}
	// An old tick is ignored; the current one reads again.
	if _, cmd := m.Update(tickMsg{gen: m.tickGen - 1}); cmd != nil {
		t.Fatal("a stale tick started a read")
	}
	if _, cmd := m.Update(tickMsg{gen: m.tickGen}); cmd == nil {
		t.Fatal("the tick started no read")
	}
	// A read is on its way: r does not start a second one.
	press(m, "r")
	if m.inflight != 1 {
		t.Fatalf("inflight %d", m.inflight)
	}
}

func TestRReadsAtOnce(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd == nil {
		t.Fatal("r started no read")
	}
	if _, ok := cmd().(snapshotMsg); !ok {
		t.Fatal("the read did not return a snapshot")
	}
}

// ---- Views ----

func TestAgentsViewListsTheRepositoryGroupedByIssueNewestFirst(t *testing.T) {
	v := view(fixtureModel(t, 120, 60))
	mustContain(t, v, "[1 Agents]", "acme/shop", "6 agents · 2 working · 1 idle · 1 done · 1 failed · 1 not ready",
		"Issue #15  PR #16", "Issue #14  PR #17  kfactory/issue-14", "Issue #6  PR #7  kfactory/issue-6",
		"acceptance-tester-shop-16-8526fea", "Unknown", "Not ready", "108m", "one")
	if !(strings.Index(v, "Issue #15") < strings.Index(v, "Issue #14") && strings.Index(v, "Issue #14") < strings.Index(v, "Issue #6")) {
		t.Fatalf("issues out of order:\n%s", v)
	}
	// The sidebar lists both repositories.
	mustContain(t, v, "> acme/shop", "kfactory · 6 agents", "acme/site", "kfactory-site · 0 agents")
	// The cursor starts on the first Agent of the newest issue.
	mustContain(t, v, "> ● acceptance-tester-shop-16-8526fea")
}

func TestEnterOpensTheAgentDetailsAndEscClosesThem(t *testing.T) {
	m := fixtureModel(t, 120, 60)
	press(m, "j", "j", "j", "j", "j") // to author-shop-6, the last row
	if m.cursor == nil || m.cursor.Name != "author-shop-6" {
		t.Fatalf("cursor %+v", m.cursor)
	}
	press(m, "enter")
	v := view(m)
	mustContain(t, v, "Last error: turn timed out after 1800 seconds", "Not ready: ActorTemplate golden snapshot was removed",
		"In this phase", "108m ago", "Model config", "kfactory-model", "MCP server", "kfactory-author",
		"Session", "01a2758c-cf70-7f28-9f0f-25904948d223", "Task", "Definition", "9bf9667")
	press(m, "esc")
	mustNotContain(t, view(m), "Last error:")
	// The cursor survives a refresh.
	m.Update(snapshotMsg(snapshot("one")))
	if m.cursor == nil || m.cursor.Name != "author-shop-6" {
		t.Fatalf("cursor after refresh %+v", m.cursor)
	}
}

func TestTheDetailPaneScrollsIntoViewOnAShortTerminal(t *testing.T) {
	m := fixtureModel(t, 120, 16)
	press(m, "G", "enter")
	v := view(m)
	mustContain(t, v, "> ● author-shop-6", "Last error")
	mustNotContain(t, v, "Issue #15")
}

func TestConfigurationViewShowsStagesRolesAndSettings(t *testing.T) {
	m := fixtureModel(t, 120, 200)
	press(m, "2")
	v := view(m)
	mustContain(t, v, "[2 Configuration]", "Loaded from .kfactory/ on the default branch at 9bf9667",
		"As published by the controller in namespace kfactory", "Stages",
		"1 Gate", "spec-gate", "3 Route", "2 Author", "3 Route", "4 Checks", "5 Review", "6 Decide",
		"After 3 rounds without a pass", "Gives up after 30", "[ci]", "[security-scan]", "[argocd/preview]",
		"model: default · 2 agents", "model: security · security · 1 agent", "acceptance-tester",
		"Labels", "kfactory:needs-human", "Checks and limits", "Checks timeout", "1800 s",
		"Route policy: paths", ".kfactory/**", "Route policy: low class", "Bug fix needs a test", "yes")
	// Stages come in their fixed order.
	last := -1
	for _, s := range []string{"1 Gate", "2 Author", "3 Route", "4 Checks", "5 Review", "6 Decide"} {
		i := strings.Index(v, s)
		if i < last {
			t.Fatalf("%s out of order", s)
		}
		last = i
	}
	press(m, "tab")
	mustContain(t, view(m), "[3 Runs]")
	press(m, "tab")
	mustContain(t, view(m), "[1 Agents]")
}

func TestARoleOpensItsDescriptionAndPrompt(t *testing.T) {
	m := fixtureModel(t, 120, 200)
	press(m, "2")
	if m.roleCursor != "spec-gate" {
		t.Fatalf("role cursor %q", m.roleCursor)
	}
	press(m, "j", "j", "j", "j") // spec-gate, author, router, acceptance-tester, security
	if m.roleCursor != "security" {
		t.Fatalf("role cursor %q", m.roleCursor)
	}
	press(m, "enter")
	v := view(m)
	mustContain(t, v, "Role security", "reviewer · model: security · its findings count as security findings",
		"Reviews one pull request head for security problems", "roles/security.yaml prompt",
		"You are the security reviewer of kfactory", "> security (open)")
	press(m, "esc")
	mustNotContain(t, view(m), "roles/security.yaml prompt")
}

func TestALongPromptScrollsInsideItsPane(t *testing.T) {
	text, err := os.ReadFile("../testdata/golden/starter-definition.json")
	if err != nil {
		t.Skip("golden file not present:", err)
	}
	m := newTestModel()
	c := build(fixtureAgents(), fixtureDeployments(), []namespacedText{{"kfactory", "acme/shop", string(text)}})
	m.Update(snapshotMsg(Snapshot{Contexts: []string{"one"}, Context: "one", Cluster: c}))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	press(m, "2")
	m.roleCursor = m.definition().Author
	press(m, "enter")
	v := view(m)
	mustContain(t, v, "Role "+m.openRole, "lines 1-")
	press(m, "j", "j")
	mustContain(t, view(m), "lines 3-")
	press(m, "pgdown")
	if m.promptOffset <= 2 {
		t.Fatalf("pgdown did not page the prompt: %d", m.promptOffset)
	}
	press(m, "G")
	v = view(m)
	total := len(promptLines(m.openRolePrompt(), mainWidth(100)))
	mustContain(t, v, " of "+strconv.Itoa(total))
	if !strings.Contains(v, "-"+strconv.Itoa(total)+" of") {
		t.Fatalf("G did not reach the end:\n%s", v)
	}
}

// ---- Pickers and help ----

func TestTheContextPickerSwitchesContextAndStartsARead(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	press(m, "c")
	v := view(m)
	mustContain(t, v, "Cluster context", "> one  (current)", "two", "enter choose")
	press(m, "down")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || m.context != "two" || !m.loading || m.overlay != overlayNone {
		t.Fatalf("context %q loading %v overlay %v", m.context, m.loading, m.overlay)
	}
	mustContain(t, view(m), "Reading two…")
	m.Update(cmd())
	if m.loading || m.repo != "acme/shop" {
		t.Fatalf("after the read: loading %v repo %q", m.loading, m.repo)
	}
}

func TestEscClosesAPickerWithoutChoosing(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	press(m, "c", "down", "esc")
	if m.context != "one" || m.overlay != overlayNone {
		t.Fatalf("context %q overlay %v", m.context, m.overlay)
	}
}

func TestTheRepositoryPickerChoosesARepository(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	press(m, "p")
	mustContain(t, view(m), "Repository", "> acme/shop  (current)", "acme/site", "kfactory-site · 0 agents")
	press(m, "j", "enter")
	if m.repo != "acme/site" {
		t.Fatalf("repo %q", m.repo)
	}
	v := view(m)
	mustContain(t, v, "No agents yet")
	press(m, "2")
	mustContain(t, view(m), "No definition published")
}

func TestHelpListsTheKeys(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	press(m, "?")
	mustContain(t, view(m), "Keys", "choose the cluster context", "choose the repository", "read the cluster now", "quit")
	press(m, "esc")
	mustNotContain(t, view(m), "choose the cluster context")
}

func TestQQuits(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q does not quit")
	}
}

// ---- Errors, loading, empty ----

func TestAFailedReadShowsTheErrorAboveTheLastGoodData(t *testing.T) {
	m := fixtureModel(t, 120, 40)
	failed := snapshot("one")
	failed.Cluster, failed.Err = Cluster{}, "listing Agents: the server could not find the requested resource"
	m.Update(snapshotMsg(failed))
	v := view(m)
	mustContain(t, v, "Could not read the cluster", "listing Agents: the server could not find", "acceptance-tester-shop-16-8526fea")
}

func TestAFailedFirstReadShowsTheErrorAndHowToGoOn(t *testing.T) {
	m := newTestModel()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(snapshotMsg(Snapshot{Contexts: []string{"one"}, Context: "one", Err: "context one: connection refused"}))
	v := view(m)
	mustContain(t, v, "Could not read the cluster", "connection refused", "Press r to read again or c to choose another context.")
}

func TestBeforeTheFirstReadItSaysWhatItReads(t *testing.T) {
	m := newTestModel()
	m.context = "one"
	mustContain(t, view(m), "Reading one…")
}

func TestAClusterWithoutKfactorySaysSo(t *testing.T) {
	m := newTestModel()
	m.Update(snapshotMsg(Snapshot{Contexts: []string{"one"}, Context: "one"}))
	mustContain(t, view(m), "No repositories here")
}

// ---- Sizes ----

func TestNarrowTerminalsDropTheSidebarAndColumns(t *testing.T) {
	m := fixtureModel(t, 60, 40)
	v := view(m)
	mustNotContain(t, v, "Repositories", "ATTEMPT")
	mustContain(t, v, "context one", "acceptance-tester-shop-16-…", "PHASE")
	press(m, "2")
	mustContain(t, view(m), "3 Route", "6 Decide")
}

func TestATinyTerminalAsksForMoreRoom(t *testing.T) {
	m := fixtureModel(t, 20, 4)
	mustContain(t, strings.ReplaceAll(view(m), "\n", " "), "too small")
}

func TestNoFrameIsWiderOrTallerThanTheTerminal(t *testing.T) {
	type step struct {
		name string
		keys []string
	}
	steps := []step{
		{"agents", nil},
		{"details", []string{"G", "enter"}},
		{"configuration", []string{"2"}},
		{"role", []string{"2", "G", "enter"}},
		{"context picker", []string{"c"}},
		{"repository picker", []string{"p"}},
		{"help", []string{"?"}},
	}
	for _, size := range [][2]int{{30, 6}, {40, 10}, {60, 20}, {80, 24}, {100, 30}, {120, 40}, {160, 50}, {1, 1}} {
		for _, s := range steps {
			m := fixtureModel(t, size[0], size[1])
			m.err = "listing Agents: a long error message that has to wrap over more than one line on a narrow terminal"
			press(m, s.keys...)
			lines := strings.Split(view(m), "\n")
			if len(lines) > size[1] {
				t.Errorf("%dx%d %s: %d lines", size[0], size[1], s.name, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > size[0] {
					t.Errorf("%dx%d %s: line %d wide: %q", size[0], size[1], s.name, ansi.StringWidth(l), l)
				}
			}
		}
	}
}

func TestViewBeforeAnyWindowSizeDoesNotPanic(t *testing.T) {
	m := newTestModel()
	_ = m.View()
	m.apply(snapshot("one"))
	_ = m.View()
}

// ---- What survives a refresh ----

func TestARefreshKeepsThePaneWhereTheUserScrolledIt(t *testing.T) {
	m := fixtureModel(t, 80, 24)
	press(m, "2", "pgdown", "pgdown", "pgdown", "pgdown")
	before := m.scroll
	if before == 0 {
		t.Fatal("pgdown did not scroll")
	}
	m.Update(snapshotMsg(snapshot("one")))
	if m.scroll != before {
		t.Fatalf("scroll %d after a refresh, was %d", m.scroll, before)
	}
}

func TestAPickerScrollsToItsCursor(t *testing.T) {
	m := newTestModel()
	var contexts []string
	for i := 0; i < 40; i++ {
		contexts = append(contexts, "context-"+strconv.Itoa(i))
	}
	m.Update(snapshotMsg(Snapshot{Contexts: contexts, Context: "context-0", Cluster: fixtureCluster()}))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	press(m, "c")
	for i := 0; i < 30; i++ {
		press(m, "down")
	}
	v := view(m)
	mustContain(t, v, "> context-30", "of 40")
	mustNotContain(t, v, "context-0  (current)")
}

func TestTheAskedForRepositorySurvivesAFailedFirstRead(t *testing.T) {
	m := newTestModel()
	m.wantedRepo = "acme/site"
	m.Update(snapshotMsg(Snapshot{Contexts: []string{"one"}, Context: "one", Err: "timeout"}))
	m.Update(snapshotMsg(snapshot("one")))
	if m.repo != "acme/site" {
		t.Fatalf("repo %q", m.repo)
	}
	// Once shown, a later choice is the user's.
	press(m, "p", "up", "enter")
	m.Update(snapshotMsg(snapshot("one")))
	if m.repo != "acme/shop" {
		t.Fatalf("repo %q", m.repo)
	}
}

func TestTheChosenContextSurvivesAReadThatNamesNone(t *testing.T) {
	f := &fakeReader{}
	m := newModel(f, time.Second, plainRenderer())
	m.apply(snapshot("one"))
	cmd := m.chooseContext("two")
	m.Update(snapshotMsg(Snapshot{Err: "kubeconfig: unreadable"}))
	if m.err == "" {
		t.Fatal("the error is not shown")
	}
	m.Update(cmd())
	if len(f.calls) != 1 || f.calls[0] != "two" {
		t.Fatalf("calls %v", f.calls)
	}
	// The next periodic read asks for the chosen context too.
	_, next := m.Update(tickMsg{gen: m.tickGen})
	if next == nil {
		t.Fatal("the tick started no read")
	}
	m.Update(next())
	if f.calls[len(f.calls)-1] != "two" || m.context != "two" {
		t.Fatalf("calls %v context %q", f.calls, m.context)
	}
}
