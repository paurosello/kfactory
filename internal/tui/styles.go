package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// styles holds every style the UI draws with, made from one renderer so the colour profile
// follows the output (no colour when it is not a terminal or NO_COLOR is set). Nothing is told
// by colour alone: the cursor is a ">" marker, the active view is in brackets, and a stage the
// definition leaves out says so in words.
type styles struct {
	bold, faint, muted, danger, warning, success, info, border, selected, title lipgloss.Style
}

func newStyles(r *lipgloss.Renderer) styles {
	if r == nil {
		r = lipgloss.DefaultRenderer()
	}
	c := func(light, dark string) lipgloss.TerminalColor {
		return lipgloss.AdaptiveColor{Light: light, Dark: dark}
	}
	s := r.NewStyle()
	return styles{
		bold:     s.Bold(true),
		title:    s.Bold(true).Foreground(c("#101828", "#f2f4f7")),
		faint:    s.Foreground(c("#808080", "#6c6c6c")),
		muted:    s.Foreground(c("#4d4d4d", "#a8a8a8")),
		danger:   s.Foreground(c("#b42318", "#f97066")),
		warning:  s.Foreground(c("#9a5b00", "#fdb022")),
		success:  s.Foreground(c("#067647", "#47cd89")),
		info:     s.Foreground(c("#175cd3", "#84adff")),
		border:   s.Foreground(c("#b0b0b0", "#4a4a4a")),
		selected: s.Bold(true).Background(c("#e4e7ec", "#2a2f3a")),
	}
}

// phase is the style of an Agent's phase: red failed, green done, blue working, amber starting.
func (st styles) phase(p string) lipgloss.Style {
	switch p {
	case "Failed":
		return st.danger
	case "Done":
		return st.success
	case "TurnSent", "SessionOpen":
		return st.info
	case "Pending", "Ready":
		return st.warning
	}
	return st.faint
}

// fit truncates s to w cells and pads it with spaces to exactly w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// cut truncates s to w cells without padding.
func cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		return ansi.Truncate(s, w, "…")
	}
	return s
}

// wrap breaks plain text into lines of at most w cells, keeping its own line breaks.
func wrap(s string, w int) []string {
	w = max(1, w)
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			out = append(out, "")
			continue
		}
		out = append(out, strings.Split(ansi.Wrap(line, w, ""), "\n")...)
	}
	return out
}

// styleLines applies a style to each line.
func styleLines(s lipgloss.Style, lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = s.Render(l)
	}
	return out
}

// box draws lines in a rounded border w cells wide, with a title and a right-hand note in the
// top edge.
func (st styles) box(lines []string, w int, title, note string) []string {
	if w < 6 {
		out := make([]string, 0, len(lines)+1)
		if title != "" {
			out = append(out, cut(title, w))
		}
		for _, l := range lines {
			out = append(out, cut(l, w))
		}
		return out
	}
	inner := w - 4
	top := "─"
	if title != "" {
		top += " " + cut(title, w-6) + " "
	}
	if note != "" && ansi.StringWidth(top)+ansi.StringWidth(note)+4 <= w-2 {
		fill := w - 2 - ansi.StringWidth(top) - ansi.StringWidth(note) - 3
		top += strings.Repeat("─", fill) + " " + st.faint.Render(note) + " ─"
	}
	top += strings.Repeat("─", max(0, w-2-ansi.StringWidth(top)))
	out := []string{st.border.Render("╭") + borderTitle(st, top) + st.border.Render("╮")}
	for _, l := range lines {
		out = append(out, st.border.Render("│")+" "+fit(l, inner)+" "+st.border.Render("│"))
	}
	out = append(out, st.border.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return out
}

// borderTitle colours the dashes of a box's top edge and leaves its words alone.
func borderTitle(st styles, top string) string {
	var b strings.Builder
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			b.WriteString(st.border.Render(run.String()))
			run.Reset()
		}
	}
	// The note is already styled; only bare dashes at the edges get the border colour.
	for _, r := range top {
		if r == '─' {
			run.WriteRune(r)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

// grid lays boxes side by side, n per row, padding each row's boxes to one height.
func (st styles) grid(cards []card, w, n int) []string {
	n = max(1, n)
	gap := 1
	cw := (w - gap*(n-1)) / n
	var out []string
	for i := 0; i < len(cards); i += n {
		row := cards[i:min(i+n, len(cards))]
		h := 0
		for _, c := range row {
			h = max(h, len(c.lines))
		}
		var boxes [][]string
		for _, c := range row {
			lines := append([]string{}, c.lines...)
			for len(lines) < h {
				lines = append(lines, "")
			}
			boxes = append(boxes, st.box(lines, cw, c.title, c.note))
		}
		for l := 0; l < len(boxes[0]); l++ {
			parts := make([]string, len(boxes))
			for j, b := range boxes {
				if l < len(b) {
					parts[j] = fit(b[l], cw)
				} else {
					parts[j] = strings.Repeat(" ", cw)
				}
			}
			out = append(out, strings.Join(parts, strings.Repeat(" ", gap)))
		}
	}
	return out
}

// card is one box of a grid.
type card struct {
	title, note string
	lines       []string
}
