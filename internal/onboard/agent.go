package onboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/policy"
	"github.com/paurosello/kfactory/internal/validate"
)

type report struct {
	Completed  []string                   `json:"completed,omitempty"`
	Source     string                     `json:"source"`
	Proposal   string                     `json:"proposal,omitempty"`
	Valid      bool                       `json:"valid"`
	Workflow   *validate.CIReport         `json:"ci,omitempty"`
	Candidates []string                   `json:"staticCandidates"`
	Observed   []sample                   `json:"observed,omitempty"`
	Skipped    []string                   `json:"unverified"`
	Inventory  map[string]*examples       `json:"inventory,omitempty"`
	Changed    []string                   `json:"changes,omitempty"`
	Effective  map[string]json.RawMessage `json:"effective,omitempty"`
	Mandatory  []string                   `json:"previewRequiredFor,omitempty"`
	Warnings   []string                   `json:"warnings,omitempty"`
	Errors     []string                   `json:"errors,omitempty"`
	Coverage   map[string]int             `json:"realScenariosByFloor,omitempty"`
	Passed     int                        `json:"scenariosPassed"`
	Exceptions []exception                `json:"exceptions,omitempty"`
}

type sample struct {
	PR       int      `json:"pr"`
	DocsOnly bool     `json:"markdownOnly"`
	Checks   []string `json:"observedNames"`
	Other    int      `json:"otherNames,omitempty"`
}

// Only the explicit --github option uses a remote service. Sampled names
// are evidence of actual reporting, never proof of branch protection.
func (o options) sampleChecks(names map[string]bool) ([]sample, error) {
	data, err := o.command("gh", "pr", "list", "--state", "merged", "--limit", "10", "--json", "number,files,statusCheckRollup,changedFiles")
	if err != nil {
		return nil, err
	}
	var prs []struct {
		pull
		Files        []struct{ Path string }
		ChangedFiles int
	}
	if err = json.Unmarshal(data, &prs); err != nil {
		return nil, err
	}
	var out []sample
	for _, pr := range prs {
		docs := len(pr.Files) > 0 && len(pr.Files) == pr.ChangedFiles
		for _, f := range pr.Files {
			docs = docs && strings.HasSuffix(strings.ToLower(f.Path), ".md")
		}
		if len(out) >= 3 && (!docs || slices.ContainsFunc(out, func(s sample) bool { return s.DocsOnly })) {
			continue
		}
		row := sample{PR: pr.Number, DocsOnly: docs}
		for name := range pr.checks() {
			if names[name] {
				row.Checks = append(row.Checks, name)
			} else {
				row.Other++
			}
		}
		slices.Sort(row.Checks)
		out = append(out, row)
	}
	return out, nil
}

func (o options) agentReport() error {
	if o.find != "" {
		return o.searchSource()
	}
	r := report{Skipped: []string{"cluster", "branch protection", "project tools and CI execution"}}
	if !o.github {
		r.Skipped = append(r.Skipped, "GitHub")
	}
	d, err := validate.Load(o.root)
	missing := errors.Is(err, validate.ErrNoDefinition)
	if err != nil && !missing {
		r.Errors = append(r.Errors, err.Error())
		return o.emit(r)
	}

	r.Source = definition.SourceRepository
	r.Workflow, err = validate.InspectCI(o.root)
	if err != nil {
		r.Warnings = append(r.Warnings, err.Error())
	} else {
		r.Completed = append(r.Completed, "workflow inspection")
	}
	r.Candidates = r.Workflow.Candidates()
	if o.github {
		names := r.Workflow.Names()
		if names == nil {
			names = map[string]bool{}
		}
		if !missing {
			for _, c := range d.Checks.Required {
				names[c] = true
			}
		}
		r.Observed, err = o.sampleChecks(names)
		if err != nil || len(r.Observed) == 0 {
			r.Skipped = append(r.Skipped, "PR checks unavailable")
		}
	}
	if len(r.Observed) > 0 {
		r.Completed = append(r.Completed, "PR check sample")
	}
	files := validate.ProjectFiles(o.root)
	if status, e := o.command("git", "--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all", "--", "."); e != nil {
		r.Skipped = append(r.Skipped, "git status")
	} else {
		r.Completed = append(r.Completed, "git status")
		if len(status) > 0 {
			r.Changed = strings.Split(strings.TrimSuffix(string(status), "\n"), "\n")
			if len(r.Changed) > 30 {
				r.Changed = r.Changed[:30]
				r.Warnings = append(r.Warnings, "Only first 30 changes shown. Review git status.")
			}
		}
	}
	if missing {
		// No definition: report it missing and evaluate what kfactory init would write.
		r.Inventory = inventory(files)
		r.Warnings = append(r.Warnings, fmt.Sprintf("No %s: the repository has no definition yet. Review the proposal, then create the definition with kfactory init.", factoryPath))
		if warning := proposalWarning(r.Candidates); warning != "" {
			r.Warnings = append(r.Warnings, warning)
		}
		starter, proposed, e := proposal(r.Candidates)
		if e != nil {
			r.Errors = append(r.Errors, e.Error())
			return o.emit(r)
		}
		r.Proposal = starter[factoryPath]
		d = proposed
		r.Source = "proposal"
		if _, e := os.Lstat(filepath.Join(o.root, definition.Path)); !os.IsNotExist(e) {
			r.Warnings = append(r.Warnings, "Existing .kfactory directory. Preserve files and reconcile manually.")
		}
	} else {
		hints, e := validate.ProjectHints(o.root, d, r.Workflow.Names(), files)
		if e != nil {
			r.Warnings = append(r.Warnings, e.Error())
		} else {
			r.Completed = append(r.Completed, "project hints")
		}
		r.Warnings = append(r.Warnings, hints...)
		if d.Stages.Route == "" && d.Policy.Low.BugfixNeedsTest {
			for _, file := range files {
				if !groups["fixtures"].MatchString(filepath.Base(filepath.Dir(file))) {
					continue
				}
				if slices.ContainsFunc(d.Policy.Low.TestPaths, func(pattern string) bool { return policy.MatchPath(pattern, file) }) {
					r.Warnings = append(r.Warnings, fmt.Sprintf("Check test discovery: %s is in a potential fixture or helper directory but matches low.test_paths.", file))
					break
				}
			}
		}
		names := r.Workflow.Names()
		for _, name := range d.Checks.Required {
			if names[name] && !slices.Contains(r.Candidates, name) {
				r.Warnings = append(r.Warnings, "Review conditional or ambiguous check: "+name)
			}
		}
	}
	for _, pr := range r.Observed {
		for _, name := range d.Checks.Required {
			if !slices.Contains(pr.Checks, name) {
				r.Warnings = append(r.Warnings, fmt.Sprintf("Check %q not observed on PR %d", name, pr.PR))
			}
		}
	}
	if needsTooling(d) {
		r.Skipped = append(r.Skipped, "offline acceptance tester dependencies")
	}
	if len(o.expect) > 0 && r.Source == "proposal" {
		r.Warnings = append(r.Warnings, "Scenarios use the proposed definition. No repository definition was loaded.")
	}
	r.Valid = true
	if err = r.summarize(d); err != nil {
		return err
	}
	if err = r.verify(o.root, d, o.expect); err != nil {
		return err
	}
	r.Completed = append(r.Completed, r.Source+" validation", "effective configuration")
	if len(o.expect) > 0 {
		r.Completed = append(r.Completed, "scenario evaluation")
	}
	return o.emit(r)
}

func (o options) emit(r report) error {
	if err := json.NewEncoder(o.out).Encode(r); err != nil {
		return err
	}
	if len(r.Errors) > 0 || len(r.Exceptions) > 0 {
		return fmt.Errorf("onboarding report has errors or unmet expectations")
	}
	return nil
}

// summarize sets the effective configuration: the definition without its source and its role
// files, whose prompts the report never carries.
func (r *report) summarize(d *definition.Definition) error {
	if err := json.Unmarshal([]byte(definition.Dumps(d)), &r.Effective); err != nil {
		return err
	}
	// The whole policy, test paths included, which the controller wire omits.
	var err error
	r.Effective["policy"], err = json.Marshal(d.Policy)
	if err != nil {
		return err
	}
	delete(r.Effective, "roles")
	delete(r.Effective, "source")
	for _, class := range policy.Classes {
		if policy.RequiresPreview(class) {
			r.Mandatory = append(r.Mandatory, class)
		}
	}
	return nil
}

type exception struct {
	Scenario int                   `json:"scenario"`
	Expected string                `json:"expected"`
	Actual   policy.Classification `json:"actual"`
	Missing  []string              `json:"missing,omitempty"`
}

func (r *report) verify(root string, d *definition.Definition, expects []string) error {
	if len(expects) == 0 {
		return nil
	}
	checkout, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer checkout.Close()
	r.Coverage = map[string]int{}
	for _, class := range policy.Classes {
		r.Coverage[class] = 0
	}
	for i, raw := range expects {
		spec, hypothetical := strings.CutPrefix(raw, "?")
		parts := strings.SplitN(spec, ":", 3)
		if len(parts) != 3 || !slices.Contains(policy.Classes, parts[0]) || (parts[1] != "true" && parts[1] != "false") {
			return fmt.Errorf("expected CLASS:true|false:PATH[,PATH] for scenario %d", i+1)
		}
		files := strings.Split(parts[2], ",")
		c, err := estimate(d, files)
		if err != nil {
			return err
		}
		x := exception{Scenario: i + 1, Expected: raw, Actual: c}
		if c.Floor == policy.Sensitive && len(files) > 1 {
			alone, e := estimate(d, files[:1])
			if e != nil {
				return e
			}
			if alone.Floor != policy.Sensitive {
				r.Warnings = append(r.Warnings, fmt.Sprintf("Scenario %d: %s alone is %s. Another path or combination makes the batch sensitive.", i+1, files[0], alone.Floor))
			}
		}
		if !hypothetical {
			for _, file := range files {
				info, e := checkout.Lstat(filepath.FromSlash(file))
				if e != nil || !info.Mode().IsRegular() {
					x.Missing = append(x.Missing, file)
				}
			}
		}
		if !hypothetical && len(x.Missing) == 0 {
			r.Coverage[c.Floor]++
		}
		if len(x.Missing) > 0 || c.Floor != parts[0] || c.Preview != (parts[1] == "true") {
			r.Exceptions = append(r.Exceptions, x)
		} else {
			r.Passed++
		}
	}
	return nil
}
