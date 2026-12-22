package controller

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/merge"
)

// definitionPath is definition.PATH.
const definitionPath = ".kfactory"

// definitionSource is how the proof bundle and the log name the definition in force.
func definitionSource(d *Def) string {
	sha := d.sourceSHA()
	if sha == "" {
		sha = "unknown"
	}
	return fmt.Sprintf("repository (%s/ at `%s`)", definitionPath, sha)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// proofBundle is the proof bundle comment (Markdown). reviews: every kfactory review of the pull
// request by a reviewer of the definition, oldest first, as roleReviews returns them. handoff:
// why a person takes it (needsHuman), or "". declined: the author's decline, or nil. repo is the
// watched repository.
func proofBundle(repo string, issue IssueView, pr *PRView, commits []Commit, statuses map[string]StatusView, route *Route,
	decision merge.Decision, reviews []RoleReview, handoff string, d *Def, declined *Declined) string {
	head := pr.Head
	lines := []string{fmt.Sprintf("<!-- kfactory:proof %s -->", head), "## kfactory proof bundle", "",
		fmt.Sprintf("Issue: [%s#%d](%s) %s", repo, issue.Number, issue.HTMLURL, issue.Title),
		fmt.Sprintf("Head: `%s`", head), "Definition: " + definitionSource(d), "", "### What was done, per round", ""}
	byRound := map[int][]string{}
	own := ownCommits(commits, pr.FeatureHead)
	if built := commits[:len(commits)-len(own)]; len(built) > 0 {
		lines = append(lines, fmt.Sprintf("- Sub-issues, merged before this pull request: %d commit(s) up to `%s`", len(built), truncate(pr.FeatureHead, 7)))
	}
	for _, c := range own {
		msg := c.Commit.Message
		title := "(no message)"
		if msg != "" {
			title = splitLines(msg)[0]
		}
		r := commitRound(msg)
		byRound[r] = append(byRound[r], fmt.Sprintf("%s (`%s`)", title, truncate(c.SHA, 7)))
	}
	for _, r := range slices.Sorted(maps.Keys(byRound)) {
		label := "Commits without a round"
		if r != 0 {
			label = fmt.Sprintf("Round %d", r)
		}
		lines = append(lines, fmt.Sprintf("- %s: ", label)+strings.Join(byRound[r], "; "))
	}
	lines = append(lines, "", "### Verdicts", "")
	for _, r := range reviews {
		where := "this head"
		if r.Commit != head {
			where = fmt.Sprintf("`%s`", truncate(r.Commit, 7))
		}
		lines = append(lines, fmt.Sprintf("- %s: %s on %s, [review](%s)", r.Profile, r.Verdict, where, r.URL))
	}
	for _, p := range d.Stages.Review {
		found := false
		for _, r := range reviews {
			if r.Profile == p && r.Commit == head {
				found = true
				break
			}
		}
		if !found {
			verdict := verdictOf(statuses["kfactory/"+p].State)
			if verdict == "" {
				verdict = "none"
			}
			lines = append(lines, fmt.Sprintf("- %s: %s on this head, no review found", p, verdict))
		}
	}
	if len(d.Stages.Review) == 0 {
		lines = append(lines, "- the definition has no review stage")
	}
	lines = append(lines, "", "### Statuses on this head", "", "| Context | State | Description |", "|---|---|---|")
	for _, c := range slices.Sorted(maps.Keys(statuses)) {
		s := statuses[c]
		desc := strings.ReplaceAll(strings.ReplaceAll(s.Description, "|", "/"), "\n", " ")
		lines = append(lines, fmt.Sprintf("| %s | %s | %s |", c, orDash(s.State), desc))
	}
	lines = append(lines, "", "### Route", "",
		fmt.Sprintf("Class: %s (`%s`)", route.Class, statuses[cRoute].Description), "")
	if route.RaisedFrom != "" {
		lines = append(lines, fmt.Sprintf("Raised from %s: the highest class among the merged sub-issues.", route.RaisedFrom), "")
	}
	lines = append(lines, "### Merge decision", "", fmt.Sprintf("Route: %s. Ready: %s.", decision.Route, yesNo(decision.Ready)), "")
	for _, r := range decision.Reasons {
		lines = append(lines, "- "+r)
	}
	if declined != nil {
		lines = append(lines, "", fmt.Sprintf("### The author declined round %d", declined.Round), "")
		text := declined.Text
		if text == "" {
			text = "(no reason given)"
		}
		for _, line := range splitLines(text) {
			lines = append(lines, "> "+line)
		}
		if declined.URL != "" {
			lines = append(lines, "", fmt.Sprintf("[The author's comment](%s)", declined.URL))
		}
	}
	if handoff != "" {
		lines = append(lines, "", fmt.Sprintf("A person takes it from here (%s): %s.", d.Labels.NeedsHuman, handoff))
	}
	// The first line is the controller's own marker; everything after it quotes text others wrote
	// (titles, commit messages, status descriptions, the author's decline reason).
	return lines[0] + "\n" + neutralize(strings.Join(lines[1:], "\n")) + "\n"
}

// orDash is s, or "-" when it is empty (a status without a state).
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// splitLines splits text into lines at \n, \r\n and \r, without a trailing empty line.
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	parts := strings.Split(s, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}
