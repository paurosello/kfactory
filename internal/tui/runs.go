package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/paurosello/kfactory/internal/runs"
)

const runWarning = "Run history unavailable. Check the KFactoryRun CRD and read permissions."

// A retained run can outlive the last Agent and even the repository registration.
func (s *Snapshot) setRuns(records []runs.Run) {
	known := map[string]bool{}
	for _, repo := range s.Cluster.Repos {
		known[repo.Name] = true
	}
	for _, r := range records {
		if !known[r.Spec.Repository] {
			known[r.Spec.Repository] = true
			s.Cluster.Repos = append(s.Cluster.Repos, Repo{Name: r.Spec.Repository})
		}
	}
	slices.SortFunc(s.Cluster.Repos, func(a, b Repo) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(records, func(a, b runs.Run) int {
		return cmp.Or(cmp.Compare(b.Status.LastTransitionAt, a.Status.LastTransitionAt), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	s.Runs = records
}

func (m *Model) runContent(w int) []string {
	if m.runsError != "" {
		return styleLines(m.st.muted, wrap(m.runsError, w))
	}
	var lines []string
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)
	}
	for _, r := range m.runs {
		if r.Spec.Repository != m.repo {
			continue
		}
		s := r.Status
		title := fmt.Sprintf("Issue #%d", r.Spec.Issue)
		if s.PullRequest > 0 {
			title += fmt.Sprintf("  PR #%d", s.PullRequest)
		}
		title += "  " + cmp.Or(s.Phase, "Pending")
		if s.Stage != "" {
			title += " · " + s.Stage
		}
		if s.Round > 0 {
			title += fmt.Sprintf(" · round %d", s.Round)
		}
		if s.Title != "" {
			title += " · " + s.Title
		}
		lines = append(lines, m.st.bold.Render(cut(clean(title), w)))
		details := []string{r.Namespace + "/" + r.Name}
		if s.Decision != nil {
			details = append(details, s.Decision.Route)
		}
		details = append(details, s.Classification, s.Reason, sha7(s.Head), s.LastTransitionAt)
		lines = append(lines, styleLines(m.st.muted, wrap(clean(strings.Join(slices.DeleteFunc(details, func(x string) bool { return x == "" }), " · ")), w))...)
		lines = append(lines, "")
	}
	if len(lines) == 0 {
		return []string{m.st.muted.Render("No retained runs.")}
	}
	return lines
}
