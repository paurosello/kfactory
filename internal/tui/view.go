package tui

// What is drawn: a header with the views, an optional sidebar with the context and the
// repositories, the chosen repository's Agents or its configuration in the main pane, and a
// status line.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	defaultWidth  = 80
	defaultHeight = 24
	// sidebarMin is the width from which the sidebar is shown.
	sidebarMin   = 110
	sidebarWidth = 28
	sidebarGap   = 3
	// tooSmall is below what the UI can draw; it asks for a bigger terminal instead.
	minWidth  = 30
	minHeight = 6
)

func (m *Model) size() (int, int) {
	w, h := m.width, m.height
	if w <= 0 {
		w = defaultWidth
	}
	if h <= 0 {
		h = defaultHeight
	}
	return w, h
}

// View draws the screen.
func (m *Model) View() string {
	w, h := m.size()
	return m.render(w, h)
}

// mainWidth is the width of the main pane for a screen w cells wide.
func mainWidth(w int) int {
	if w >= sidebarMin {
		return w - sidebarWidth - sidebarGap
	}
	return w
}

// errorLines is the error box pinned under the header.
// On a screen h lines high (h > 0) it leaves at least one line for the main pane.
func (m *Model) errorLines(w, h int) []string {
	if m.err == "" {
		return nil
	}
	lines := wrap(m.err, w-4)
	if len(lines) > 4 {
		lines = append(lines[:3], "…")
	}
	box := m.st.box(styleLines(m.st.danger, lines), w, m.st.danger.Render("Could not read the cluster"), "")
	if h > 0 && len(box) > h-4 {
		box = box[:max(0, h-4)]
	}
	return box
}

// bodyHeight is the height of the main pane on screen.
func (m *Model) bodyHeight() int {
	w, h := m.size()
	return max(1, h-3-len(m.errorLines(w, h)))
}

// render draws a frame w wide. h <= 0 draws everything with no height limit (for --once).
func (m *Model) render(w, h int) string {
	if w < minWidth || (h > 0 && h < minHeight) {
		msg := fmt.Sprintf("kfactory: the terminal is too small (%dx%d); make it at least %dx%d", w, h, minWidth, minHeight)
		lines := wrap(msg, max(1, w))
		if h > 0 && len(lines) > h {
			lines = lines[:h]
		}
		return strings.Join(lines, "\n")
	}
	out := []string{m.header(w), m.st.border.Render(strings.Repeat("─", w))}
	out = append(out, m.errorLines(w, h)...)
	bodyH := 0
	if h > 0 {
		bodyH = max(1, h-len(out)-1)
	}
	out = append(out, m.body(w, bodyH)...)
	out = append(out, m.status(w))
	for i, l := range out {
		out[i] = fit(l, w)
	}
	return strings.Join(out, "\n")
}

func (m *Model) header(w int) string {
	title := m.repo
	if title == "" {
		title = "kfactory"
	}
	tab := func(n, name string, active bool) string {
		if active {
			return m.st.selected.Render("[" + n + " " + name + "]")
		}
		return m.st.muted.Render(" " + n + " " + name + " ")
	}
	tabs := tab("1", "Agents", m.view == viewAgents) + " " + tab("2", "Configuration", m.view == viewConfiguration) + " " + tab("3", "Runs", m.view == viewRuns)
	left := m.st.title.Render(title)
	right := ""
	if w < sidebarMin {
		ctx := m.context
		if ctx == "" {
			ctx = "no context"
		}
		right = m.st.muted.Render("context " + ctx)
	}
	line := left + "  " + tabs
	if right != "" && ansi.StringWidth(line)+2+ansi.StringWidth(right) > w {
		tabs = tab("1", "Agents", m.view == viewAgents) + " " + tab("2", "Config", m.view == viewConfiguration) + " " + tab("3", "Runs", m.view == viewRuns)
		line = left + "  " + tabs
	}
	if right != "" && ansi.StringWidth(line)+2+ansi.StringWidth(right) <= w {
		line += strings.Repeat(" ", w-ansi.StringWidth(line)-ansi.StringWidth(right)) + right
	} else if ansi.StringWidth(line) > w {
		// Narrow: the views first, so the active one stays visible.
		line = tabs + "  " + left
	}
	return line
}

func (m *Model) status(w int) string {
	var left string
	switch {
	case m.loading || m.inflight > 0 && m.cluster.Repos == nil:
		left = "Reading " + cmp.Or(m.context, "the kubeconfig") + "…"
	default:
		left = fmt.Sprintf("Read-only. Read at %s, refreshes every %s.", time.Unix(m.now, 0).UTC().Format("15:04:05 UTC"), m.refresh)
	}
	right := "? help  q quit"
	if ansi.StringWidth(left)+2+len(right) <= w {
		return m.st.faint.Render(left + strings.Repeat(" ", w-ansi.StringWidth(left)-len(right)) + right)
	}
	return m.st.faint.Render(cut(left, w))
}

// body is the area between the header and the status line, bodyH lines high (0: no limit).
func (m *Model) body(w, bodyH int) []string {
	var lines []string
	switch m.overlay {
	case overlayHelp:
		lines = m.helpLines(w)
	case overlayContext:
		lines = m.pickerLines(w, bodyH, "Cluster context", m.contexts, m.context, nil)
	case overlayRepo:
		names := m.repoNames()
		subtitles := make([]string, len(names))
		for i := range m.cluster.Repos {
			subtitles[i] = repoSubtitle(&m.cluster.Repos[i])
		}
		lines = m.pickerLines(w, bodyH, "Repository", names, m.repo, subtitles)
	default:
		mw := mainWidth(w)
		main, _, _ := m.mainContent(mw, bodyH)
		if bodyH > 0 {
			start := clamp(m.scroll, 0, max(0, len(main)-bodyH))
			main = main[start:min(len(main), start+bodyH)]
		}
		if mw == w {
			lines = main
			break
		}
		side := m.sidebarLines(bodyH)
		n := max(len(main), len(side))
		if bodyH > 0 {
			n = bodyH
		}
		sep := m.st.border.Render(" │ ")
		for i := 0; i < n; i++ {
			s, mm := "", ""
			if i < len(side) {
				s = side[i]
			}
			if i < len(main) {
				mm = main[i]
			}
			lines = append(lines, fit(s, sidebarWidth)+sep+mm)
		}
	}
	if bodyH > 0 {
		if len(lines) > bodyH {
			lines = lines[:bodyH]
		}
		for len(lines) < bodyH {
			lines = append(lines, "")
		}
	}
	return lines
}

func repoSubtitle(r *Repo) string {
	places := append([]string{}, r.Installs...)
	for _, ns := range r.Namespaces {
		if !slices.Contains(r.Installs, ns) {
			places = append(places, ns)
		}
	}
	agents := fmt.Sprintf("%d agents", len(r.Agents))
	if len(r.Agents) == 1 {
		agents = "1 agent"
	}
	switch len(places) {
	case 0:
		return agents
	case 1:
		return places[0] + " · " + agents
	default:
		return fmt.Sprintf("%s +%d · %s", places[0], len(places)-1, agents)
	}
}

func (m *Model) sidebarLines(bodyH int) []string {
	st := m.st
	out := []string{
		st.faint.Render("Cluster") + st.faint.Render("  c to change"),
		st.bold.Render(cmp.Or(m.context, "No context")),
		"",
		st.faint.Render("Repositories") + st.faint.Render("  p to change"),
	}
	if len(m.cluster.Repos) == 0 {
		out = append(out, st.faint.Render("none"))
	}
	for i := range m.cluster.Repos {
		r := &m.cluster.Repos[i]
		if r.Name == m.repo {
			out = append(out, st.selected.Render(cut("> "+r.Name, sidebarWidth)))
		} else {
			out = append(out, "  "+r.Name)
		}
		out = append(out, "  "+st.faint.Render(repoSubtitle(r)))
	}
	footer := wrap(fmt.Sprintf("Read-only. Refreshes every %s.", m.refresh), sidebarWidth)
	if bodyH > 0 && len(out)+1+len(footer) <= bodyH {
		for len(out) < bodyH-len(footer) {
			out = append(out, "")
		}
	} else {
		out = append(out, "")
	}
	return append(out, styleLines(st.faint, footer)...)
}

// pickerLines lists items in a box; on a screen bodyH lines high (0: no limit) it shows only the
// items around the cursor that fit.
func (m *Model) pickerLines(w, bodyH int, title string, items []string, current string, subtitles []string) []string {
	bw := min(w, 64)
	var lines []string
	if len(items) == 0 {
		lines = append(lines, m.st.faint.Render("nothing to choose yet"))
	}
	per := 1
	if subtitles != nil {
		per = 2
	}
	first, last := 0, len(items)
	if bodyH > 0 {
		// A blank line, the two borders, a blank line and the hint take 5 lines.
		fits := max(1, (bodyH-5)/per)
		if fits < len(items) {
			first = clamp(m.pickerIndex-fits+1, 0, len(items)-fits)
			last = first + fits
		}
	}
	for i := first; i < last; i++ {
		it := items[i]
		text := it
		if it == current {
			text += m.st.faint.Render("  (current)")
		}
		if i == m.pickerIndex {
			lines = append(lines, m.st.selected.Render("> ")+m.st.selected.Render(it)+strings.TrimPrefix(text, it))
		} else {
			lines = append(lines, "  "+text)
		}
		if subtitles != nil && subtitles[i] != "" {
			lines = append(lines, "    "+m.st.faint.Render(subtitles[i]))
		}
	}
	hint := "↑/↓ move  enter choose  esc cancel"
	if first > 0 || last < len(items) {
		hint = fmt.Sprintf("%d-%d of %d  ", first+1, last, len(items)) + hint
	}
	lines = append(lines, "", m.st.faint.Render(hint))
	return append([]string{""}, m.st.box(lines, bw, m.st.bold.Render(title), "")...)
}

func (m *Model) helpLines(w int) []string {
	keys := [][2]string{
		{"tab, 1–3", "switch between Agents, Configuration and Runs"},
		{"↑/↓, j/k", "move the cursor (scroll the prompt when a role is open)"},
		{"enter", "open or close the Agent's details or the role's prompt"},
		{"esc", "close details, the prompt, a picker or this help"},
		{"pgup/pgdn", "scroll the pane"},
		{"c", "choose the cluster context"},
		{"p", "choose the repository"},
		{"r", "read the cluster now"},
		{"?", "this help"},
		{"q, ctrl+c", "quit"},
	}
	var lines []string
	for _, k := range keys {
		lines = append(lines, m.st.bold.Render(fit(k[0], 12))+" "+k[1])
	}
	lines = append(lines, "", m.st.faint.Render(fmt.Sprintf("Read-only: list calls every %s, nothing written.", m.refresh)))
	return append([]string{""}, m.st.box(lines, min(w, 80), m.st.bold.Render("Keys"), "")...)
}

// mainContent is the whole main pane, w wide, and the lines the cursor or open pane covers so
// scrolling can keep them on screen. bodyH bounds the prompt pane (0: no bound).
func (m *Model) mainContent(w, bodyH int) (lines []string, focusStart, focusEnd int) {
	st := m.st
	repo := m.selectedRepo()
	switch {
	case m.view == viewRuns && !m.loading:
		return m.runContent(w), 0, 0
	case repo != nil && m.view == viewAgents:
		return m.agentsContent(repo, w)
	case repo != nil:
		return m.configurationContent(repo, w, bodyH)
	case m.loading:
		return []string{st.muted.Render("Reading " + cmp.Or(m.context, "the kubeconfig") + "…")}, 0, 0
	case m.err == "":
		lines = append([]string{st.bold.Render("No repositories here")},
			styleLines(st.muted, wrap("This cluster has no kfactory controller and no kfactory Agents. Press c to choose another context.", w))...)
		return lines, 0, 0
	}
	return styleLines(st.faint, wrap("Press r to read again or c to choose another context.", w)), 0, 0
}

func emptyBlock(st styles, w int, title, body string) []string {
	return append([]string{st.bold.Render(title)}, styleLines(st.muted, wrap(body, w))...)
}

func isWorking(a *Agent) bool {
	switch a.Phase {
	case "TurnSent", "SessionOpen", "Pending", "Ready":
		return true
	}
	return false
}

func sha7(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// agentColumns are the optional columns of the Agents table, dropped from the right as the
// pane narrows.
type agentColumns struct {
	role, ready, attempt, age bool
	name                      int
}

const (
	colRole    = 12
	colPhase   = 12
	colReady   = 10
	colAttempt = 8
	colAge     = 6
	colLead    = 4 // cursor marker and phase dot
	nameMin    = 24
)

func columnsFor(w int) agentColumns {
	c := agentColumns{role: true, ready: true, attempt: true, age: true}
	width := func() int {
		n := colLead + colPhase
		if c.role {
			n += colRole
		}
		if c.ready {
			n += colReady
		}
		if c.attempt {
			n += colAttempt
		}
		if c.age {
			n += colAge
		}
		return n
	}
	for _, drop := range []*bool{&c.attempt, &c.role, &c.age, &c.ready} {
		if w-width() >= nameMin {
			break
		}
		*drop = false
	}
	c.name = max(1, w-width())
	return c
}

func (m *Model) agentsContent(repo *Repo, w int) ([]string, int, int) {
	st := m.st
	groups := m.groups()
	if len(groups) == 0 {
		return emptyBlock(st, w, "No agents yet", "The controller makes an Agent when an issue in this repository gets the trigger label."), 0, 0
	}
	agents := m.orderedAgents()
	count := func(f func(*Agent) bool) int {
		n := 0
		for _, a := range agents {
			if f(a) {
				n++
			}
		}
		return n
	}
	stat := func(n int, label string) string { return fmt.Sprintf("%d %s", n, label) }
	stats := []string{
		st.bold.Render(stat(len(agents), "agents")),
		stat(count(isWorking), "working"),
		stat(count(func(a *Agent) bool { return a.Phase == "Idle" }), "idle"),
		stat(count(func(a *Agent) bool { return a.Phase == "Done" }), "done"),
		st.danger.Render(stat(count(func(a *Agent) bool { return a.Phase == "Failed" }), "failed")),
		st.warning.Render(stat(count(func(a *Agent) bool { return a.Ready != nil && !*a.Ready }), "not ready")),
	}
	var lines []string
	lines = append(lines, wrapJoined(stats, " · ", w)...)
	cols := columnsFor(w)
	focusStart, focusEnd := 0, 0
	for _, g := range groups {
		lines = append(lines, "")
		head := "No issue"
		if g.Issue != nil {
			head = fmt.Sprintf("Issue #%d", *g.Issue)
		}
		parts := []string{st.bold.Render(head)}
		seen := map[int]bool{}
		var prs []int
		branch := ""
		for _, a := range g.Agents {
			if a.PR != nil && !seen[*a.PR] {
				seen[*a.PR] = true
				prs = append(prs, *a.PR)
			}
			if branch == "" {
				branch = a.Branch
			}
		}
		slices.Sort(prs)
		for _, pr := range prs {
			parts = append(parts, st.info.Render(fmt.Sprintf("PR #%d", pr)))
		}
		if branch != "" {
			parts = append(parts, st.muted.Render(branch))
		}
		lines = append(lines, cut(strings.Join(parts, "  "), w))
		lines = append(lines, st.faint.Render(m.agentRow(cols, "  ", "  ", "AGENT", "ROLE", "PHASE", "READY", "ATTEMPT", "AGE")))
		for _, a := range g.Agents {
			id := agentID{a.Namespace, a.Name}
			onCursor := m.cursor != nil && *m.cursor == id
			open := m.openAgent != nil && *m.openAgent == id
			lead := "  "
			if onCursor {
				lead = "> "
			}
			ready, readyStyle := "-", st.faint
			if a.Ready != nil {
				ready, readyStyle = "Ready", st.muted
				if !*a.Ready {
					ready, readyStyle = "Not ready", st.warning
				}
			}
			phase := cmp.Or(a.Phase, "Unknown")
			row := m.agentRow(cols, lead, st.phase(a.Phase).Render("●")+" ",
				a.Name, cmp.Or(a.Role, "-"), st.phase(a.Phase).Render(phase), readyStyle.Render(ready),
				cmp.Or(a.Attempt, "-"), age(a.Created, m.now))
			if onCursor {
				row = st.selected.Render(ansi.Strip(row))
				focusStart, focusEnd = len(lines), len(lines)
			}
			lines = append(lines, row)
			if open {
				detail := m.agentDetails(a, w)
				lines = append(lines, detail...)
				if onCursor {
					focusEnd = len(lines) - 1
				}
			}
		}
	}
	return lines, focusStart, focusEnd
}

// wrapJoined joins items with sep, starting a new line before an item that would not fit.
func wrapJoined(items []string, sep string, w int) []string {
	var out []string
	cur := ""
	for _, it := range items {
		switch {
		case cur == "":
			cur = it
		case ansi.StringWidth(cur)+ansi.StringWidth(sep)+ansi.StringWidth(it) <= w:
			cur += sep + it
		default:
			out = append(out, cut(cur, w))
			cur = it
		}
	}
	if cur != "" {
		out = append(out, cut(cur, w))
	}
	return out
}

func (m *Model) agentRow(c agentColumns, lead, dot, name, role, phase, ready, attempt, ageText string) string {
	var b strings.Builder
	b.WriteString(lead)
	b.WriteString(dot)
	b.WriteString(fit(name, c.name-1) + " ")
	if c.role {
		b.WriteString(fit(role, colRole-1) + " ")
	}
	b.WriteString(fit(phase, colPhase-1) + " ")
	if c.ready {
		b.WriteString(fit(ready, colReady-1) + " ")
	}
	if c.attempt {
		b.WriteString(fit(attempt, colAttempt-1) + " ")
	}
	if c.age {
		b.WriteString(fit(ageText, colAge))
	}
	return strings.TrimRight(b.String(), " ")
}

func (m *Model) agentDetails(a *Agent, w int) []string {
	st := m.st
	indent := "    "
	iw := max(1, w-len(indent))
	var lines []string
	if a.LastError != "" {
		for i, l := range wrap("Last error: "+a.LastError, iw) {
			if i == 0 {
				l = st.danger.Render("Last error:") + st.danger.Render(strings.TrimPrefix(l, "Last error:"))
			} else {
				l = st.danger.Render(l)
			}
			lines = append(lines, indent+l)
		}
	}
	if a.Ready != nil && !*a.Ready && a.ReadyMessage != "" {
		for _, l := range wrap("Not ready: "+a.ReadyMessage, iw) {
			lines = append(lines, indent+st.warning.Render(l))
		}
	}
	since := ""
	if a.PhaseSince != "" {
		since = age(a.PhaseSince, m.now) + " ago"
	}
	fields := [][2]string{
		{"Kind", a.Kind},
		{"Namespace", a.Namespace},
		{"In this phase", since},
		{"Round", a.Round},
		{"Pull request head", sha7(a.Head)},
		{"Branch", a.Branch},
		{"AgentTemplate", a.TemplateRef},
		{"Harness", a.HarnessRef},
		{"Model config", a.ModelConfig},
		{"MCP server", strings.Join(a.MCPServers, ", ")},
		{"Definition", sha7(a.DefinitionSHA)},
		{"Session", a.SessionID},
		{"Task", a.TaskID},
	}
	const labelW = 19
	for _, f := range fields {
		if (f[0] == "AgentTemplate" || f[0] == "Harness") && f[1] == "" {
			continue
		}
		lines = append(lines, cut(indent+st.faint.Render(fit(f[0], labelW))+cmp.Or(f[1], "-"), w))
	}
	return append(lines, "")
}

// ---- Configuration ----

// stage is one of the six stages as the configuration view shows it.
type stage struct {
	name, what     string
	roles, checks  []string
	present        bool
	previewCaption string
}

func stages(d *Definition) []stage {
	one := func(r string) []string {
		if r == "" {
			return nil
		}
		return []string{r}
	}
	rounds := ""
	if d.Rounds != nil {
		rounds = fmt.Sprintf(" After %d rounds without a pass, a person takes over.", *d.Rounds)
	}
	wait := ""
	if d.ChecksTimeoutSeconds != nil {
		wait = fmt.Sprintf(" Gives up after %d minutes.", *d.ChecksTimeoutSeconds/60)
	}
	checks := append([]string{}, d.ChecksRequired...)
	if d.ChecksPreview != "" && len(d.Review) == 0 {
		checks = append(checks, d.ChecksPreview)
	}
	out := make([]stage, 0, 6)
	if d.Gate != "" {
		out = append(out, stage{name: "Gate", what: "Asks whether the issue is clear enough to build.", roles: one(d.Gate), present: true})
	} else {
		out = append(out, stage{name: "Gate", what: "Left out: a labelled issue goes straight to the author."})
	}
	out = append(out, stage{name: "Author", what: "Writes the change, one commit per round." + rounds, roles: one(d.Author), present: true})
	if d.Route != "" {
		out = append(out, stage{name: "Route", what: "Proposes the change's class and whether it needs a preview.", roles: one(d.Route), present: true})
	} else {
		out = append(out, stage{name: "Route", what: "Left out: the class comes from the route policy alone."})
	}
	checksStage := stage{name: "Checks", what: "Waits for the required checks on the pull request head." + wait, checks: checks, present: true}
	review := stage{name: "Review", what: "Left out: the change goes from checks to decide."}
	if len(d.Review) > 0 {
		review = stage{name: "Review", what: "Reviewers run together on each head; each posts a verdict.", roles: d.Review, present: true}
	}
	if d.ChecksPreview != "" {
		// The preview deploys only once the security reviewers passed the head.
		if len(d.Review) > 0 {
			review.previewCaption = "When the route asks for a preview: [" + d.ChecksPreview + "], deployed once the security review passed."
		} else {
			checksStage.previewCaption = d.ChecksPreview + " only when the route asks for a preview."
		}
	}
	out = append(out, checksStage, review)
	out = append(out, stage{name: "Decide", what: "Merges automatically when the route allows it, else hands over to a person.", present: true})
	return out
}

func (m *Model) configurationContent(repo *Repo, w, bodyH int) ([]string, int, int) {
	st := m.st
	switch {
	case repo.Definition == nil:
		return emptyBlock(st, w, "No definition published",
			"No kfactory-definition ConfigMap was found for this repository. The controller writes it after it first loads the repository's .kfactory folder."), 0, 0
	case repo.Definition.Definition == nil:
		return append([]string{st.danger.Render("The definition could not be read")}, styleLines(st.danger, wrap(repo.Definition.Err, w))...), 0, 0
	}
	d := repo.Definition.Definition
	var source string
	switch {
	case d.SourceKind == definitionSourceRepo && d.SourceSHA != "":
		source = "Loaded from .kfactory/ on the default branch at " + sha7(d.SourceSHA)
	default:
		source = "Source: " + d.SourceKind
	}
	var lines []string
	lines = append(lines, styleLines(st.bold, wrap(source, w))...)
	lines = append(lines, styleLines(st.muted, wrap("As published by the controller in namespace "+repo.Definition.Namespace, w))...)

	// How many of the repository's Agents run each role right now.
	live := map[string]int{}
	for _, i := range repo.Agents {
		if i >= 0 && i < len(m.cluster.Agents) {
			live[m.cluster.Agents[i].Role]++
		}
	}

	lines = append(lines, "", st.bold.Render("Stages"))
	n := 1
	switch {
	case w >= 90:
		n = 3
	case w >= 56:
		n = 2
	}
	cw := (w - (n - 1)) / n
	inner := max(1, cw-4)
	focusStart, focusEnd := len(lines), len(lines)
	var cards []card
	cursorCard, cursorLine := -1, 0
	for i, s := range stages(d) {
		ink := st.bold
		whatStyle := st.muted
		title := fmt.Sprintf("%d %s", i+1, s.name)
		if !s.present {
			ink, whatStyle = st.faint, st.faint
			title += " (left out)"
		}
		c := card{title: ink.Render(title)}
		c.lines = append(c.lines, styleLines(whatStyle, wrap(s.what, inner))...)
		for _, role := range s.roles {
			c.lines = append(c.lines, "")
			if role == m.roleCursor {
				cursorCard, cursorLine = i, len(c.lines)
			}
			c.lines = append(c.lines, m.roleLines(d, role, live[role], inner)...)
		}
		if len(s.checks) > 0 {
			c.lines = append(c.lines, "")
			for _, ch := range s.checks {
				c.lines = append(c.lines, cut("["+ch+"]", inner))
			}
		}
		if s.previewCaption != "" {
			if len(s.checks) == 0 {
				c.lines = append(c.lines, "")
			}
			c.lines = append(c.lines, styleLines(st.faint, wrap(s.previewCaption, inner))...)
		}
		cards = append(cards, c)
	}
	// Find the line the cursor's role lands on: the rows of cards above it, plus its place in
	// its own card (one line for the top edge).
	if cursorCard >= 0 {
		offset := len(lines)
		for r := 0; r < cursorCard/n; r++ {
			h := 0
			for _, c := range cards[r*n : min(r*n+n, len(cards))] {
				h = max(h, len(c.lines))
			}
			offset += h + 2
		}
		focusStart = offset + 1 + cursorLine
		focusEnd = focusStart + 1
	}
	lines = append(lines, st.grid(cards, w, n)...)

	if role, ok := d.Roles[m.openRole]; ok || m.openRole != "" {
		lines = append(lines, "")
		start := len(lines)
		lines = append(lines, m.rolePanel(m.openRole, role, ok, w, bodyH)...)
		focusStart, focusEnd = start, len(lines)-1
	}
	lines = append(lines, "")
	lines = append(lines, m.settings(d, w)...)
	return lines, focusStart, focusEnd
}

func (m *Model) roleLines(d *Definition, name string, live, w int) []string {
	st := m.st
	marker := "  "
	nameText := name
	if name == m.roleCursor {
		marker = "> "
		nameText = st.selected.Render(name)
	}
	if name == m.openRole {
		nameText += st.faint.Render(" (open)")
	}
	var tags []string
	if r, ok := d.Roles[name]; ok {
		tags = append(tags, st.muted.Render("model: "+r.Model))
		if r.Security {
			tags = append(tags, st.warning.Render("security"))
		}
	} else {
		tags = append(tags, st.danger.Render("no role file"))
	}
	if live == 1 {
		tags = append(tags, st.info.Render("1 agent"))
	} else if live > 1 {
		tags = append(tags, st.info.Render(fmt.Sprintf("%d agents", live)))
	}
	out := []string{cut(marker+nameText, w)}
	for _, l := range wrapJoined(tags, " · ", max(1, w-2)) {
		out = append(out, "  "+l)
	}
	return out
}

// promptLines is the role's prompt wrapped to the role panel's width.
func promptLines(prompt string, w int) []string {
	// The panel's border and padding take 4 cells, the "│ " gutter 2 more.
	return wrap(strings.TrimRight(prompt, "\n"), max(1, w-6))
}

// promptHeight is how many prompt lines the role panel shows at once.
func (m *Model) promptHeight() int {
	bh := m.bodyHeight()
	if bh <= 0 {
		return 1 << 30
	}
	return max(3, bh-10)
}

func (m *Model) openRolePrompt() string {
	if d := m.definition(); d != nil {
		return d.Roles[m.openRole].Prompt
	}
	return ""
}

func (m *Model) clampPrompt() {
	w, _ := m.size()
	total := len(promptLines(m.openRolePrompt(), mainWidth(w)))
	m.promptOffset = clamp(m.promptOffset, 0, max(0, total-m.promptHeight()))
}

func (m *Model) rolePanel(name string, role Role, ok bool, w, bodyH int) []string {
	st := m.st
	inner := max(1, w-4)
	if !ok {
		return st.box(styleLines(st.danger, wrap("The stages name this role, but the definition has no role file for it.", inner)), w, st.bold.Render("Role "+name), "")
	}
	tags := []string{st.muted.Render(cmp.Or(role.Kind, "-")), st.muted.Render("model: " + role.Model)}
	if role.Security {
		tags = append(tags, st.warning.Render("its findings count as security findings"))
	}
	var lines []string
	lines = append(lines, wrapJoined(tags, " · ", inner)...)
	lines = append(lines, styleLines(st.muted, wrap(cmp.Or(role.Description, "-"), inner))...)
	lines = append(lines, "", st.faint.Render(cut("roles/"+name+".yaml prompt", inner)))
	prompt := promptLines(role.Prompt, w)
	shown := prompt
	footer := ""
	if bodyH > 0 {
		ph := max(3, bodyH-10)
		if len(prompt) > ph {
			start := clamp(m.promptOffset, 0, len(prompt)-ph)
			shown = prompt[start : start+ph]
			footer = fmt.Sprintf("lines %d-%d of %d · ↑/↓ scroll · esc close", start+1, start+ph, len(prompt))
		}
	}
	for _, l := range shown {
		lines = append(lines, "│ "+l)
	}
	if footer == "" && bodyH > 0 {
		footer = "esc close"
	}
	if footer != "" {
		lines = append(lines, st.faint.Render(cut(footer, inner)))
	}
	return st.box(lines, w, st.bold.Render("Role "+name), "")
}

func (m *Model) settings(d *Definition, w int) []string {
	st := m.st
	n := 1
	if w >= 80 {
		n = 2
	}
	cw := (w - (n - 1)) / n
	inner := max(1, cw-4)
	pairWidth := 21
	pair := func(label, value string) string {
		return cut(st.muted.Render(fit(label, pairWidth))+" "+value, inner)
	}
	list := func(label, what string, items []string) []string {
		out := []string{st.bold.Render(cut(label, inner))}
		out = append(out, styleLines(st.muted, wrap(what, inner))...)
		if len(items) == 0 {
			return append(out, st.faint.Render("none"))
		}
		return append(out, wrapJoined(items, ", ", inner)...)
	}
	number := func(v *int64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatInt(*v, 10)
	}

	labels := card{title: st.bold.Render("Labels"), note: "factory.yaml"}
	keyWidth := 0
	for _, l := range d.Labels {
		keyWidth = max(keyWidth, ansi.StringWidth(l.Key))
	}
	pairWidth = min(21, keyWidth+1)
	for _, l := range d.Labels {
		labels.lines = append(labels.lines, pair(l.Key, l.Value))
	}
	pairWidth = 21
	if len(d.Labels) == 0 {
		labels.lines = append(labels.lines, st.faint.Render("none"))
	}

	var preview []string
	if d.ChecksPreview != "" {
		preview = []string{d.ChecksPreview}
	}
	timeout := "-"
	if d.ChecksTimeoutSeconds != nil {
		timeout = fmt.Sprintf("%d s", *d.ChecksTimeoutSeconds)
	}
	replyWait := "-"
	if d.ReplyWaitSeconds != nil {
		replyWait = fmt.Sprintf("%d s", *d.ReplyWaitSeconds)
	}
	checks := card{title: st.bold.Render("Checks and limits"), note: "factory.yaml"}
	checks.lines = append(checks.lines, list("Required checks", "Must pass on the pull request head.", d.ChecksRequired)...)
	checks.lines = append(checks.lines, "")
	checks.lines = append(checks.lines, list("Preview check", "Also required when the route asks for a preview.", preview)...)
	checks.lines = append(checks.lines, "", pair("Rounds", number(d.Rounds)), pair("Checks timeout", timeout),
		pair("Reply wait", replyWait))

	p := d.Policy
	paths := card{title: st.bold.Render("Route policy: paths"), note: "policy.yaml"}
	for i, l := range [][]string{
		list("Protected", "Any change here makes the class sensitive.", p.ProtectedPaths),
		list("Sensitive", "Code a person must review.", p.SensitivePaths),
		list("Dependency manifests", "Changed alone: a security patch candidate.", p.DependencyManifests),
		list("Preview", "A change here always gets a preview deployment.", p.PreviewPaths),
	} {
		if i > 0 {
			paths.lines = append(paths.lines, "")
		}
		paths.lines = append(paths.lines, l...)
	}

	test := "-"
	if p.Low.BugfixNeedsTest != nil {
		test = "no"
		if *p.Low.BugfixNeedsTest {
			test = "yes"
		}
	}
	low := card{title: st.bold.Render("Route policy: low class"), note: "policy.yaml"}
	if d.Route != "" {
		low.lines = append(low.lines, wrap("The router checks the diff and test coverage.", inner)...)
	} else {
		low.lines = append(low.lines, list("Paths", "A change only here may take the low class.", p.Low.Paths)...)
	}
	low.lines = append(low.lines, "",
		pair("Most files", number(p.Low.MaxFiles)),
		pair("Most lines", number(p.Low.MaxLines)),
		pair("Bug fix needs a test", test))

	out := []string{st.bold.Render("Settings")}
	return append(out, st.grid([]card{labels, checks, paths, low}, w, n)...)
}

// ensureVisible scrolls the main pane so the cursor (or the open pane) is on screen.
func (m *Model) ensureVisible() {
	w, _ := m.size()
	bh := m.bodyHeight()
	if bh <= 0 {
		return
	}
	lines, start, end := m.mainContent(mainWidth(w), bh)
	if end >= m.scroll+bh {
		m.scroll = end - bh + 1
	}
	if start < m.scroll {
		m.scroll = start
	}
	m.scroll = clamp(m.scroll, 0, max(0, len(lines)-bh))
	m.clampPrompt()
}

func (m *Model) clampScroll() {
	w, _ := m.size()
	bh := m.bodyHeight()
	lines, _, _ := m.mainContent(mainWidth(w), bh)
	m.scroll = clamp(m.scroll, 0, max(0, len(lines)-bh))
}
