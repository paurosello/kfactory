package blueprint

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

//go:embed static
var static embed.FS

var pageTemplate = template.Must(template.ParseFS(static, "static/page.html"))

// markdown renders issue text. Raw HTML shows as the text it is, comments included: what is sent
// must not hide from the person who approves it. goldmark drops javascript: links, and the page's
// Content-Security-Policy stops anything that would load or run.
var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawHTML{}, 1))))

func render(source string) template.HTML {
	var out bytes.Buffer
	if err := markdown.Convert([]byte(source), &out); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(source) + "</pre>")
	}
	return template.HTML(out.String())
}

type rawHTML struct{}

func (rawHTML) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	show := func(tag string) renderer.NodeRendererFunc {
		return func(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
			if entering {
				_, _ = fmt.Fprintf(w, `<%s class="raw">%s</%s>`, tag, template.HTMLEscapeString(htmlSource(n, source)), tag)
			}
			return ast.WalkSkipChildren, nil
		}
	}
	reg.Register(ast.KindHTMLBlock, show("pre"))
	reg.Register(ast.KindRawHTML, show("code"))
}

// htmlSource is the text of a raw HTML node, "" for any other.
func htmlSource(n ast.Node, source []byte) string {
	switch n := n.(type) {
	case *ast.HTMLBlock:
		s := string(n.Lines().Value(source))
		if n.HasClosure() {
			s += string(n.ClosureLine.Value(source))
		}
		return s
	case *ast.RawHTML:
		return string(n.Segments.Value(source))
	}
	return ""
}

// concealed warns of text that GitHub sends to every reader of the source, the factory included,
// but does not display: HTML comments and link definitions, which can hold any text.
func concealed(b *Blueprint) []string {
	var out []string
	for _, i := range b.all() {
		source, pc, found := []byte(i.Body), parser.NewContext(), false
		doc := markdown.Parser().Parse(text.NewReader(source), parser.WithContext(pc))
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			found = found || entering && strings.Contains(htmlSource(n, source), "<!--")
			return ast.WalkContinue, nil
		})
		if found || len(pc.References()) > 0 {
			out = append(out, "The text of "+i.name()+" holds HTML comments or link definitions, which GitHub does not display but the factory reads. Look at its exact text.")
		}
	}
	return out
}

type item struct {
	Class string // ok, open or bad
	Text  string
}

type issueView struct {
	Key    string // the element id
	Name   string // A, B, ... or Parent
	ID     string
	Title  string
	Short  string // cut to fit a graph node
	Waits  string // A, B
	Body   template.HTML
	Source string // the body as it is sent
	Number int
	X, Y   int
	Chosen bool
}

type graphView struct {
	Width, Height int
	Edges         []string
	Final         struct{ X, Y int }
}

type pageData struct {
	Repository string
	Hash       string
	Label      string
	Check      Check
	Heading    string
	Items      []item
	Warnings   []string
	Parent     *issueView
	Issues     []issueView
	Graph      *graphView
	Footer     string
}

var assumptionsRE = regexp.MustCompile(`(?im)^(?:#{1,6}\s+|\*\*)assumptions\b.*$`)
var listItemRE = regexp.MustCompile(`(?m)^(?:[-*+]|\d+[.)])\s+\S`)
var headingRE = regexp.MustCompile(`(?m)^(?:#{1,6}\s+\S|\*\*[^*\n]+\*\*\s*:?\s*$)`)

// assumptions counts what the text lists under "Assumptions": its list items, or 1 for prose.
func assumptions(body string) int {
	at := assumptionsRE.FindStringIndex(body)
	if at == nil {
		return 0
	}
	rest := body[at[1]:]
	if next := headingRE.FindStringIndex(rest); next != nil {
		rest = rest[:next[0]]
	}
	if n := len(listItemRE.FindAllString(rest, -1)); n > 0 {
		return n
	}
	if text := strings.Trim(strings.ToLower(strings.TrimSpace(rest)), "."); text == "" || text == "none" {
		return 0
	}
	return 1
}

// letter names an issue in the graph.
func letter(n, of int) string {
	if of > 26 {
		return fmt.Sprint(n + 1)
	}
	return string(rune('A' + n))
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func footer(b *Blueprint, label string) string {
	if b.Feature == nil {
		return "Creates 1 issue with the label " + label + "."
	}
	return fmt.Sprintf("Creates 1 parent issue and %s. The label %s goes on the parent, last.", plural(len(b.Issues), "sub-issue"), label)
}

const (
	nodeW, nodeH = 200, 58
	gapX, gapY   = 46, 24
	margin       = 20
)

func newPage(b *Blueprint, check Check, c checkout) pageData {
	p := pageData{Repository: b.Repository, Hash: b.Hash(), Label: c.Label, Check: check, Warnings: c.Warnings, Footer: footer(b, c.Label)}
	names := map[string]string{}
	for n, i := range b.Issues {
		names[i.ID] = letter(n, len(b.Issues))
	}
	for n, i := range b.Issues {
		v := issueView{Key: "issue-" + i.ID, Name: names[i.ID], ID: i.ID, Title: i.Title, Short: cut(i.Title, 21),
			Body: render(i.Body), Source: i.Body, Number: i.Number, Chosen: n == 0}
		waits := make([]string, len(i.WaitsFor))
		for k, w := range i.WaitsFor {
			waits[k] = names[w]
		}
		v.Waits = strings.Join(waits, ", ")
		p.Issues = append(p.Issues, v)
	}
	p.Heading = "Checked against your issue spec"
	if b.Feature != nil {
		f := b.Feature
		p.Parent = &issueView{Key: "parent", Name: "Parent", Title: f.Title, Body: render(f.Body), Source: f.Body, Number: f.Number}
		p.Heading = "Plan check"
		p.Graph = p.layout(b)
	}
	p.Items = items(b, check, c)
	return p
}

// layout places the issues in columns by depth, and the pull request after the last one.
func (p *pageData) layout(b *Blueprint) *graphView {
	layers := b.layers()
	count := map[int]int{}
	last, tallest := 0, 0
	for _, l := range layers {
		count[l]++
		last, tallest = max(last, l), max(tallest, count[l])
	}
	column := func(l int) int { return margin + l*(nodeW+gapX) }
	height := func(n int) int { return n*(nodeH+gapY) - gapY }
	g := &graphView{Width: column(last+1) + nodeW + margin, Height: height(tallest) + 2*margin}
	placed := map[int]int{}
	at := map[string]*issueView{}
	for n, l := range layers {
		v := &p.Issues[n]
		v.X = column(l)
		v.Y = margin + (height(tallest)-height(count[l]))/2 + placed[l]*(nodeH+gapY)
		placed[l]++
		at[v.ID] = v
	}
	g.Final.X, g.Final.Y = column(last+1), margin+(height(tallest)-nodeH)/2
	edge := func(x1, y1, x2, y2 int) {
		x1, y1, y2 = x1+nodeW, y1+nodeH/2, y2+nodeH/2
		mid := gapX / 2
		g.Edges = append(g.Edges, fmt.Sprintf("M%d %dC%d %d %d %d %d %d", x1, y1, x1+mid, y1, x2-mid, y2, x2-2, y2))
	}
	needed := map[string]bool{}
	for _, i := range b.Issues {
		for _, w := range i.WaitsFor {
			needed[w] = true
			edge(at[w].X, at[w].Y, at[i.ID].X, at[i.ID].Y)
		}
	}
	for _, i := range b.Issues {
		if !needed[i.ID] {
			edge(at[i.ID].X, at[i.ID].Y, g.Final.X, g.Final.Y)
		}
	}
	return g
}

// items is the checklist: what the check skill judged, and what this command verified itself.
func items(b *Blueprint, check Check, c checkout) []item {
	var out []item
	add := func(class, text string) { out = append(out, item{class, text}) }
	judged := []string{"Meets the rules of the issue spec"}
	if b.Feature != nil {
		judged = []string{"Every issue meets the requirements", "Every feature result is covered by an issue",
			"Each issue can be tested in isolation", "Each issue has what it relies on", "Each issue fits one coding session"}
	}
	switch check.State {
	case checkReady:
		for _, t := range judged {
			add("ok", t)
		}
	case checkFindings:
		for _, f := range check.Findings {
			add("bad", f)
		}
	case checkStale:
		add("open", "Not checked: the file changed since the last check")
	default:
		add("open", "Not checked yet")
	}
	if b.Feature != nil {
		add("ok", "No circular dependencies")
		if c.CIOK {
			add("ok", "No CI filter found that skips the feature branch")
		}
	}
	n := 0
	for _, i := range b.all() {
		n += assumptions(i.Body)
	}
	if n > 0 {
		add("open", plural(n, "assumption")+" to confirm")
	}
	return out
}
