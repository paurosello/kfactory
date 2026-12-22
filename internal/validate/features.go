package validate

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// sampleFeatureBranch stands for every feature branch, kfactory/issue-<parent>.
const sampleFeatureBranch = "kfactory/issue-1"

// FeatureBranchWarnings says why a pull request into a feature branch (kfactory/issue-<n>) might
// get no result for a required check: a pull_request workflow whose branch filter leaves such
// branches out. One line for each problem, none when nothing was found. A check that another
// workflow without such a filter also reports is not a problem, nor is one that a push to the
// sub-issue's own branch reports: the factory reads the checks of the pull request's head commit,
// whatever event started them.
func FeatureBranchWarnings(root string, required []string) ([]string, error) {
	r, err := InspectCI(root)
	if err != nil || r == nil {
		return nil, err
	}
	var out []string
	for _, check := range required {
		var filtered []CIJob
		runs := false
		for _, j := range r.Jobs {
			if j.Name != check {
				continue
			}
			if j.featureFilter == "" {
				runs = true
			} else {
				filtered = append(filtered, j)
			}
		}
		never, why := "never reports", ""
		for _, p := range r.pushes {
			switch {
			case p.name != check:
			case p.unsure == "":
				runs = true
			case why == "":
				never, why = "may not report", fmt.Sprintf(" (%s runs it on a push, but %s)", p.workflow, p.unsure)
			}
		}
		if runs {
			continue
		}
		if why == "" && len(r.Warnings) > 0 {
			never, why = "may not report", " (not every workflow could be read)"
		}
		for _, j := range filtered {
			out = append(out, fmt.Sprintf("%s: %s leaves out feature branches (kfactory/issue-<n>), so the required check %q "+
				"%s on a sub-issue's pull request%s; add \"kfactory/**\" to the branches it runs for", j.Workflow, j.featureFilter, check, never, why))
		}
	}
	return out, nil
}

// pushJob is a job that a push to a sub-issue's branch runs. unsure says why it may not, "" when
// it does.
type pushJob struct{ workflow, name, unsure string }

// pushJobs lists the jobs of a workflow with a push trigger that a push to a sub-issue's branch
// starts. That branch, the head of the pull request, is kfactory/issue-<n> like the feature
// branch it goes into. on is the workflow's on key.
func pushJobs(workflow string, on any, jobs map[string]any) []pushJob {
	unsure := ""
	if triggers, ok := on.(map[string]any); ok {
		cfg, _ := triggers["push"].(map[string]any)
		has := func(keys ...string) bool {
			return slices.ContainsFunc(keys, func(k string) bool { _, ok := cfg[k]; return ok })
		}
		if has("tags", "tags-ignore") && !has("branches", "branches-ignore") {
			return nil // tags only
		}
		// issue numbers of different lengths, for a pattern such as kfactory/issue-[0-9]
		one, many := excludingFilter(cfg, sampleFeatureBranch), excludingFilter(cfg, "kfactory/issue-234")
		switch {
		case one != "" && many != "":
			return nil
		case one != "" || many != "":
			unsure = "only for some issue numbers"
		case has("paths", "paths-ignore"):
			unsure = "only for some changed paths"
		}
	}
	var out []pushJob
	for _, k := range slices.Sorted(maps.Keys(jobs)) {
		p := pushJob{workflow, k, unsure}
		if job, ok := jobs[k].(map[string]any); ok {
			if name, ok := job["name"]; ok {
				p.name = fmt.Sprint(name)
			}
			for _, key := range []string{"if", "uses", "strategy"} {
				if _, ok := job[key]; ok && p.unsure == "" {
					p.unsure = "the job has " + key
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// featureFilter names the branch filters that stop a workflow on a pull request into a feature
// branch, "" when it runs. on is the workflow's on key. A workflow with several pull request
// events runs when any of them does.
func featureFilter(on any) string {
	triggers, ok := on.(map[string]any)
	if !ok {
		return ""
	}
	var filters []string
	for _, event := range []string{"pull_request", "pull_request_target"} {
		cfg, present := triggers[event]
		if !present {
			continue
		}
		key := excludingFilter(cfg, sampleFeatureBranch)
		if key == "" {
			return ""
		}
		filters = append(filters, event+"."+key)
	}
	return strings.Join(filters, " and ")
}

// excludingFilter is the branch filter of one event that leaves branch out, or "".
func excludingFilter(cfg any, branch string) string {
	m, ok := cfg.(map[string]any)
	if !ok {
		return ""
	}
	if v, ok := m["branches"]; ok && !branchMatches(patterns(v), branch) {
		return "branches"
	}
	if v, ok := m["branches-ignore"]; ok && branchMatches(patterns(v), branch) {
		return "branches-ignore"
	}
	return ""
}

func patterns(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, len(x))
		for i, p := range x {
			out[i] = fmt.Sprint(p)
		}
		return out
	}
	return nil
}

// branchMatches applies GitHub's workflow filter patterns in order: a later pattern overrides an
// earlier one, and one that starts with ! takes branches out again.
func branchMatches(globs []string, branch string) bool {
	matched := false
	for _, g := range globs {
		negative := strings.HasPrefix(g, "!")
		if workflowGlob(strings.TrimPrefix(g, "!"), branch) {
			matched = !negative
		}
	}
	return matched
}

// workflowGlob matches one of GitHub's workflow filter patterns: * is any run of characters
// except /, ** any run, ? and + repeat the character before them as in a regular expression, []
// is a set of characters and \ escapes the next one.
func workflowGlob(glob, name string) bool {
	var b strings.Builder
	b.WriteString(`\A(?:`)
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '\\' && i+1 < len(glob):
			i++
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		case slices.Contains([]byte("?+[]"), c), c >= 0x80: // the bytes of a longer character stay together
			b.WriteByte(c)
		default:
			// also inside [], where the escape of a - would end a range
			if c == '-' {
				b.WriteByte(c)
			} else {
				b.WriteString(regexp.QuoteMeta(string(c)))
			}
		}
	}
	b.WriteString(`)\z`)
	rx, err := regexp.Compile(b.String())
	return err == nil && rx.MatchString(name)
}
