package blueprint

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/validate"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const defaultLabel = "kfactory"

// checkout is what the working copy says about sending a blueprint.
type checkout struct {
	Label    string   // the trigger label
	Warnings []string // one line each
}

var remoteRE = regexp.MustCompile(`(?i)[/:@]([a-z0-9-]+/[a-z0-9_.-]+?)(?:\.git)?/?$`)

// remotes are the OWNER/NAME of the checkout's git remotes, lower case.
func remotes(root string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "git", "-C", root, "config", "--get-regexp", `^remote\..*\.url$`).Output()
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.Lines(string(raw)) {
		_, url, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := remoteRE.FindStringSubmatch(url); m != nil {
			out = append(out, strings.ToLower(m[1]))
		}
	}
	return out
}

// inspect reads the checkout. It never fails: what cannot be read becomes a warning.
func inspect(root string, b *Blueprint) checkout {
	c := checkout{Label: defaultLabel, Warnings: concealed(b)}
	if b.partial() {
		c.Warnings = append(c.Warnings, partialNote)
	}
	warn := func(s string) { c.Warnings = append(c.Warnings, s) }
	mine := false
	for _, r := range remotes(root) {
		mine = mine || r == strings.ToLower(b.Repository)
	}
	if !mine {
		warn("This is not a checkout of " + b.Repository + ", so its definition was not read. The label " + defaultLabel + " is a guess.")
		return c
	}
	d, err := validate.Load(root)
	if err != nil {
		warn("The factory's definition cannot be read, so the label " + defaultLabel + " is a guess: " + err.Error())
		return c
	}
	c.Label = d.Labels.Trigger
	if d.IssueSpec == "" {
		warn("The repository has no issue spec (.kfactory/issue-spec.md), so there are no rules to check against.")
	}
	if b.Feature == nil {
		return c
	}
	if d.Features == nil {
		warn("factory.yaml does not ask for feature branches (the features key). The factory would build the parent as one ordinary issue.")
	} else {
		warn("The operator must allow feature branches too (features.enabled). That cannot be seen from here. Without it, the factory builds the parent as one ordinary issue.")
	}
	ci, err := validate.FeatureBranchWarnings(root, d.Checks.Required)
	if err != nil {
		warn("CI on feature branches could not be checked: " + err.Error())
	}
	c.Warnings = append(c.Warnings, ci...)

	return c
}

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
		doc := goldmark.DefaultParser().Parse(text.NewReader(source), parser.WithContext(pc))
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
