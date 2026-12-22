package validate

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// sampleFeatureBranch stands for every feature branch, kfactory/issue-<parent>.
const sampleFeatureBranch = "kfactory/issue-1"

// FeatureBranchWarnings says why a pull request into a feature branch (kfactory/issue-<n>) might
// get no result for a required check: a pull_request workflow whose branch filter leaves such
// branches out. One line for each problem, none when nothing was found. A check that another
// workflow without such a filter also reports is not a problem.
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
		if runs {
			continue
		}
		for _, j := range filtered {
			out = append(out, fmt.Sprintf("%s: %s leaves out feature branches (kfactory/issue-<n>), so the required check %q "+
				"never reports on a sub-issue's pull request; add \"kfactory/**\" to the branches it runs for", j.Workflow, j.featureFilter, check))
		}
	}
	return out, nil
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
