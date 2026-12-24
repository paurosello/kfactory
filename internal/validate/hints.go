package validate

import (
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/policy"
)

// writeSummary prints the stages, checks, limits, labels and status contexts of a valid
// definition.
func writeSummary(out io.Writer, d *definition.Definition) {
	s := d.Stages
	fmt.Fprintf(out, "  stages:   gate=%s author=%s route=%s review=[%s]\n",
		cmp.Or(s.Gate, "none"), s.Author, cmp.Or(s.Route, "none"), strings.Join(s.Review, ", "))
	fmt.Fprintf(out, "  checks:   required=[%s]\n", strings.Join(d.Checks.Required, ", "))
	fmt.Fprintf(out, "  limits:   rounds=%d checksTimeoutSeconds=%d replyWaitSeconds=%d\n", d.Limits.Rounds,
		d.Limits.ChecksTimeoutSeconds, d.Limits.ReplyWaitSeconds)
	l := d.Labels
	fmt.Fprintf(out, "  labels:   %s\n", strings.Join([]string{l.Trigger, l.NeedsInfo, l.Ready, l.NeedsHuman}, ", "))
	contexts := []string{"kfactory/decision", "kfactory/route"}
	for _, r := range s.Review {
		contexts = append(contexts, "kfactory/"+r)
	}
	fmt.Fprintf(out, "  contexts: %s\n", strings.Join(contexts, ", "))
	if d.IssueSpec != "" {
		fmt.Fprintf(out, "  issues:   %s\n", definition.IssueSpecPath)
	}
	if d.StartApproval != "" {
		fmt.Fprintf(out, "  start:    approved by %s\n", d.StartApproval)
	}
	if d.Features != nil {
		fmt.Fprintf(out, "  features: parallel=%d\n", d.Features.Parallel)
	}
}

// ProjectFiles lists repository-relative paths: git's list when repo is a work tree, a walk
// otherwise (skipping .git, node_modules and .venv).
func ProjectFiles(repo string) []string {
	cmd := exec.Command("git", "-C", repo, "-c", "core.fsmonitor=false", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if b, err := cmd.Output(); err == nil {
		var out []string
		for _, line := range strings.Split(string(b), "\x00") {
			if line != "" {
				out = append(out, line)
			}
		}
		return out
	}
	var found []string
	_ = filepath.WalkDir(repo, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if p != repo && (e.Name() == ".git" || e.Name() == "node_modules" || e.Name() == ".venv") {
				return filepath.SkipDir
			}
			return nil
		}
		if e.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return nil // a link to a folder is listed as a folder and not followed
			}
		}
		rel, _ := filepath.Rel(repo, p)
		found = append(found, filepath.ToSlash(rel))
		return nil
	})
	return found
}

// CIJob preserves the evidence behind each potential pull request check.
// A static name alone cannot establish that a check is required.
type CIJob struct {
	Workflow string   `json:"workflow"`
	Name     string   `json:"name"`
	Review   []string `json:"review,omitempty"`
	// featureFilter names the branch filter that leaves feature branches out, "" for none.
	featureFilter string
}

type CIReport struct {
	Jobs     []CIJob  `json:"jobs,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	// pushes are the jobs that a push to a sub-issue's branch runs, or may run.
	pushes []pushJob
}

func (r *CIReport) Names() map[string]bool {
	if r == nil {
		return nil
	}
	names := map[string]bool{}
	for _, j := range r.Jobs {
		names[j.Name] = true
	}
	return names
}

// Candidates excludes ambiguous names even when a second job with the
// same name appears to be unconditional.
func (r *CIReport) Candidates() []string {
	names := r.Names()
	if r != nil {
		seen := map[string]bool{}
		for _, j := range r.Jobs {
			if len(j.Review) > 0 || seen[j.Name] {
				delete(names, j.Name)
			}
			seen[j.Name] = true
		}
	}
	out := slices.AppendSeq([]string{}, maps.Keys(names)) // never nil: staticCandidates is [] in JSON
	slices.Sort(out)
	return out
}

func InspectCI(repo string) (*CIReport, error) {
	folder := filepath.Join(repo, ".github", "workflows")
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return nil, nil
	}
	report := new(CIReport)
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, fmt.Errorf("cannot list %s: %v", folder, err)
	}
	for _, e := range entries {
		f := e.Name()
		if !strings.HasSuffix(f, ".yml") && !strings.HasSuffix(f, ".yaml") {
			continue
		}
		if !e.Type().IsRegular() {
			report.Warnings = append(report.Warnings, "skipped non-regular workflow "+f)
			continue
		}
		b, err := os.ReadFile(filepath.Join(folder, f))
		if err != nil {
			report.Warnings = append(report.Warnings, "cannot inspect "+f)
			continue
		}
		if !utf8.Valid(b) {
			return nil, fmt.Errorf("%s is not UTF-8 text", f)
		}
		doc, err := definition.ParseYAML(string(b))
		if err != nil {
			report.Warnings = append(report.Warnings, "cannot inspect "+f)
			continue
		}
		m, ok := doc.(map[string]any)
		if !ok {
			continue
		}
		on := m["on"]
		var events []string
		switch x := on.(type) {
		case string:
			events = []string{x}
		case nil:
		case []any:
			for _, e := range x {
				events = append(events, fmt.Sprint(e))
			}
		case map[string]any:
			events = slices.Sorted(maps.Keys(x))
		default:
			return nil, fmt.Errorf("%s: the on key holds %v", f, on)
		}
		jobs, ok := m["jobs"].(map[string]any)
		if !ok {
			continue
		}
		if slices.Contains(events, "push") {
			report.pushes = append(report.pushes, pushJobs(f, on, jobs)...)
		}
		if !slices.ContainsFunc(events, func(e string) bool { return strings.HasPrefix(e, "pull_request") }) {
			continue
		}
		var review []string
		if !slices.Contains(events, "pull_request") {
			review = append(review, "other PR event")
		}
		if triggers, ok := on.(map[string]any); ok {
			if cfg := triggers["pull_request"]; cfg != nil {
				if filters, ok := cfg.(map[string]any); ok {
					for _, key := range slices.Sorted(maps.Keys(filters)) {
						review = append(review, "pull_request."+key)
					}
				} else {
					review = append(review, "unknown trigger")
				}
			}
		}
		filter := featureFilter(on)
		for _, k := range slices.Sorted(maps.Keys(jobs)) {
			var name any = k
			job, isMap := jobs[k].(map[string]any)
			if n, present := job["name"]; isMap && present {
				name = n
			}
			j := CIJob{Workflow: f, Name: fmt.Sprint(name), Review: slices.Clone(review), featureFilter: filter}
			if !definition.ValidCheckName(name) {
				j.Review = append(j.Review, "invalid check name")
			}
			if isMap {
				for _, key := range []string{"if", "needs", "uses", "strategy"} {
					if _, found := job[key]; found {
						j.Review = append(j.Review, key)
					}
				}
			} else {
				j.Review = append(j.Review, "unknown job")
			}
			if strings.Contains(j.Name, "${{") {
				j.Review = append(j.Review, "dynamic name")
			}
			report.Jobs = append(report.Jobs, j)
		}
	}
	return report, nil
}

var ownerPlaceholder = regexp.MustCompile(`@OWNER\b`)

// Hints reports possible integration problems.
func Hints(repo string, d *definition.Definition) []string {
	r, err := InspectCI(repo)
	var h []string
	if err == nil {
		h, err = ProjectHints(repo, d, r.Names(), ProjectFiles(repo))
	}
	if err != nil {
		// a hint must never turn a valid definition into a failure
		return []string{"could not look for hints: " + err.Error()}
	}
	return h
}

// ProjectHints reuses an existing inventory when producing a combined report.
func ProjectHints(repo string, d *definition.Definition, jobs map[string]bool, files []string) ([]string, error) {
	var out []string
	if jobs == nil {
		out = append(out, fmt.Sprintf("no .github/workflows/ here: checks.required (%s) must be reported by something else",
			strings.Join(d.Checks.Required, ", ")))
	} else {
		found := strings.Join(slices.Sorted(maps.Keys(jobs)), ", ")
		if found == "" {
			found = "none"
		}
		for _, c := range d.Checks.Required {
			if !jobs[c] {
				out = append(out, fmt.Sprintf("checks.required names %s, but no pull_request workflow job has that name "+
					"(found: %s). A matrix job or a reusable workflow reports under a longer name.", strconv.Quote(c), found))
			}
		}
	}

	anyMatch := func(glob string) bool {
		for _, f := range files {
			if policy.MatchPath(glob, f) {
				return true
			}
		}
		return false
	}
	p := d.Policy
	for _, kv := range []struct {
		key   string
		globs []string
	}{{"protected_paths", p.ProtectedPaths}, {"sensitive_paths", p.SensitivePaths},
		{"dependency_manifests", p.DependencyManifests}} {
		for _, g := range kv.globs {
			if !anyMatch(g) {
				out = append(out, fmt.Sprintf("%s: %s matches no file in the repository today", kv.key, strconv.Quote(g)))
			}
		}
	}
	if d.Stages.Route == "" && p.Low.BugfixNeedsTest {
		found := false
		for _, g := range p.Low.TestPaths {
			if anyMatch(g) {
				found = true
				break
			}
		}
		if !found {
			globs := make([]string, len(p.Low.TestPaths))
			for i, g := range p.Low.TestPaths {
				globs[i] = strconv.Quote(g)
			}
			out = append(out, fmt.Sprintf("low.bugfix_needs_test is true but no file matches low.test_paths (%s): "+
				"a bug fix outside low.paths can be low only if it touches a test there, so set low.test_paths "+
				"to where the tests live (for Go, \"**/*_test.go\")", strings.Join(globs, ", ")))
		}
	}
	for _, m := range p.DependencyManifests {
		if m[strings.LastIndex(m, "/")+1:] == "go.mod" {
			sum := m[:len(m)-len("go.mod")] + "go.sum"
			if !slices.Contains(p.DependencyManifests, sum) {
				out = append(out, fmt.Sprintf("dependency_manifests: %s is listed without %s; a Go module bump nearly "+
					"always changes go.sum too, and go.sum changed with it makes the class sensitive", strconv.Quote(m), strconv.Quote(sum)))
			}
		}
	}
	owners := ""
	for _, f := range definition.CodeOwnersPaths {
		if slices.Contains(files, f) {
			owners = f
			break
		}
	}
	byOwner := d.StartApproval == definition.StartByCodeOwners
	if byOwner && owners == "" {
		out = append(out, "startApproval is codeowners but there is no CODEOWNERS file, so no issue starts")
	}
	if owners == "" {
		out = append(out, "no CODEOWNERS file: nothing but the policy makes a person review the protected paths")
	} else {
		b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(owners)))
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %v", owners, err)
		}
		if !utf8.Valid(b) {
			return nil, fmt.Errorf("%s is not UTF-8 text", owners)
		}
		text := string(b)
		if ownerPlaceholder.MatchString(text) {
			out = append(out, fmt.Sprintf("%s still holds the placeholder @OWNER", owners))
		}
		if !strings.Contains(text, ".kfactory") {
			out = append(out, fmt.Sprintf("%s does not list /.kfactory/", owners))
		}
		if users, teams := definition.CodeOwners(text); byOwner {
			if len(users) == 0 {
				out = append(out, fmt.Sprintf("startApproval is codeowners but %s names no user, so no issue starts", owners))
			}
			if len(teams) > 0 {
				out = append(out, fmt.Sprintf("%s names a team (@%s): startApproval counts only the users named there, so members of the team "+
					"cannot start an issue unless they are listed themselves", owners, strings.Join(teams, ", @")))
			}
			if !p.Protects(owners) {
				out = append(out, fmt.Sprintf("%s decides who starts the factory but is not in protected_paths: add it, so that a person reviews "+
					"every change to it", owners))
			}
		}
	}
	security := false
	for _, r := range d.Roles {
		if r.Security {
			security = true
		}
	}
	if d.IssueSpec != "" {
		if gate := d.Stages.Gate; gate == "" {
			out = append(out, fmt.Sprintf("%s exists but the definition has no gate stage, so nothing checks issues against it", definition.IssueSpecPath))
		} else if p := d.Roles[gate].Prompt; !strings.Contains(p, "issue_spec") && !strings.Contains(p, "issue-spec.md") {
			out = append(out, fmt.Sprintf("%s exists but the prompt in roles/%s.yaml does not mention issue_spec, the field of get_issue that holds it, "+
				"so the gate may not apply it; copy the lines on it from the starter's role (kfactory llm config roles)", definition.IssueSpecPath, gate))
		}
	}
	if d.Features != nil {
		warnings, err := FeatureBranchWarnings(repo, d.Checks.Required)
		if err != nil {
			return nil, err
		}
		out = append(out, warnings...)
	}
	if !security {
		out = append(out, "no reviewer has security: true, so every change takes the human route")
	}
	return out, nil
}
