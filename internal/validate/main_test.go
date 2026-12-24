package validate

// The validator's exit codes and messages. The --hints tests compare the output for the demo
// repository's definition with a recorded expectation, and check a few hints in a scratch folder.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const demoRepo = "../testdata/demo-repo"

func run(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Main(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// scratch copies the demo repository's .kfactory/ into a new folder.
func scratch(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(demoRepo, ".kfactory")
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(root, ".kfactory", rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func kf(root, rel string) string { return filepath.Join(root, ".kfactory", filepath.FromSlash(rel)) }

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestDemoRepositoryIsValid(t *testing.T) {
	code, out, errOut := run(demoRepo)
	if code != 0 || errOut != "" {
		t.Fatalf("%d %q", code, errOut)
	}
	if out != "valid: .kfactory/ (factory.yaml, policy.yaml, roles: acceptance-tester, author, router, security, spec-gate)\n" {
		t.Fatalf("%q", out)
	}
}

func TestRootDefaultsToCurrentFolder(t *testing.T) {
	t.Chdir(scratch(t))
	if code, _, errOut := run(); code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
}

// TestNoDefinitionIsAnError: a repository without factory.yaml has no definition, with or
// without --hints, and an empty .kfactory/ is no different.
func TestNoDefinitionIsAnError(t *testing.T) {
	root := scratch(t)
	if err := os.Remove(kf(root, "factory.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{root}, {"--hints", root}, {t.TempDir()}} {
		code, out, errOut := run(args...)
		if code != 1 || out != "" || errOut != ".kfactory/factory.yaml: missing; run kfactory init to create the definition\n" {
			t.Fatalf("%q: %d %q %q", args, code, out, errOut)
		}
	}
}

func TestUnknownKeyInFactory(t *testing.T) {
	root := scratch(t)
	appendTo(t, kf(root, "factory.yaml"), "\nlabel: {}\n")
	code, out, errOut := run(root)
	if code != 1 || out != "" || errOut != ".kfactory/factory.yaml: unknown key(s) at the top level: label\n" {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

func TestMissingRoleFile(t *testing.T) {
	root := scratch(t)
	if err := os.Remove(kf(root, "roles/security.yaml")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(root)
	if code != 1 || !strings.HasPrefix(errOut, ".kfactory/roles/security.yaml: missing") {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestRoleOfTheWrongKind(t *testing.T) {
	root := scratch(t)
	b, _ := os.ReadFile(kf(root, "roles/author.yaml"))
	if err := os.WriteFile(kf(root, "roles/acceptance-tester.yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(root)
	if code != 1 || !strings.HasPrefix(errOut, ".kfactory/roles/acceptance-tester.yaml: kind is author") {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestInvalidPolicy(t *testing.T) {
	root := scratch(t)
	appendTo(t, kf(root, "policy.yaml"), "\nnoSuchKey: 1\n")
	code, _, errOut := run(root)
	if code != 1 || !strings.HasPrefix(errOut, ".kfactory/policy.yaml: ") {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestInvalidYAML(t *testing.T) {
	root := scratch(t)
	appendTo(t, kf(root, "factory.yaml"), "\n  : [\n")
	code, _, errOut := run(root)
	if code != 1 || !strings.HasPrefix(errOut, ".kfactory/factory.yaml: not valid YAML") || strings.Count(errOut, "\n") != 1 {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestFileThatIsNotUTF8(t *testing.T) {
	root := scratch(t)
	if err := os.WriteFile(kf(root, "roles/author.yaml"), []byte("kind: author\nprompt: \xff\xfe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(root)
	if code != 1 || errOut != ".kfactory/roles/author.yaml: not UTF-8 text\n" {
		t.Fatalf("%d %q", code, errOut)
	}
}

func TestUsageErrors(t *testing.T) {
	root := scratch(t)
	if code, _, _ := run(root, "extra"); code != 2 {
		t.Errorf("two roots: %d", code)
	}
	if code, _, _ := run(filepath.Join(root, "absent")); code != 2 {
		t.Errorf("absent root: %d", code)
	}
}

func TestHelpPrintsUsage(t *testing.T) {
	for _, flag := range []string{"-h", "--help"} {
		code, out, errOut := run(flag)
		if code != 0 || out != "usage: kfactory validate [--hints] [root]\n" || errOut != "" {
			t.Errorf("%s: %d %q %q", flag, code, out, errOut)
		}
	}
}

// TestBadGlob: a pattern that kfactory plan and the controller cannot use is not valid.
func TestBadGlob(t *testing.T) {
	root := scratch(t)
	if err := os.WriteFile(kf(root, "policy.yaml"), []byte("sensitive_paths: [\"src/[z-a]*\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(root)
	if code != 1 || errOut != ".kfactory/policy.yaml: pattern \"src/[z-a]*\" is not a valid glob\n" {
		t.Errorf("%d %q", code, errOut)
	}
}

// TestValidLineNamesOnlyFilesThatExist: without policy.yaml the line does not name it.
func TestValidLineNamesOnlyFilesThatExist(t *testing.T) {
	root := scratch(t)
	if err := os.Remove(filepath.Join(root, ".kfactory", "policy.yaml")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(root)
	if code != 0 || out != "valid: .kfactory/ (factory.yaml, roles: acceptance-tester, author, router, security, spec-gate)\n" {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

// TestCRLFIsNormalised: a file with Windows line ends loads to the same definition.
func TestCRLFIsNormalised(t *testing.T) {
	root := scratch(t)
	b, _ := os.ReadFile(kf(root, "roles/author.yaml"))
	crlf := strings.ReplaceAll(string(b), "\n", "\r\n")
	if err := os.WriteFile(kf(root, "roles/author.yaml"), []byte(crlf), 0o644); err != nil {
		t.Fatal(err)
	}
	text, _, err := reader(root)(".kfactory/roles/author.yaml")
	if err != nil || text != string(b) {
		t.Fatalf("%v", err)
	}
}

// TestHintsRepository compares --hints on a small repository (the demo repository's .kfactory/
// with a workflow, a CODEOWNERS file and a few files, in a folder that is not a git work tree)
// with the expected lines.
func TestHintsRepository(t *testing.T) {
	root := scratch(t)
	files := map[string]string{
		".github/workflows/ci.yaml": "on:\n  pull_request:\njobs:\n  tests: {name: tests}\n  ci: {name: ci}\n  security-scan: {}\n",
		"CODEOWNERS":                "* @OWNER\n/.kfactory/ @OWNER\n",
	}
	for _, f := range []string{"Dockerfile", ".dockerignore", "app/auth/login.py", "requirements.txt", "deploy/values.yaml",
		"tests/test_x.py", "docs/a.md"} {
		files[f] = "x\n"
	}
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := run("--hints", root)
	want := `valid: .kfactory/ (factory.yaml, policy.yaml, roles: acceptance-tester, author, router, security, spec-gate)
  stages:   gate=spec-gate author=author route=router review=[acceptance-tester, security]
  checks:   required=[ci, security-scan]
  limits:   rounds=3 checksTimeoutSeconds=1800 replyWaitSeconds=60
  labels:   kfactory, kfactory:needs-info, kfactory:ready, kfactory:needs-human
  contexts: kfactory/decision, kfactory/route, kfactory/acceptance-tester, kfactory/security
hint: protected_paths: "deploy/templates/rbac*.yaml" matches no file in the repository today
hint: CODEOWNERS still holds the placeholder @OWNER
`
	if code != 0 || errOut != "" || out != want {
		t.Fatalf("%d %q\n%s", code, errOut, out)
	}
}

// startApproval depends on CODEOWNERS, which the loader does not read.
func TestHintsStartApproval(t *testing.T) {
	root := scratch(t)
	appendTo(t, kf(root, "factory.yaml"), "\nstartApproval: codeowners\n")
	for _, tc := range []struct{ owners, want string }{
		{"", "there is no CODEOWNERS file, so no issue starts"},
		{"* olga@example.com\n", "names no user, so no issue starts"},
		{"* @olga @example-org/core\n", "names a team (@example-org/core)"},
	} {
		if tc.owners != "" {
			if err := os.WriteFile(filepath.Join(root, "CODEOWNERS"), []byte(tc.owners), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		code, out, _ := run("--hints", root)
		if code != 0 || !strings.Contains(out, tc.want) || !strings.Contains(out, "start:    approved by codeowners") {
			t.Errorf("%q: %d\n%s", tc.owners, code, out)
		}
		if strings.Contains(out, "is not in protected_paths") { // the fixture protects CODEOWNERS
			t.Errorf("%q: a protected CODEOWNERS is reported\n%s", tc.owners, out)
		}
	}
}

// TestHintsScratchFolder: hints in a folder that is not a git work tree, with no workflows and
// no CODEOWNERS; hints never change the exit code.
func TestHintsScratchFolder(t *testing.T) {
	root := scratch(t)
	code, out, _ := run(root, "--hints")
	if code != 0 {
		t.Fatalf("%d", code)
	}
	for _, h := range []string{
		"hint: no .github/workflows/ here: checks.required (ci, security-scan) must be reported by something else",
		"hint: no CODEOWNERS file: nothing but the policy makes a person review the protected paths",
		"hint: sensitive_paths: \"app/auth/**\" matches no file in the repository today",
	} {
		if !strings.Contains(out, h) {
			t.Errorf("no %q in\n%s", h, out)
		}
	}
	// a workflow with a bare "on" key
	wf := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wf, "ci.yml"), []byte("on: [pull_request]\njobs:\n  ci: {}\n  scan: {name: security-scan}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ = run(root, "--hints")
	if strings.Contains(out, "checks.required names") || strings.Contains(out, "no .github/workflows/") {
		t.Errorf("job names not found:\n%s", out)
	}
}

// TestHintsTestPaths: a Go repository without a router that lists its tests beside the code in
// low.test_paths gets no hint about missing tests.
func TestHintsTestPaths(t *testing.T) {
	root := scratch(t)
	factory, err := os.ReadFile(kf(root, "factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	noRouter := strings.Replace(string(factory), "  - route: router\n", "", 1)
	if noRouter == string(factory) {
		t.Fatal("the demo factory.yaml has no router stage")
	}
	if err := os.WriteFile(kf(root, "factory.yaml"), []byte(noRouter), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := "low: {test_paths: [\"**/*_test.go\", \"tests/**\"]}\n"
	if err := os.WriteFile(kf(root, "policy.yaml"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := run(root, "--hints")
	if !strings.Contains(out, "hint: low.bugfix_needs_test is true but no file matches low.test_paths (\"**/*_test.go\", \"tests/**\")") {
		t.Errorf("no test hint in\n%s", out)
	}
	if err := os.MkdirAll(filepath.Join(root, "internal", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "x", "x_test.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, out, _ = run(root, "--hints"); strings.Contains(out, "low.test_paths") {
		t.Errorf("test hint with a test present:\n%s", out)
	}
}

// Explicit manifest rules may cover any ecosystem.
func TestHintsManifests(t *testing.T) {
	root := scratch(t)
	p := kf(root, "policy.yaml")
	text, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text = []byte(strings.Replace(string(text), "  - requirements.txt\n",
		"  - requirements.txt\n  - go.mod\n  - go.sum\n  - svc/go.mod\n  - package.json\n", 1))
	if err := os.WriteFile(p, text, 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := run("--hints", root)
	if strings.Contains(out, "hint: dependency_manifests: \"package.json\" is not") ||
		!strings.Contains(out, "hint: dependency_manifests: \"svc/go.mod\" is listed without \"svc/go.sum\"") ||
		strings.Contains(out, "\"go.mod\" is listed without") ||
		strings.Contains(out, "\"go.mod\" is not") || strings.Contains(out, "\"go.sum\" is not") ||
		strings.Contains(out, "\"requirements.txt\" is not") {
		t.Errorf("manifest hints:\n%s", out)
	}
}
