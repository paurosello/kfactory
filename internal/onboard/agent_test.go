package onboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

func putFile(t *testing.T, root, name, content string) {
	t.Helper()
	full := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// putStarter writes the starter definition into root, as kfactory init does before any edit.
func putStarter(t *testing.T, root string) {
	t.Helper()
	files, err := definition.StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	for rel, text := range files {
		putFile(t, root, rel, text)
	}
}

func agentQuery(t *testing.T, code int, root string, args ...string) report {
	t.Helper()
	raw := invoke(t, code, "onboard", append(append([]string{"--json"}, args...), root)...)
	var r report
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return r
}

func TestAgentEvidence(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, ".github/workflows/test.yml", `on: [push, pull_request]
jobs:
  test: {name: Unit}
  lint: {if: always()}
  build: {strategy: {matrix: {os: [linux]}}}
  again: {needs: test}
  shared: {uses: example/reusable}
  dynamic: {name: "${{ matrix.job }}"}
  duplicate: {name: Repeat}
  other: {name: Repeat}
  long: {name: Very long job names that are invalid for use in checks required}
`)
	putFile(t, root, ".github/workflows/docs.yml", "on:\n  pull_request:\n    paths-ignore: ['docs/**']\njobs:\n  Docs: {}\n")
	putFile(t, root, ".github/workflows/target.yml", "on: pull_request_target\njobs:\n  label: {}\n")
	putFile(t, root, ".github/workflows/broken.yml", "jobs: [")
	putFile(t, root, "pkg/sub/Cargo.toml", "")
	putFile(t, root, "tests/example.rs", "")
	putFile(t, root, "test/fixtures/helper.js", "")
	t.Setenv("PATH", root)
	r := agentQuery(t, 0, root)
	if !r.Valid || r.Source != "proposal" || !slices.Equal(r.Candidates, []string{"Unit"}) || len(r.Workflow.Warnings) != 1 || len(r.Workflow.Jobs) != 11 ||
		!slices.Contains(r.Warnings, "No .kfactory/factory.yaml: the repository has no definition yet. Review the proposal, then create the definition with kfactory init.") ||
		!strings.Contains(r.Proposal, `required: ["Unit"]`) {
		t.Fatalf("%+v", r)
	}
	if r.Inventory["manifests"].Count != 1 || r.Inventory["testDirectories"].Count != 1 || r.Inventory["fixtures"].Count != 1 {
		t.Fatal(r.Inventory)
	}
	if _, err := os.Stat(filepath.Join(root, ".kfactory")); !os.IsNotExist(err) {
		t.Fatal("unexpected write")
	}
	invoke(t, 0, "init", root)
	b, err := os.ReadFile(filepath.Join(root, factoryPath))
	if err != nil || string(b) != r.Proposal {
		t.Fatal(string(b), err)
	}
}

func TestAgentChecks(t *testing.T) {
	root := t.TempDir()
	putStarter(t, root)
	putFile(t, root, "app.js", "")
	putFile(t, root, "tests/a.js", "")
	putFile(t, root, "tests/fixtures/example.txt", "")
	r := agentQuery(t, 0, root, "--expect", "low:false:app.js,tests/a.js", "--expect", "?sensitive:true:.kfactory/future.yml", "--expect", "low:false:app.js")
	if strings.Contains(strings.Join(r.Warnings, " "), "tests/fixtures/example.txt") {
		t.Fatal(r.Warnings)
	}
	if r.Coverage["sensitive"] != 0 || r.Coverage["normal"] != 0 || r.Coverage["low"] != 2 || r.Passed != 3 || r.Source != "repository" || r.Proposal != "" || r.Effective["roles"] != nil {
		t.Fatalf("%+v", r)
	}
	r = agentQuery(t, 1, root, "--expect", "low:false:missing.md", "--expect", "normal:true:app.js", "--expect", "normal:false:app.js")
	if len(r.Exceptions) != 3 || len(r.Exceptions[0].Missing) != 1 || len(r.Exceptions[1].Actual.Reasons) == 0 {
		t.Fatal(r)
	}
	r = agentQuery(t, 0, root, "--expect", "sensitive:true:app.js,.kfactory/factory.yaml")
	if !strings.Contains(strings.Join(r.Warnings, " "), "app.js alone") {
		t.Fatal(r)
	}
	putFile(t, root, factoryPath, "broken: [")
	if r := agentQuery(t, 1, root); r.Valid || len(r.Errors) == 0 {
		t.Fatal(r)
	}
}

func TestAgentModeBoundaries(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	for _, args := range [][]string{{"--json", "--apply"}, {"--json", "--cluster"}, {"--json", "--local", "--github"}, {"--github"}, {"--find", "x"}, {"--json", "--include", "**"}, {"--json", "--include", "**", "--find", "x", "--expect", "low:false:a"}} {
		invoke(t, 2, "onboard", append(args, root)...)
	}
	for _, raw := range []string{"unknown:false:a", "low:perhaps:b", "low:false:../x", "low:false:"} {
		invoke(t, 1, "onboard", "--json", "--expect", raw, root)
	}
}

func TestAgentSample(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, ".github/workflows/check.yml", "on: pull_request\njobs:\n  Unit: {}\n")
	putFile(t, root, "gh", `#!/bin/sh
[ "$1 $2" = "pr list" ] || exit 2
echo '[{"number":1,"changedFiles":1,"files":[{"path":"file.py"}],"statusCheckRollup":[{"name":"Unit"},{"context":"other"}]},{"number":2},{"number":3},{"number":4,"changedFiles":1,"files":[{"path":"readme.md"}]}]'
`)
	if err := os.Chmod(filepath.Join(root, "gh"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	if len(agentQuery(t, 0, root).Observed) > 0 {
		t.Fatal("unexpected remote access")
	}
	r := agentQuery(t, 0, root, "--github")
	if len(r.Observed) != 4 || !r.Observed[3].DocsOnly || !slices.Equal(r.Observed[0].Checks, []string{"Unit"}) || r.Observed[0].Other != 1 || len(r.Warnings) != 4 {
		t.Fatal(r)
	}
}

func TestFindTrackedSource(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "code/file.go", strings.Repeat("match\n", 22))
	putFile(t, root, "code/extra.go", "not tracked")
	if err := os.Symlink("file.go", filepath.Join(root, "code/a.go")); err != nil {
		t.Fatal(err)
	}
	trackProject(t, root, "code/file.go", "code/a.go")
	s := invoke(t, 0, "onboard", "--json", "--find", "match|not tracked", "--include", "code/*.go", root)
	if strings.Count(s, "file.go") != 20 || !strings.Contains(s, `"truncated":true`) || !strings.Contains(s, `"skipped":1`) || strings.Contains(s, "extra.go") {
		t.Fatal(s)
	}
}

func TestResponseSchemas(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "src/view.py", "def show():\n if is_admin(): return private\n")
	putFile(t, root, "src/login.ts", "verifyToken(secretValue)")
	trackProject(t, root, ".")
	check := func(name string, args ...string) report {
		t.Helper()
		raw := invoke(t, 0, "onboard", append(append([]string{"--json"}, args...), root)...)
		schema, err := Schema(name)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		var data any
		if err = json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
		if err = resolved.Validate(data); err != nil {
			t.Fatal(err)
		}
		var r report
		if name == "onboard" {
			if strings.Contains(raw, "secretValue") {
				t.Fatal("source leaked")
			}
			if err = json.Unmarshal([]byte(raw), &r); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	check("find", "--include", "src/**", "--find", "absent")
	check("find", "--include", "src/**", "--find", "show")
	r := check("onboard")
	if slices.Contains(r.Completed, "project hints") {
		t.Fatalf("%+v", r.Completed)
	}
	putStarter(t, root)
	putFile(t, root, ".kfactory/policy.yaml", "sensitive_paths: [src/login.ts]\n")
	r = check("onboard", "--expect", "sensitive:true:src/login.ts")
	if !slices.Contains(r.Completed, "scenario evaluation") || !slices.Contains(r.Completed, "project hints") {
		t.Fatalf("%+v", r.Completed)
	}
}

// trackProject makes root a git work tree and adds paths to the index.
func trackProject(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, append([]string{"add"}, paths...)} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
}
