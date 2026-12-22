package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeWorkflow(t *testing.T, root, name, text string) {
	t.Helper()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The patterns of GitHub's workflow syntax, on branch names.
func TestWorkflowGlob(t *testing.T) {
	for _, c := range []struct {
		glob, name string
		want       bool
	}{
		{"main", "main", true},
		{"main", "main2", false},
		{"*", "main", true},
		{"*", sampleFeatureBranch, false},
		{"**", sampleFeatureBranch, true},
		{"kfactory/**", sampleFeatureBranch, true},
		{"kfactory/*", sampleFeatureBranch, true},
		{"*/*", sampleFeatureBranch, true},
		{"**-1", sampleFeatureBranch, true},
		{"kfactory/issue-[0-9]+", "kfactory/issue-42", true},
		{"kfactory/issue-[0-9]", "kfactory/issue-42", false},
		{"mains?", "main", true},
		{"v1.2", "v1x2", false},
		{`v\*`, "v*", true},
		{`v\*`, "v1", false},
		{"é*", "été", true},
		{"[", "[", false},
	} {
		if got := workflowGlob(c.glob, c.name); got != c.want {
			t.Errorf("%q on %q: %v", c.glob, c.name, got)
		}
	}
}

func TestFeatureBranchWarnings(t *testing.T) {
	for _, c := range []struct {
		on   string
		want string // the filter named in the warning, "" for none
	}{
		{"pull_request", ""},
		{"[push, pull_request]", ""},
		{"{pull_request: {types: [opened]}}", ""},
		{"{pull_request: }", ""},
		{"{pull_request: {branches: [main]}}", "pull_request.branches"},
		{"{pull_request: {branches: main}}", "pull_request.branches"},
		{"{pull_request: {branches: [main, 'kfactory/**']}}", ""},
		{"{pull_request: {branches: ['**', '!kfactory/**']}}", "pull_request.branches"},
		{"{pull_request: {branches: ['!kfactory/**', '**']}}", ""},
		{"{pull_request: {branches-ignore: ['kfactory/**']}}", "pull_request.branches-ignore"},
		{"{pull_request: {branches-ignore: ['*']}}", ""},
		{"{pull_request: {branches: [main]}, pull_request_target: }", ""},
		{"{push: {branches: [main]}, pull_request: }", ""},
	} {
		root := t.TempDir()
		writeWorkflow(t, root, "ci.yml", "on: "+c.on+"\njobs:\n  ci: {}\n")
		got, err := FeatureBranchWarnings(root, []string{"ci", "absent"})
		if err != nil {
			t.Fatal(err)
		}
		if c.want == "" && len(got) != 0 {
			t.Errorf("%s: %q", c.on, got)
		}
		if c.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], "ci.yml: "+c.want+" leaves out")) {
			t.Errorf("%s: %q", c.on, got)
		}
	}
	// Another workflow reports the same name on every branch; a filtered job nobody requires is no problem.
	root := t.TempDir()
	writeWorkflow(t, root, "a.yml", "on: {pull_request: {branches: [main]}}\njobs:\n  ci: {}\n  extra: {}\n")
	writeWorkflow(t, root, "b.yml", "on: pull_request\njobs:\n  ci: {}\n")
	if got, err := FeatureBranchWarnings(root, []string{"ci"}); err != nil || len(got) != 0 {
		t.Error(got, err)
	}
	if got, err := FeatureBranchWarnings(t.TempDir(), []string{"ci"}); err != nil || len(got) != 0 {
		t.Error(got, err)
	}
}

// The factory reads the checks of the head commit, so a push to the sub-issue's branch counts.
func TestFeatureBranchWarningsPush(t *testing.T) {
	const never, may = "never reports", "may not report"
	for _, c := range []struct{ push, job, want string }{
		{"", "{}", ""},
		{"{branches: ['**']}", "{}", ""},
		{"{branches: ['kfactory/**'], tags: ['v*']}", "{}", ""},
		{"{branches-ignore: [main]}", "{}", ""},
		{"{branches: [main]}", "{}", never},
		{"{branches: ['*']}", "{}", never},
		{"{branches-ignore: ['kfactory/**']}", "{}", never},
		{"{tags: ['v*']}", "{}", never},
		{"{tags-ignore: ['v*']}", "{}", never},
		{"{branches: [main], paths: ['src/**']}", "{}", never},
		{"{paths: ['src/**']}", "{}", may},
		{"{paths-ignore: ['docs/**']}", "{}", may},
		{"{branches: ['kfactory/issue-[0-9]']}", "{}", may},
		{"", "{if: github.ref == 'refs/heads/main'}", may},
		{"", "{strategy: {matrix: {go: [1]}}}", may},
		{"", "{name: other}", never},
	} {
		same, separate := t.TempDir(), t.TempDir()
		const filtered = "pull_request: {branches: [main]}"
		if c.job != "{name: other}" { // in one workflow the job has one name
			writeWorkflow(t, same, "ci.yml", "on: {"+filtered+", push: "+c.push+"}\njobs:\n  ci: "+c.job+"\n")
		}
		writeWorkflow(t, separate, "ci.yml", "on: {"+filtered+"}\njobs:\n  ci: {}\n")
		writeWorkflow(t, separate, "push.yml", "on: {push: "+c.push+"}\njobs:\n  ci: "+c.job+"\n")
		for _, root := range []string{same, separate} {
			got, err := FeatureBranchWarnings(root, []string{"ci"})
			if err != nil {
				t.Fatal(err)
			}
			if root == same && c.job == "{name: other}" {
				continue
			}
			if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
				t.Errorf("push: %s, job %s: %q, want %q", c.push, c.job, got, c.want)
			}
		}
		// a push-only job stays out of the inventory of pull request jobs
		if r, err := InspectCI(separate); err != nil || len(r.Jobs) != 1 {
			t.Error(r, err)
		}
	}

	root := t.TempDir()
	writeWorkflow(t, root, "ci.yml", "on: {pull_request: {branches: [main]}}\njobs:\n  ci: {}\n")
	writeWorkflow(t, root, "list.yml", "on: [push]\njobs:\n  ci: {}\n")
	if got, err := FeatureBranchWarnings(root, []string{"ci"}); err != nil || len(got) != 0 {
		t.Error(got, err)
	}
	writeWorkflow(t, root, "list.yml", "on: [push\n") // cannot be read, so it is not known
	if got, err := FeatureBranchWarnings(root, []string{"ci"}); err != nil || len(got) != 1 || !strings.Contains(got[0], may) {
		t.Error(got, err)
	}
}

func TestHintsIssueSpecAndFeatures(t *testing.T) {
	root := scratch(t)
	writeWorkflow(t, root, "ci.yml", "on: {pull_request: {branches: [main]}}\njobs:\n  ci: {}\n  security-scan: {}\n")
	const specHint, branchHint = "does not mention issue_spec", "leaves out feature branches"
	if err := os.RemoveAll(kf(root, "issue-spec.md")); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := run("--hints", root); strings.Contains(out, specHint) || strings.Contains(out, branchHint) || strings.Contains(out, "features:") {
		t.Errorf("hints without an issue spec or features:\n%s", out)
	}
	gate, err := os.ReadFile(kf(root, "roles/spec-gate.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	silent := strings.NewReplacer("issue_spec", "it", "issue-spec.md", "it").Replace(string(gate))
	if err := os.WriteFile(kf(root, "roles/spec-gate.yaml"), []byte(silent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kf(root, "issue-spec.md"), []byte("# Say why\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appendTo(t, kf(root, "factory.yaml"), "\nfeatures: {parallel: 2}\n")
	_, out, _ := run("--hints", root)
	for _, want := range []string{specHint, "  issues:   .kfactory/issue-spec.md\n", "  features: parallel=2\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Count(out, branchHint) != 2 {
		t.Errorf("one line for each required check:\n%s", out)
	}
	appendTo(t, kf(root, "roles/spec-gate.yaml"), "\n  Apply issue_spec.\n")
	if _, out, _ = run("--hints", root); strings.Contains(out, specHint) {
		t.Errorf("the prompt mentions it:\n%s", out)
	}
	factory, err := os.ReadFile(kf(root, "factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kf(root, "factory.yaml"), []byte(strings.Replace(string(factory), "  - gate: spec-gate\n", "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, out, _ = run("--hints", root); !strings.Contains(out, "has no gate stage") {
		t.Errorf("no gate:\n%s", out)
	}
}
