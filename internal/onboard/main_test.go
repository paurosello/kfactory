package onboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

func invoke(t *testing.T, code int, cmd string, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if got := Main(cmd, args, &out, &stderr); got != code {
		t.Fatalf("%s %q returned %d: %s %s", cmd, args, got, out.String(), stderr.String())
	}
	return out.String()
}
func TestLocal(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.yml"), []byte("on: pull_request\njobs:\n  test: {name: Unit}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if s := invoke(t, 0, "init", root); !strings.Contains(s, "Unit") {
		t.Fatal(s)
	}
	invoke(t, 1, "init", root)
	if s := invoke(t, 0, "doctor", "--json", root); !json.Valid([]byte(s)) {
		t.Fatal(s)
	}
	if s := invoke(t, 0, "plan", "--files", ".kfactory/factory.yaml", root); !strings.Contains(s, "sensitive") || !strings.Contains(s, "Unit") {
		t.Fatal(s)
	}
	invoke(t, 1, "plan", "--files", "../outside", root)
	invoke(t, 1, "plan", "--files", "docs/test", "--issue", "1", root)
	files, err := parseDiff("20\t4\ta b\x001\t0\ta\tb\x00")
	if err != nil || len(files) != 2 || files[0].Additions != 20 || files[1].Path != "a\tb" {
		t.Fatal(files, err)
	}
	if _, err := parseDiff("-\t-\tfile\x00"); err == nil {
		t.Fatal("binary diff accepted")
	}
}

func TestRemote(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	script := `#!/bin/sh
[ -z "$GH_REPO" ] || [ "$GH_REPO" = "example/shop" ] || exit 1
case "$*" in
 "repo view "*) echo example/shop ;;
 api*labels*) echo kfactory
   if [ -f labels ]; then
     while IFS= read -r label; do echo "$label"; done < labels
   fi ;;
 api*branches*) echo true ;;
 api*default_branch*) echo main ;;
 "label create "*) echo "$*" >> calls; echo "$4" >> labels ;;
 "issue view 2 "*) echo '{"state":"OPEN","labels":[{"name":"kfactory"},{"name":"kfactory:needs-info"}]}' ;;
 "issue view "*) echo '{"state":"OPEN","labels":[{"name":"kfactory"}]}' ;;
 "pr list "*issue-2*) echo '[]' ;;
 "pr list "*) echo '[{"number":7,"headRefOid":"abc","statusCheckRollup":[{"name":"ci","conclusion":"SUCCESS"}]}]' ;;
 api*files*) echo '[[{"filename":"docs/test.md","status":"added","additions":1}]]' ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "gh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--repo", "example/shop", root}
	if s := invoke(t, 0, "onboard", args...); !strings.Contains(s, "GitHub example/shop") ||
		!strings.Contains(s, "missing labels: kfactory:ready") || !strings.Contains(s, "Default branch protected") ||
		!strings.Contains(s, "kfactory onboard --apply --repo example/shop") || !strings.Contains(s, "No .kfactory/factory.yaml") {
		t.Fatal(s)
	}
	// Without a definition, doctor and plan stop at the missing file and name kfactory init.
	var out, stderr bytes.Buffer
	if Main("plan", []string{"--issue", "2", "--repo", "example/shop", root}, &out, &stderr) != 1 ||
		stderr.String() != ".kfactory/factory.yaml: missing; run kfactory init to create the definition\n" {
		t.Fatal(out.String(), stderr.String())
	}
	if s := invoke(t, 1, "doctor", "--json", root); !strings.Contains(s, "run kfactory init") {
		t.Fatal(s)
	}
	if s := invoke(t, 0, "onboard", root); !strings.Contains(s, "GitHub example/shop") {
		t.Fatal(s)
	}
	invoke(t, 1, "doctor", append([]string{"--github"}, args...)...)
	if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected mutation")
	}
	invoke(t, 0, "onboard", append([]string{"--apply"}, args...)...)
	data, err := os.ReadFile(filepath.Join(root, "calls"))
	if err != nil || strings.Count(string(data), "label create") != 3 {
		t.Fatal(string(data), err)
	}
	if s := invoke(t, 0, "onboard", append([]string{"--apply"}, args...)...); !strings.Contains(s, "GitHub labels present") {
		t.Fatal(s)
	}
	if after, err := os.ReadFile(filepath.Join(root, "calls")); err != nil || !bytes.Equal(after, data) {
		t.Fatalf("rerun created labels: %s %v", after, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".kfactory")); !os.IsNotExist(err) {
		t.Fatal("onboard --apply wrote configuration")
	}
	invoke(t, 0, "init", root)
	if s := invoke(t, 0, "onboard", args...); !strings.Contains(s, "Using existing .kfactory/factory.yaml") {
		t.Fatal(s)
	}
	if s := invoke(t, 0, "plan", "--repo", "example/shop", "--issue", "2", root); !strings.Contains(s, "clarification") {
		t.Fatal(s)
	}
	if s := invoke(t, 0, "plan", "--repo", "example/shop", "--issue", "1", root); !strings.Contains(s, "PR #7") || !strings.Contains(s, "ci: SUCCESS") {
		t.Fatal(s)
	}
	// A skipped required check does not count as passed, unless another run of its name did.
	for rollup, want := range map[string][2]string{
		`{"name":"ci","conclusion":"SKIPPED"}`:                                      {"required check ci was skipped", "ci was skipped on PR #7"},
		`{"name":"ci","conclusion":"SUCCESS"},{"name":"ci","conclusion":"SKIPPED"}`: {"check whether security-scan started", "Observed ci"},
	} {
		skipped := strings.Replace(script, `{"name":"ci","conclusion":"SUCCESS"}`, `{"context":"kfactory/route","state":"SUCCESS"},`+rollup, 1)
		if err := os.WriteFile(filepath.Join(root, "gh"), []byte(skipped), 0755); err != nil {
			t.Fatal(err)
		}
		if s := invoke(t, 0, "plan", "--repo", "example/shop", "--issue", "1", root); !strings.Contains(s, want[0]) {
			t.Fatal(s)
		}
		if s := invoke(t, 0, "doctor", "--github", "--repo", "example/shop", root); !strings.Contains(s, want[1]) {
			t.Fatal(s)
		}
	}
}

// TestInitWritesStarter: init writes every starter file; only checks.required in factory.yaml
// changes, and only when the PR jobs are unambiguous. The result validates.
func TestInitWritesStarter(t *testing.T) {
	starter, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, jobs := range [][]string{nil, {"Unit", "Lint"}} {
		root := t.TempDir()
		if jobs != nil {
			putFile(t, root, ".github/workflows/ci.yml", "on: pull_request\njobs:\n  a: {name: Unit}\n  b: {name: Lint}\n")
		}
		out := invoke(t, 0, "init", root)
		if !strings.Contains(out, "The repository now owns these files") || strings.Contains(out, "profile") {
			t.Fatal(out)
		}
		for rel, text := range starter {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				t.Fatal(err)
			}
			want := text
			if rel == factoryPath && jobs != nil {
				want = strings.Replace(text, "  required: [ci, security-scan]\n", "  required: [\"Lint\",\"Unit\"]\n", 1)
				if want == text {
					t.Fatal("the starter's checks.required line changed; update this test")
				}
			}
			if string(data) != want {
				t.Errorf("%s:\n%s", rel, data)
			}
			if !strings.Contains(out, "Created "+filepath.Join(root, filepath.FromSlash(rel))+"\n") {
				t.Errorf("%s not listed in\n%s", rel, out)
			}
		}
		invoke(t, 1, "init", root)
		if s := invoke(t, 0, "plan", "--files", "docs/a.md", root); !strings.Contains(s, "Rule floor") {
			t.Fatal(s)
		}
	}
	invoke(t, 2, "init", "--profile", "standard", t.TempDir())
}

func TestOnboardLocal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	for _, cmd := range []string{"gh", "kubectl"} {
		if err := os.WriteFile(filepath.Join(root, cmd), []byte("#!/bin/sh\necho invoked >> remote-calls\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/shop\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.yml"), []byte("on: pull_request\njobs:\n  test: {name: Unit}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	preview := invoke(t, 0, "onboard", "--local", root)
	for _, want := range []string{"go.mod (Go", "Pull request jobs: Unit", "No .kfactory/factory.yaml", "Proposed .kfactory/factory.yaml",
		"kfactory init also writes .kfactory/issue-spec.md, .kfactory/policy.yaml, .kfactory/roles/acceptance-tester.yaml", "Readiness", "Next steps",
		"GitHub skipped", "write it with kfactory init", "kfactory validate --hints", "The acceptance tester is enabled"} {
		if !strings.Contains(preview, want) {
			t.Errorf("missing %q in %s", want, preview)
		}
	}
	invoke(t, 2, "onboard", "--local", "--apply", root)
	invoke(t, 2, "onboard", "--local", "--cluster", root)
	invoke(t, 2, "onboard", "--local", "--profile", "standard", root)
	invoke(t, 2, "onboard", "--json", "--instructions", "author", root)
	for _, path := range []string{".kfactory", "remote-calls"} {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatalf("unexpected %s after local preview: %v", path, err)
		}
	}
	invoke(t, 0, "init", root)
	data, err := os.ReadFile(filepath.Join(root, ".kfactory", "factory.yaml"))
	if err != nil || !strings.Contains(preview, string(data)) {
		t.Fatalf("preview and init disagree: %s %v\n%s", data, err, preview)
	}
	if s := invoke(t, 0, "onboard", "--local", root); !strings.Contains(s, "Using existing .kfactory/factory.yaml") ||
		strings.Contains(s, "Proposed") || !strings.Contains(s, "Required checks: Unit") {
		t.Fatal(s)
	}
}

func TestPlanIndependentScenarios(t *testing.T) {
	root := t.TempDir()
	invoke(t, 1, "plan", "--files", "docs/change.md", root)
	putStarter(t, root)
	groups := []string{"docs/change.md", ".kfactory/factory.yaml,docs/change.md", "docs/change.md"}
	args := []string{}
	for _, g := range groups {
		args = append(args, "--files", g)
	}
	batch := invoke(t, 0, "plan", append(args, root)...)
	lines := strings.Split(strings.TrimSpace(batch), "\n")
	if len(lines) != 1+len(groups) {
		t.Fatal(batch)
	}
	for i, g := range groups {
		single := invoke(t, 0, "plan", "--files", g, root)
		var floor, reasons string
		for _, line := range strings.Split(single, "\n") {
			if v, ok := strings.CutPrefix(line, "Rule floor: "); ok {
				floor = v
			}
			if v, ok := strings.CutPrefix(line, "Reasons: "); ok {
				reasons = v
			}
		}
		want := fmt.Sprintf("%d. %s | %s | %s", i+1, g, floor, reasons)
		if lines[i+1] != want {
			t.Fatalf("%s, want %s", lines[i+1], want)
		}
	}
	for _, bad := range [][]string{{"--files", "../outside"}, {"--files", ""}, {"--diff", "HEAD"}, {"--issue", "1"}} {
		if out := invoke(t, 1, "plan", "--files", "docs/a.md", bad[0], bad[1], root); out != "" {
			t.Fatalf("partial results: %s", out)
		}
	}
}

func TestScaffoldJobLimit(t *testing.T) {
	for _, n := range []int{definition.MaxRequiredChecks, definition.MaxRequiredChecks + 1} {
		root := t.TempDir()
		dir := filepath.Join(root, ".github", "workflows")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		var workflow strings.Builder
		workflow.WriteString("on: pull_request\njobs:\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&workflow, "  job%d: {name: Job%d}\n", i, i)
		}
		if err := os.WriteFile(filepath.Join(dir, "ci.yml"), []byte(workflow.String()), 0644); err != nil {
			t.Fatal(err)
		}
		preview := invoke(t, 0, "onboard", "--local", root)
		created := invoke(t, 0, "init", root)
		data, err := os.ReadFile(filepath.Join(root, factoryPath))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(preview, string(data)) {
			t.Fatalf("proposal mismatch: %s", preview)
		}
		overflow := n > definition.MaxRequiredChecks
		for _, out := range []string{preview, created} {
			if strings.Contains(out, "Keeping the starter's checks.required") != overflow {
				t.Fatal(out)
			}
		}
		if strings.Contains(string(data), "required: [ci, security-scan]") != overflow {
			t.Fatal(string(data))
		}
		if !overflow && strings.Count(string(data), "Job") != n {
			t.Fatal(string(data))
		}
	}
}

func TestInitAgents(t *testing.T) {
	root := t.TempDir()
	invoke(t, 2, "init", "--agents-md=maybe", root)
	invoke(t, 0, "init", root)
	if _, err := os.Stat(filepath.Join(root, agentsFile)); !os.IsNotExist(err) {
		t.Fatal("init unexpectedly touched AGENTS.md")
	}
	linked := "Read " + definition.IssueSpecPath
	for old, want := range map[string]string{"": issueSpecLine + "\n", "Existing": "Existing\n\n" + issueSpecLine + "\n", linked: linked} {
		root := t.TempDir()
		if old != "" {
			putFile(t, root, agentsFile, old)
		}
		invoke(t, 0, "init", "--agents-md=yes", root)
		if b, err := os.ReadFile(filepath.Join(root, agentsFile)); err != nil || string(b) != want {
			t.Fatal(string(b), err)
		}
	}
}
