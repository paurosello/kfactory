package tui

// The Bubble Tea model: what is selected, how reads arrive, and what each key does.

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/paurosello/kfactory/internal/runs"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type viewKind int

const (
	viewAgents viewKind = iota
	viewConfiguration
	viewRuns
)

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayContext
	overlayRepo
	overlayHelp
)

type agentID struct {
	Namespace string
	Name      string
}

// snapshotMsg carries a finished read.
type snapshotMsg Snapshot

// tickMsg asks for the periodic read; only the newest generation counts.
type tickMsg struct{ gen int }

// Model is the whole UI state.
type Model struct {
	reader  Reader
	refresh time.Duration
	st      styles

	width, height int

	contexts []string
	// context is the context the data on screen was read from; wantedContext is the one to
	// read (empty: the kubeconfig's current context).
	context       string
	wantedContext string
	// wantedRepo is the repository asked for with --repo, until it is first shown.
	wantedRepo string
	// loading is set while a read is on its way for a context just chosen.
	loading   bool
	err       string
	cluster   Cluster
	runs      []runs.Run
	runsError string
	// now is Unix seconds of the last read, for ages.
	now  int64
	repo string
	view viewKind

	// cursor is the Agent the cursor is on; openAgent is the one whose details are shown.
	cursor    *agentID
	openAgent *agentID
	// roleCursor is the role the cursor is on; openRole is the role whose prompt is shown.
	roleCursor   string
	openRole     string
	promptOffset int

	// scroll is the first line of the main pane on screen.
	scroll int

	overlay     overlayKind
	pickerIndex int

	inflight int
	tickGen  int
}

func newModel(reader Reader, refresh time.Duration, r *lipgloss.Renderer) *Model {
	return &Model{
		reader:  reader,
		refresh: refresh,
		st:      newStyles(r),
		loading: true,
		now:     now(),
	}
}

// Init starts the first read.
func (m *Model) Init() tea.Cmd {
	return m.read()
}

func (m *Model) read() tea.Cmd {
	m.inflight++
	reader, wanted := m.reader, m.wantedContext
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*readTimeout)
		defer cancel()
		return snapshotMsg(reader.Read(ctx, wanted))
	}
}

func (m *Model) tick() tea.Cmd {
	if m.refresh <= 0 {
		return nil
	}
	m.tickGen++
	gen := m.tickGen
	return tea.Tick(m.refresh, func(time.Time) tea.Msg { return tickMsg{gen} })
}

func (m *Model) selectedRepo() *Repo {
	if m.repo == "" {
		return nil
	}
	for i := range m.cluster.Repos {
		if m.cluster.Repos[i].Name == m.repo {
			return &m.cluster.Repos[i]
		}
	}
	return nil
}

// chooseContext switches to another context and starts a read of it.
func (m *Model) chooseContext(c string) tea.Cmd {
	if m.context == c && m.wantedContext == c {
		return nil
	}
	m.context, m.wantedContext = c, c
	m.wantedRepo = ""
	m.cluster = Cluster{}
	m.runs, m.runsError = nil, ""
	m.err = ""
	m.loading = true
	m.repo = ""
	m.cursor, m.openAgent = nil, nil
	m.roleCursor, m.openRole = "", ""
	m.scroll = 0
	return m.read()
}

func (m *Model) chooseRepo(name string) {
	if m.repo == name {
		return
	}
	m.repo = name
	m.wantedRepo = ""
	m.cursor, m.openAgent = nil, nil
	m.roleCursor, m.openRole = "", ""
	m.scroll = 0
	m.keepSelection()
}

// apply takes in a snapshot.
func (m *Model) apply(s Snapshot) {
	m.contexts = s.Contexts
	// A snapshot of the context the user has just left: wait for the next one. Only when the
	// user chose one that still exists: at launch nothing is chosen yet.
	if m.loading && m.wantedContext != "" && slices.Contains(m.contexts, m.wantedContext) && s.Context != m.wantedContext {
		return
	}
	m.loading = false
	m.context = s.Context
	m.now = s.At
	if s.Err == "" {
		m.cluster = s.Cluster
		m.runs, m.runsError = s.Runs, s.RunsError
		m.err = ""
	} else {
		// Keep showing the last good read under the error.
		m.err = s.Err
	}
	m.keepSelection()
}

// keepSelection drops selections the cluster no longer has, and picks the busiest repository
// when none is chosen.
func (m *Model) keepSelection() {
	// The repository asked for (--repo) wins once it appears, even after failed reads.
	if m.wantedRepo != "" {
		for _, r := range m.cluster.Repos {
			if r.Name == m.wantedRepo {
				if m.repo != r.Name {
					m.openRole = ""
				}
				m.repo, m.wantedRepo = r.Name, ""
				break
			}
		}
	}
	if m.selectedRepo() == nil {
		m.repo = ""
		best := -1
		for _, r := range m.cluster.Repos {
			// The last of equally busy repositories wins, as Rust's max_by_key.
			if len(r.Agents) >= best {
				best = len(r.Agents)
				m.repo = r.Name
			}
		}
		m.openRole = ""
	}
	if m.openAgent != nil && m.findAgent(*m.openAgent) == nil {
		m.openAgent = nil
	}
	agents := m.orderedAgents()
	if m.cursor == nil || !hasAgent(agents, *m.cursor) {
		m.cursor = nil
		if len(agents) > 0 {
			m.cursor = &agentID{agents[0].Namespace, agents[0].Name}
		}
	}
	roles := m.stageRoles()
	if !slices.Contains(roles, m.roleCursor) {
		m.roleCursor = ""
		if len(roles) > 0 {
			m.roleCursor = roles[0]
		}
	}
	if m.openRole != "" && !slices.Contains(roles, m.openRole) {
		m.openRole = ""
	}
}

func hasAgent(agents []*Agent, id agentID) bool {
	for _, a := range agents {
		if a.Namespace == id.Namespace && a.Name == id.Name {
			return true
		}
	}
	return false
}

func (m *Model) findAgent(id agentID) *Agent {
	for i := range m.cluster.Agents {
		a := &m.cluster.Agents[i]
		if a.Namespace == id.Namespace && a.Name == id.Name {
			return a
		}
	}
	return nil
}

// issueGroup is the Agents of one issue (Issue nil: Agents without an issue).
type issueGroup struct {
	Issue  *int
	Agents []*Agent
}

// groups puts the repository's Agents in one group per issue, newest issue first, Agents
// without an issue last; inside a group, oldest Agent first.
func (m *Model) groups() []issueGroup {
	r := m.selectedRepo()
	if r == nil {
		return nil
	}
	byIssue := map[int]*issueGroup{}
	var none *issueGroup
	var keys []int
	for _, i := range r.Agents {
		if i < 0 || i >= len(m.cluster.Agents) {
			continue
		}
		a := &m.cluster.Agents[i]
		if a.Issue == nil {
			if none == nil {
				none = &issueGroup{}
			}
			none.Agents = append(none.Agents, a)
			continue
		}
		g, ok := byIssue[*a.Issue]
		if !ok {
			n := *a.Issue
			g = &issueGroup{Issue: &n}
			byIssue[n] = g
			keys = append(keys, n)
		}
		g.Agents = append(g.Agents, a)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(keys)))
	var out []issueGroup
	for _, k := range keys {
		out = append(out, *byIssue[k])
	}
	if none != nil {
		out = append(out, *none)
	}
	for _, g := range out {
		sort.SliceStable(g.Agents, func(i, j int) bool {
			a, b := g.Agents[i], g.Agents[j]
			if a.Created != b.Created {
				return a.Created < b.Created
			}
			return a.Name < b.Name
		})
	}
	return out
}

// orderedAgents is the Agents in the order the Agents view lists them.
func (m *Model) orderedAgents() []*Agent {
	var out []*Agent
	for _, g := range m.groups() {
		out = append(out, g.Agents...)
	}
	return out
}

func (m *Model) definition() *Definition {
	r := m.selectedRepo()
	if r == nil || r.Definition == nil {
		return nil
	}
	return r.Definition.Definition
}

// stageRoles is the roles the stages name, in stage order.
func (m *Model) stageRoles() []string {
	d := m.definition()
	if d == nil {
		return nil
	}
	var out []string
	for _, r := range []string{d.Gate, d.Author, d.Route} {
		if r != "" {
			out = append(out, r)
		}
	}
	return append(out, d.Review...)
}

// Update handles a message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ensureVisible()
		return m, nil
	case snapshotMsg:
		if m.inflight > 0 {
			m.inflight--
		}
		m.apply(Snapshot(msg))
		// A refresh keeps the pane where the user scrolled it; only what no longer fits moves.
		m.clampScroll()
		m.clampPrompt()
		return m, m.tick()
	case tickMsg:
		if msg.gen != m.tickGen || m.inflight > 0 {
			return m, nil
		}
		return m, m.read()
	case tea.KeyMsg:
		cmd := m.key(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) key(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	switch m.overlay {
	case overlayHelp:
		switch key {
		case "q":
			return tea.Quit
		case "esc", "?", "enter":
			m.overlay = overlayNone
		}
		return nil
	case overlayContext, overlayRepo:
		return m.pickerKey(key)
	}
	switch key {
	case "q":
		return tea.Quit
	case "?":
		m.overlay = overlayHelp
		return nil
	case "r":
		if m.inflight == 0 {
			return m.read()
		}
		return nil
	case "c":
		m.overlay = overlayContext
		m.pickerIndex = indexOf(m.contexts, m.context)
		return nil
	case "p":
		m.overlay = overlayRepo
		m.pickerIndex = indexOf(m.repoNames(), m.repo)
		return nil
	case "tab":
		m.setView((m.view + 1) % 3)
		return nil
	case "shift+tab":
		m.setView((m.view + 2) % 3)
		return nil
	case "3":
		m.setView(viewRuns)
		return nil
	case "1":
		m.setView(viewAgents)
		return nil
	case "2":
		m.setView(viewConfiguration)
		return nil
	case "pgdown", "ctrl+d", " ":
		if m.view == viewConfiguration && m.openRole != "" {
			m.promptOffset += m.promptHeight()
			m.clampPrompt()
		} else {
			m.scroll += max(1, m.bodyHeight()-2)
			m.clampScroll()
		}
		return nil
	case "pgup", "ctrl+u":
		if m.view == viewConfiguration && m.openRole != "" {
			m.promptOffset -= m.promptHeight()
			m.clampPrompt()
		} else {
			m.scroll -= max(1, m.bodyHeight()-2)
			m.clampScroll()
		}
		return nil
	}
	if m.view == viewRuns {
		switch key {
		case "down", "j":
			m.scroll++
		case "up", "k":
			m.scroll--
		}
		m.clampScroll()
	} else if m.view == viewAgents {
		m.agentsKey(key)
	} else {
		m.configurationKey(key)
	}
	return nil
}

func (m *Model) setView(v viewKind) {
	if m.view == v {
		return
	}
	m.view = v
	m.scroll = 0
	m.ensureVisible()
}

func (m *Model) agentsKey(key string) {
	agents := m.orderedAgents()
	i := -1
	if m.cursor != nil {
		for j, a := range agents {
			if a.Namespace == m.cursor.Namespace && a.Name == m.cursor.Name {
				i = j
			}
		}
	}
	if to, ok := step(key, i, len(agents)); ok {
		if len(agents) > 0 {
			to = clamp(to, 0, len(agents)-1)
			m.cursor = &agentID{agents[to].Namespace, agents[to].Name}
			m.ensureVisible()
		}
		return
	}
	switch key {
	case "enter":
		if m.cursor == nil {
			return
		}
		if m.openAgent != nil && *m.openAgent == *m.cursor {
			m.openAgent = nil
		} else {
			id := *m.cursor
			m.openAgent = &id
		}
		m.ensureVisible()
	case "esc":
		m.openAgent = nil
		m.ensureVisible()
	}
}

func (m *Model) configurationKey(key string) {
	if m.openRole != "" {
		if to, ok := step(key, m.promptOffset, 1<<30+1); ok {
			m.promptOffset = to
		} else if key == "esc" || key == "enter" {
			m.openRole = ""
			m.ensureVisible()
		}
		m.clampPrompt()
		return
	}
	roles := m.stageRoles()
	i := indexOf(roles, m.roleCursor)
	switch key {
	case "left", "h":
		key = "up"
	case "right", "l":
		key = "down"
	}
	if to, ok := step(key, i, len(roles)); ok {
		if len(roles) > 0 {
			m.roleCursor = roles[clamp(to, 0, len(roles)-1)]
			m.ensureVisible()
		}
	} else if key == "enter" && m.roleCursor != "" {
		m.openRole = m.roleCursor
		m.promptOffset = 0
		m.ensureVisible()
	}
}

// step gives the position a cursor key moves to from i in a list of n, and whether key is one.
func step(key string, i, n int) (int, bool) {
	switch key {
	case "up", "k":
		return i - 1, true
	case "down", "j":
		return i + 1, true
	case "home", "g":
		return 0, true
	case "end", "G":
		return n - 1, true
	}
	return 0, false
}

func (m *Model) pickerKey(key string) tea.Cmd {
	var items []string
	if m.overlay == overlayContext {
		items = m.contexts
	} else {
		items = m.repoNames()
	}
	switch key {
	case "q":
		return tea.Quit
	case "esc", "c", "p":
		m.overlay = overlayNone
	case "up", "k":
		m.pickerIndex = clamp(m.pickerIndex-1, 0, max(0, len(items)-1))
	case "down", "j":
		m.pickerIndex = clamp(m.pickerIndex+1, 0, max(0, len(items)-1))
	case "enter":
		which := m.overlay
		m.overlay = overlayNone
		if m.pickerIndex < 0 || m.pickerIndex >= len(items) {
			return nil
		}
		if which == overlayContext {
			return m.chooseContext(items[m.pickerIndex])
		}
		m.chooseRepo(items[m.pickerIndex])
		m.ensureVisible()
	}
	return nil
}

func (m *Model) repoNames() []string {
	out := make([]string, 0, len(m.cluster.Repos))
	for _, r := range m.cluster.Repos {
		out = append(out, r.Name)
	}
	return out
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return 0
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	return min(max(v, lo), hi)
}
