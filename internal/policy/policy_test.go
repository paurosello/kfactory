package policy_test

// The path matcher, the policy loader, the classification and route rules, and the security
// patch check. The golden tests at the end check Classify, AcceptRoute and MatchPath against
// recorded answers (internal/testdata/golden).

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/policy"
)

func load(t *testing.T, text string) *policy.Policy {
	t.Helper()
	p, err := policy.Load(text, definition.ParseYAML)
	if err != nil {
		t.Fatalf("load %q: %v", text, err)
	}
	return p
}

const example = `protected_paths: [".github/**", Dockerfile, Makefile, "deploy/templates/rbac*.yaml", ".kfactory/**", CODEOWNERS]
sensitive_paths: ["app/auth/**"]
dependency_manifests: [requirements.txt]
preview_paths: ["deploy/**"]
low:
  max_files: 5
  max_lines: 80
  paths: ["docs/**", "**/*.md", "tests/**"]
  bugfix_needs_test: true
  test_paths: ["tests/**"]
`

func f(path string) policy.File {
	return policy.File{Path: path, Status: "modified", Additions: 1}
}

func fx(path, status string, add, rem int, prev string) policy.File {
	return policy.File{Path: path, Status: status, Additions: add, Deletions: rem, PreviousPath: prev}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"docs/**", "docs/a.md", true},
		{"docs/**", "docs/a/b.md", true},
		{"docs/**", "docs", false},
		{"docs/**", "src/docs/a.md", false},
		{"**/*.md", "README.md", true},
		{"**/*.md", "a/b/c.md", true},
		{"**/*.md", "a/b/c.mdx", false},
		{"**/*.md", "a/b.md/c.txt", false},
		{"deploy/templates/rbac*.yaml", "deploy/templates/rbac.yaml", true},
		{"deploy/templates/rbac*.yaml", "deploy/templates/rbac-role.yaml", true},
		{"deploy/templates/rbac*.yaml", "deploy/templates/rbac/x.yaml", false},
		{"deploy/templates/rbac*.yaml", "deploy/templates/sub/rbac.yaml", false},
		{"Dockerfile", "Dockerfile", true},
		{"Dockerfile", "app/Dockerfile", false},
		{"Dockerfile", "dockerfile", false},
		{".github/**", ".github/workflows/ci.yml", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**/b", "a/x/y/c", false},
		{"**", "anything/at/all", true},
		{"file?.txt", "file1.txt", true},
		{"file?.txt", "file/.txt", false},
		{"v[0-9].txt", "v3.txt", true},
		{"v[!0-9].txt", "v3.txt", false},
		{"a.b", "axb", false},
	}
	for _, c := range cases {
		if got := policy.MatchPath(c.pattern, c.path); got != c.want {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// TestGlobRegexDetails: a "[" inside a class is a plain character (RE2 would read "[:" as a POSIX
// class), a path is matched whole, and a class that does not compile matches nothing.
func TestGlobRegexDetails(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"[[:a]x", ":x", true},
		{"[[:a]x", "[x", true},
		{"docs", "docs\n", false},
		{"/docs/", "/docs", true},
		{"[]", "]", false},
		{"a[", "a[", true},
	}
	for _, c := range cases {
		if got := policy.MatchPath(c.pattern, c.path); got != c.want {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// TestClassifyRefusesBadGlob: a protected path that does not compile refuses the classification
// instead of protecting nothing.
func TestClassifyRefusesBadGlob(t *testing.T) {
	p := load(t, `protected_paths: ["x/[z-a]*"]`)
	if _, err := policy.Classify(p, []policy.File{f("x/b")}); err == nil || !strings.Contains(err.Error(), "x/[z-a]*") {
		t.Fatalf("%v", err)
	}
}

func TestLoadExample(t *testing.T) {
	p := load(t, example)
	if p.Low.MaxLines != 80 || !reflect.DeepEqual(p.SensitivePaths, []string{"app/auth/**"}) {
		t.Fatalf("%+v", p)
	}
}

func TestLoadDefaults(t *testing.T) {
	p := load(t, "{}")
	if !reflect.DeepEqual(*p, policy.Defaults()) {
		t.Fatalf("{} gives %+v", p)
	}
	for _, text := range []string{"", "# only a comment\n"} {
		if got := load(t, text); !reflect.DeepEqual(got, p) {
			t.Errorf("%q gives %+v", text, got)
		}
	}
	p = load(t, "low: {max_files: 2}")
	if p.Low.MaxFiles != 2 || p.Low.MaxLines != 80 || !p.Low.BugfixNeedsTest {
		t.Fatalf("%+v", p.Low)
	}
}

// TestLoadParserIsTheCallers: Load reads the text with the parser the caller passes (here JSON).
func TestLoadParserIsTheCallers(t *testing.T) {
	p, err := policy.Load(`{"low": {"max_files": 2}}`, definition.ParseJSON)
	if err != nil || p.Low.MaxFiles != 2 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestKfactoryAlwaysProtected(t *testing.T) {
	for _, text := range []string{"protected_paths: []", "protected_paths: [Dockerfile]", "{}"} {
		p := load(t, text)
		n := 0
		for _, x := range p.ProtectedPaths {
			if x == ".kfactory/**" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%q: %v", text, p.ProtectedPaths)
		}
		r, err := policy.Classify(p, []policy.File{f(".kfactory/roles/author.yaml")})
		if err != nil || r.Floor != "sensitive" {
			t.Errorf("%q: %+v %v", text, r, err)
		}
	}
	if got := load(t, "protected_paths: []").ProtectedPaths; !reflect.DeepEqual(got, []string{".kfactory/**"}) {
		t.Errorf("%v", got)
	}
	// loading its own result again changes nothing (the definition is validated twice)
	p := load(t, "protected_paths: [Dockerfile]")
	b, _ := json.Marshal(p)
	again, err := policy.Load(string(b), definition.ParseJSON)
	if err != nil || !reflect.DeepEqual(again, p) {
		t.Errorf("%+v %v", again, err)
	}
}

func TestLoadErrors(t *testing.T) {
	bad := []struct{ text, msg string }{
		{"a: [", "cannot be parsed"},
		{"[]", "must be a mapping"},
		{"just text", "must be a mapping"},
		{"1: x", "cannot be parsed: mapping key 1 is not a string"},
		{"true: x", "cannot be parsed: mapping key true is not a string"},
		{`{"protected_path": []}`, "unknown key"},
		{`{"protected_paths": "x"}`, "protected_paths"},
		{`{"protected_paths": [""]}`, "protected_paths"},
		{`{"low": []}`, "low must be a mapping"},
		{`{"low": {"max_file": 1}}`, "unknown key(s) in low"},
		{`{"low": {"max_files": true}}`, "low.max_files"},
		{`{"low": {"max_lines": -1}}`, "low.max_lines"},
		{`{"low": {"max_lines": 1.5}}`, "low.max_lines"},
		{`{"low": {"bugfix_needs_test": "yes"}}`, "bugfix_needs_test"},
		{`{"low": {"paths": [1]}}`, "low.paths"},
		{`{"low": {"test_paths": [1]}}`, "low.test_paths"},
		{`{"low": {"test_paths": "tests/**"}}`, "low.test_paths"},
	}
	for _, c := range bad {
		_, err := policy.Load(c.text, definition.ParseYAML)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%q: %v, want %q", c.text, err, c.msg)
		}
	}
}

func TestClassify(t *testing.T) {
	p := load(t, example)
	six := []policy.File{}
	for i := 0; i < 6; i++ {
		six = append(six, f(fmt.Sprintf("docs/%d.md", i)))
	}
	cases := []struct {
		name               string
		files              []policy.File
		floor              string
		preview, candidate bool
	}{
		{"docs only", []policy.File{fx("docs/guide.md", "modified", 10, 0, "")}, "low", false, false},
		{"readme", []policy.File{f("README.md")}, "low", false, false},
		{"tests only", []policy.File{fx("tests/test_x.py", "modified", 30, 0, "")}, "low", false, false},
		{"small fix with test", []policy.File{fx("app/x.py", "modified", 3, 2, ""), fx("tests/test_x.py", "modified", 10, 0, "")}, "low", false, false},
		{"small fix without test", []policy.File{fx("app/x.py", "modified", 3, 0, "")}, "normal", true, false},
		{"big docs", []policy.File{fx("docs/a.md", "modified", 81, 0, "")}, "normal", true, false},
		{"too many files", six, "normal", true, false},
		{"fix with test too big", []policy.File{fx("app/x.py", "modified", 60, 0, ""), fx("tests/t.py", "modified", 30, 0, "")}, "normal", true, false},
		{"protected Dockerfile", []policy.File{f("Dockerfile")}, "sensitive", true, false},
		{"protected workflow", []policy.File{f(".github/workflows/ci.yml")}, "sensitive", true, false},
		{"protected rbac", []policy.File{f("deploy/templates/rbac-role.yaml")}, "sensitive", true, false},
		{"protected policy", []policy.File{f(".kfactory/policy.yaml")}, "sensitive", true, false},
		{"sensitive auth", []policy.File{f("app/auth/login.py"), f("tests/t.py")}, "sensitive", true, false},
		{"rename out of auth", []policy.File{fx("app/login.py", "renamed", 1, 0, "app/auth/login.py")}, "sensitive", true, false},
		{"rename into protected", []policy.File{fx("Makefile", "renamed", 1, 0, "docs/make.md")}, "sensitive", true, false},
		{"manifest only", []policy.File{fx("requirements.txt", "modified", 1, 1, "")}, "security-patch", false, true},
		{"manifest and code", []policy.File{f("requirements.txt"), f("app/x.py")}, "sensitive", true, false},
		{"manifest and docs", []policy.File{f("requirements.txt"), f("docs/a.md")}, "sensitive", true, false},
		{"manifest added", []policy.File{fx("requirements.txt", "added", 1, 0, "")}, "sensitive", true, false},
		{"manifest removed", []policy.File{fx("requirements.txt", "removed", 1, 0, "")}, "sensitive", true, false},
		{"manifest renamed away", []policy.File{fx("reqs.txt", "renamed", 1, 0, "requirements.txt")}, "sensitive", true, false},
		{"nested requirements is not the manifest", []policy.File{f("app/requirements.txt")}, "normal", true, false},
		{"deploy values", []policy.File{f("deploy/values.yaml")}, "normal", true, false},
		{"deploy readme is low with preview", []policy.File{f("deploy/README.md")}, "low", true, false},
		{"empty diff", []policy.File{}, "normal", true, false},
	}
	for _, c := range cases {
		r, err := policy.Classify(p, c.files)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if r.Floor != c.floor || r.Preview != c.preview || r.SecurityPatchCandidate != c.candidate || len(r.Reasons) == 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

func anyContains(list []string, s string) bool {
	for _, x := range list {
		if strings.Contains(x, s) {
			return true
		}
	}
	return false
}

func TestClassifyReasons(t *testing.T) {
	p := load(t, example)
	r, _ := policy.Classify(p, []policy.File{f("deploy/templates/rbac.yaml")})
	if !anyContains(r.Reasons, "deploy/templates/rbac.yaml matches protected path deploy/templates/rbac*.yaml") {
		t.Errorf("%v", r.Reasons)
	}
	r, _ = policy.Classify(p, []policy.File{fx("docs/a.md", "modified", 50, 40, "")})
	if !anyContains(r.Reasons, "90 lines changed, more than low.max_lines 80") {
		t.Errorf("%v", r.Reasons)
	}
}

func TestClassifyLines(t *testing.T) {
	p := load(t, example)
	if r, _ := policy.Classify(p, []policy.File{fx("docs/a.md", "modified", 40, 40, "")}); r.Floor != "low" {
		t.Errorf("%+v", r)
	}
	if r, _ := policy.Classify(p, []policy.File{fx("docs/a.md", "modified", 40, 41, "")}); r.Floor != "normal" {
		t.Errorf("%+v", r)
	}
}

func TestClassifyBugfixNeedsTestOff(t *testing.T) {
	p := load(t, `{"low": {"bugfix_needs_test": false}}`)
	if r, _ := policy.Classify(p, []policy.File{fx("app/x.py", "modified", 3, 0, "")}); r.Floor != "low" {
		t.Errorf("%+v", r)
	}
}

// TestClassifyTestPaths: a Go repository keeps its tests beside the code, so it lists them in
// low.test_paths and a small bug fix with its test qualifies as low.
func TestClassifyTestPaths(t *testing.T) {
	p := load(t, `{"low": {"test_paths": ["**/*_test.go", "tests/**"]}}`)
	if !reflect.DeepEqual(p.Low.TestPaths, []string{"**/*_test.go", "tests/**"}) {
		t.Fatalf("%+v", p.Low)
	}
	fix := []policy.File{fx("internal/x/x.go", "modified", 3, 1, ""), fx("internal/x/x_test.go", "modified", 12, 0, "")}
	r, err := policy.Classify(p, fix)
	if err != nil || r.Floor != "low" || !anyContains(r.Reasons, "touches **/*_test.go") {
		t.Errorf("%+v %v", r, err)
	}
	r, _ = policy.Classify(p, fix[:1])
	if r.Floor != "normal" || !anyContains(r.Reasons, "touches no **/*_test.go, tests/**") {
		t.Errorf("%+v", r)
	}
	// With the default, a test beside the code does not count.
	if r, _ := policy.Classify(load(t, "{}"), fix); r.Floor != "normal" {
		t.Errorf("default: %+v", r)
	}
	// An empty list means no change outside low.paths is low while bugfix_needs_test is true.
	if r, _ := policy.Classify(load(t, `{"low": {"test_paths": []}}`), fix); r.Floor != "normal" {
		t.Errorf("empty: %+v", r)
	}
	bad := load(t, `{"low": {"test_paths": ["x/[z-a]*"]}}`)
	if _, err := policy.Classify(bad, fix); err == nil || !strings.Contains(err.Error(), "x/[z-a]*") {
		t.Errorf("bad glob: %v", err)
	}
}

func TestClassifyBadFiles(t *testing.T) {
	p := load(t, example)
	for _, files := range [][]policy.File{
		{{Path: "a"}},
		{fx("a", "copied", 1, 0, "")},
		{fx("a", "modified", -1, 0, "")},
		{fx("", "modified", 1, 0, "")},
	} {
		if _, err := policy.Classify(p, files); err == nil {
			t.Errorf("%+v: no error", files)
		}
	}
}

func floor(class string, preview bool, candidate bool) policy.Classification {
	return policy.Classification{Floor: class, Preview: preview, Reasons: []string{}, SecurityPatchCandidate: candidate}
}

func TestAcceptRoute(t *testing.T) {
	cases := []struct {
		floor       policy.Classification
		proposed    string
		preview     bool
		class       string
		wantPreview bool
		accepted    bool
	}{
		{floor("low", false, false), "low", false, "low", false, true},
		{floor("low", false, false), "low", true, "low", true, true},
		{floor("low", false, false), "normal", false, "normal", true, false},
		{floor("low", false, false), "normal", true, "normal", true, true},
		{floor("low", false, false), "sensitive", true, "sensitive", true, true},
		{floor("low", false, false), "security-patch", false, "low", false, false},
		{floor("low", true, false), "low", false, "low", true, false},
		{floor("low", true, false), "low", true, "low", true, true},
		{floor("normal", true, false), "low", false, "normal", true, false},
		{floor("normal", true, false), "low", true, "normal", true, false},
		{floor("normal", true, false), "normal", false, "normal", true, false},
		{floor("normal", true, false), "sensitive", true, "sensitive", true, true},
		{floor("sensitive", true, false), "normal", true, "sensitive", true, false},
		{floor("sensitive", true, false), "security-patch", true, "sensitive", true, false},
		{floor("security-patch", false, true), "security-patch", false, "security-patch", false, true},
		{floor("security-patch", false, true), "low", false, "security-patch", false, false},
		{floor("security-patch", false, true), "normal", true, "normal", true, true},
		{floor("security-patch", false, true), "sensitive", true, "sensitive", true, true},
		{floor("security-patch", false, false), "security-patch", false, "security-patch", false, false},
		{floor("normal", true, false), "urgent", true, "normal", true, false},
	}
	for _, c := range cases {
		r, err := policy.AcceptRoute(c.floor, c.proposed, c.preview)
		if err != nil {
			t.Fatal(err)
		}
		if r.Class != c.class || r.Preview != c.wantPreview || r.Accepted != c.accepted || r.Reason == "" ||
			policy.Rank[r.Class] < policy.Rank[c.floor.Floor] {
			t.Errorf("floor %s proposed %s preview %v: %+v", c.floor.Floor, c.proposed, c.preview, r)
		}
	}
}

func TestAcceptRouteBadFloor(t *testing.T) {
	if _, err := policy.AcceptRoute(policy.Classification{Floor: "none"}, "low", false); err == nil {
		t.Fatal("no error")
	}
}

// Golden answers
// ---------------------------------------------------------------------------------------------

func readGolden(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("../testdata/golden/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// TestGoldenGlobs checks every match_path answer of policy-globs.json.
func TestGoldenGlobs(t *testing.T) {
	var cases []struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
		Match   bool   `json:"match"`
	}
	readGolden(t, "policy-globs.json", &cases)
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		if got := policy.MatchPath(c.Pattern, c.Path); got != c.Match {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", c.Pattern, c.Path, got, c.Match)
		}
	}
	t.Logf("%d cases", len(cases))
}

// TestGoldenClassify checks the explicit example policy, every classify answer and every accept_route
// answer of policy-classify.json.
func TestGoldenClassify(t *testing.T) {
	var golden struct {
		Policy policy.Policy `json:"policy"`
		Cases  []struct {
			Name        string                `json:"name"`
			Files       []policy.File         `json:"files"`
			Classify    policy.Classification `json:"classify"`
			AcceptRoute []struct {
				Proposed string       `json:"proposed"`
				Preview  bool         `json:"preview"`
				Result   policy.Route `json:"result"`
			} `json:"accept_route"`
		} `json:"cases"`
	}
	readGolden(t, "policy-classify.json", &golden)
	p := load(t, example)
	if !reflect.DeepEqual(*p, golden.Policy) {
		t.Fatalf("default policy %+v, want %+v", *p, golden.Policy)
	}
	n := 0
	for _, c := range golden.Cases {
		files := c.Files
		if files == nil {
			files = []policy.File{}
		}
		got, err := policy.Classify(p, files)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.Classify) {
			t.Errorf("%s: classify %+v, want %+v", c.Name, got, c.Classify)
		}
		for _, a := range c.AcceptRoute {
			r, err := policy.AcceptRoute(got, a.Proposed, a.Preview)
			if err != nil || r != a.Result {
				t.Errorf("%s: accept_route(%s, %v) = %+v %v, want %+v", c.Name, a.Proposed, a.Preview, r, err, a.Result)
			}
			n++
		}
	}
	t.Logf("%d diffs, %d accept_route answers", len(golden.Cases), n)
}

func TestRouterFloor(t *testing.T) {
	p := policy.Defaults()
	for _, tc := range []struct {
		file              policy.File
		floor             string
		preview, eligible bool
	}{
		{f("app/auth/login.py"), policy.Low, false, true},
		{f("Dockerfile"), policy.Low, false, true},
		{f("requirements.txt"), policy.Low, false, true},
		{f("deploy/service.yaml"), policy.Low, true, true},
		{fx("new.txt", "added", 1, 0, ""), policy.Low, false, false},
		{fx("large.txt", "modified", 81, 0, ""), policy.Normal, true, false},
		{fx("moved.yaml", "renamed", 1, 1, ".kfactory/factory.yaml"), policy.Sensitive, true, false},
	} {
		got, err := policy.RouterFloor(&p, []policy.File{tc.file})
		if err != nil || got.Floor != tc.floor || got.Preview != tc.preview || got.SecurityPatchCandidate != tc.eligible {
			t.Errorf("%s: %+v %v", tc.file.Path, got, err)
		}
	}
	if !reflect.DeepEqual(p, policy.Defaults()) {
		t.Fatal("router mutated the policy")
	}
	rules, err := policy.Classify(&p, []policy.File{f("app/auth/login.py")})
	if err != nil || rules.Floor != policy.Normal {
		t.Fatal("rules-only routing lost its test requirement", rules, err)
	}
}

func TestAddedSuppressionIsNeverLow(t *testing.T) {
	p := policy.Defaults()
	for _, patch := range []string{
		"@@ -1 +1 @@\n-\tlog.Printf(\"%s\", v)\n+\tlog.Printf(\"%s\", v) // #nosec G706",
		"@@ -1 +1 @@\n-x = run(cmd)\n+x = run(cmd)  # nosec B602",
		"@@ -1 +1 @@\n-a := b\n+a := b //nolint:gosec",
		"@@ -0,0 +1 @@\n+// eslint-disable-next-line no-eval",
		"@@ -0,0 +1 @@\n+# tfsec:ignore:aws-s3-enable-bucket-logging",
	} {
		file := policy.File{Path: "main.go", Status: "modified", Additions: 1, Deletions: 1, Patch: patch}
		for name, classify := range map[string]func(*policy.Policy, []policy.File) (policy.Classification, error){
			"router": policy.RouterFloor, "rules": policy.Classify} {
			got, err := classify(&p, []policy.File{file})
			if err != nil || got.Floor != policy.Normal || !got.Preview || got.SecurityPatchCandidate ||
				!strings.Contains(strings.Join(got.Reasons, "; "), "main.go adds the suppression") {
				t.Errorf("%s %q: %+v %v", name, patch, got, err)
			}
		}
	}
	// A removed suppression, or the word in other text, leaves the floor low.
	for _, patch := range []string{
		"@@ -1 +1 @@\n-\tlog.Print(v) // #nosec G706\n+\tlog.Print(sanitize(v))",
		"@@ -1 +1 @@\n-a\n+the nosecurity flag and denoqable",
	} {
		got, err := policy.RouterFloor(&p, []policy.File{{Path: "main.go", Status: "modified", Additions: 1, Deletions: 1, Patch: patch}})
		if err != nil || got.Floor != policy.Low {
			t.Errorf("%q: %+v %v", patch, got, err)
		}
	}
}
