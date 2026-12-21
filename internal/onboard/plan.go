package onboard

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/policy"
)

type pull struct {
	Number            int
	HeadRefOid        string
	StatusCheckRollup []struct{ Name, Context, Conclusion, State, Status string }
}

func (p pull) checks() map[string]string {
	result := map[string]string{}
	for _, c := range p.StatusCheckRollup {
		if c.Context != "" {
			result[c.Context] = c.State
		} else if c.Conclusion == "SKIPPED" && result[c.Name] != "" {
			// another run of the name says more than one that never ran
		} else if c.Conclusion != "" {
			result[c.Name] = c.Conclusion
		} else {
			result[c.Name] = c.Status
		}
	}
	return result
}
func (o options) pulls(branch string) ([]pull, error) {
	args := []string{"pr", "list", "--limit", "1", "--json", "number,headRefOid,statusCheckRollup"}
	if branch != "" {
		args = append(args, "--head", branch, "--state", "open")
	} else {
		args = append(args, "--state", "all")
	}
	data, err := o.command("gh", args...)
	if err != nil {
		return nil, err
	}
	var prs []pull
	err = json.Unmarshal(data, &prs)
	return prs, err
}

func (o options) issueFiles() ([]policy.File, pull, error) {
	prs, err := o.pulls(fmt.Sprintf("kfactory/issue-%d", o.issue))
	if err != nil {
		return nil, pull{}, err
	}
	if len(prs) == 0 {
		return nil, pull{}, nil
	}
	p := prs[0]
	data, err := o.command("gh", "api", "--paginate", "--slurp", fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/files?per_page=100", p.Number))
	if err != nil {
		return nil, p, err
	}
	var pages [][]struct {
		Filename, Status     string
		Additions, Deletions int
		Previous             string `json:"previous_filename"`
	}
	if err := json.Unmarshal(data, &pages); err != nil {
		return nil, p, err
	}
	var files []policy.File
	for _, page := range pages {
		for _, f := range page {
			status := f.Status
			if status != "added" && status != "removed" && status != "renamed" {
				status = "modified"
			}
			files = append(files, policy.File{Path: f.Filename, Status: status, PreviousPath: f.Previous, Additions: f.Additions, Deletions: f.Deletions})
		}
	}
	if len(files) >= 3000 {
		return nil, p, fmt.Errorf("PR file list may be truncated; use --diff")
	}
	return files, p, nil
}

func parseDiff(raw string) ([]policy.File, error) {
	var files []policy.File
	for _, line := range strings.Split(raw, "\x00") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf("invalid git numstat")
		}
		a, e := strconv.Atoi(parts[0])
		b, e2 := strconv.Atoi(parts[1])
		if e != nil || e2 != nil {
			return nil, fmt.Errorf("no line counts for %q", parts[2])
		}
		files = append(files, policy.File{Path: parts[2], Status: "modified", Additions: a, Deletions: b})
	}
	return files, nil
}

func planFloor(d *definition.Definition, files []policy.File) (policy.Classification, error) {
	if d.Stages.Route != "" {
		return policy.RouterFloor(&d.Policy, files)
	}
	return policy.Classify(&d.Policy, files)
}

func estimate(d *definition.Definition, paths []string) (policy.Classification, error) {
	var files []policy.File
	for _, name := range paths {
		if !fs.ValidPath(name) || name == "." {
			return policy.Classification{}, fmt.Errorf("invalid repository path %q", name)
		}
		files = append(files, policy.File{Path: name, Status: "modified", Additions: 1})
	}
	return planFloor(d, files)
}

// Classify every scenario before printing so invalid input never produces a partial batch.
func (o options) planFiles(d *definition.Definition) error {
	results := make([]policy.Classification, len(o.files))
	for i, group := range o.files {
		c, err := estimate(d, strings.Split(group, ","))
		if err != nil {
			return fmt.Errorf("scenario %d: %w", i+1, err)
		}
		results[i] = c
	}
	header := "Estimate assuming one added line per file."
	if d.Stages.Route != "" && len(results) > 1 {
		header += " Policy floors only. The router evaluates the patches on the pull request."
	}
	fmt.Fprintln(o.out, header)
	if len(results) == 1 {
		return o.reportPlan(d, results[0], pull{}, false)
	}
	for i, c := range results {
		fmt.Fprintf(o.out, "%d. %s | %s | preview=%t | %s\n", i+1, o.files[i], c.Floor, c.Preview, strings.Join(c.Reasons, ", "))
	}
	return nil
}

func (o options) plan(d *definition.Definition, explain bool) error {
	var files []policy.File
	var p pull
	var err error
	switch {
	case o.issue > 0 && len(o.files) == 0 && o.diff == "":
		files, p, err = o.issueFiles()
		if err == nil && p.Number == 0 && !explain {
			return fmt.Errorf("issue #%d has no open factory PR; use explain or plan --files", o.issue)
		}
	case o.issue == 0 && len(o.files) > 0 && o.diff == "":
		return o.planFiles(d)
	case o.issue == 0 && len(o.files) == 0 && o.diff != "":
		data, e := o.command("git", "diff", "--no-ext-diff", "--no-textconv", "--numstat", "--no-renames", "-z", "--end-of-options", o.diff, "--")
		if e != nil {
			return e
		}
		files, err = parseDiff(string(data))
	default:
		return fmt.Errorf("select one of --files, --diff or --issue")
	}
	if err != nil {
		return err
	}
	if explain {
		data, err := o.command("gh", "issue", "view", strconv.Itoa(o.issue), "--json", "state,labels")
		if err != nil {
			return err
		}
		var issue issueView
		if err := json.Unmarshal(data, &issue); err != nil {
			return err
		}
		fmt.Fprintf(o.out, "Issue #%d estimated stage and next action: %s\n", o.issue, issue.estimate(d, p))
		if p.Number == 0 {
			return nil
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("empty change")
	}
	c, err := planFloor(d, files)
	if err != nil {
		return err
	}
	return o.reportPlan(d, c, p, explain)
}

func (o options) reportPlan(d *definition.Definition, c policy.Classification, p pull, explain bool) error {
	checks := d.Checks.Required
	if c.Preview {
		checks = append(checks, d.Checks.Preview)
	}
	if p.Number != 0 {
		fmt.Fprintf(o.out, "Issue #%d, PR #%d at %s\n", o.issue, p.Number, p.HeadRefOid)
	}
	fmt.Fprintf(o.out, "Rule floor: %s\nPreview required by policy: %t\nReasons: %s\nChecks: %s\nReviewers: %s\n", c.Floor, c.Preview, strings.Join(c.Reasons, ", "), strings.Join(checks, ", "), strings.Join(d.Stages.Review, ", "))
	if d.Stages.Route != "" {
		fmt.Fprintln(o.out, "The router evaluates the patches on the pull request. This plan shows only the policy floor.")
	}
	if explain {
		states := p.checks()
		if d.Stages.Route != "" {
			checks = append(checks, "kfactory/route")
		}
		for _, role := range d.Stages.Review {
			checks = append(checks, "kfactory/"+role)
		}
		for _, name := range append(checks, "kfactory/decision") {
			s := states[name]
			if s == "" {
				s = "not reported"
			}
			fmt.Fprintf(o.out, "%s: %s\n", name, s)
		}
		fmt.Fprintln(o.out, "Check missing CI names with kfactory doctor --github. Inspect Agent phases with kfactory tui.")
	}
	return nil
}

type issueView struct {
	State  string
	Labels []struct{ Name string }
}

func (i issueView) estimate(d *definition.Definition, p pull) string {
	has := func(name string) bool {
		return slices.ContainsFunc(i.Labels, func(l struct{ Name string }) bool { return l.Name == name })
	}
	switch {
	case i.State == "CLOSED":
		return "closed, no further work"
	case has(d.Labels.NeedsHuman):
		return "human handoff, inspect the latest handoff comment"
	case !has(d.Labels.Trigger):
		return "idle, missing trigger label " + d.Labels.Trigger
	case p.Number == 0:
		if d.Stages.Gate != "" && !has(d.Labels.Ready) {
			if has(d.Labels.NeedsInfo) {
				return "gate, check the clarification request and reply on the issue"
			}
			return "gate, check for acceptance criteria or a question"
		}
		return "author, check for a draft PR or an earlier closed PR"
	}
	states := p.checks()
	switch states["kfactory/decision"] {
	case "SUCCESS":
		return "decision ready, inspect the proof bundle and merge status"
	case "FAILURE", "ERROR":
		return "decision not ready, inspect the proof bundle and handoff"
	}
	if states["kfactory/route"] != "SUCCESS" {
		return "routing, inspect kfactory/route"
	}
	for _, name := range d.Checks.Required {
		switch states[name] {
		case "SUCCESS":
		case "FAILURE", "ERROR":
			return "checks, inspect failed check " + name
		case "SKIPPED":
			return "checks, required check " + name + " was skipped and does not count as passed; its job must always run"
		default:
			return "checks, check whether " + name + " started"
		}
	}
	for _, role := range d.Stages.Review {
		if states["kfactory/"+role] != "SUCCESS" {
			return "review, inspect kfactory/" + role
		}
	}
	return "decision, inspect preview requirements and kfactory/decision"
}
