package definition

// The loader's tests: the shipped definitions, a case for each rule, and the JSON form. The golden
// tests check Dumps byte for byte against internal/testdata/golden (go test -update rewrites it).

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/policy"
)

const demoRepo = "../testdata/demo-repo"

const minFactory = "version: 1\nstages:\n  - author: author\n  - checks\n  - decide\n"
const author = "kind: author\ndescription: Writes the change.\nprompt: Write the code.\n"
const reviewer = "kind: reviewer\nprompt: Review the code.\n"
const std = "  - author: author\n  - checks\n  - decide\n"

func diskReader(root string) ReadFunc {
	return func(rel string) (string, bool, error) {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return "", false, nil
		}
		return string(b), true, nil
	}
}

// repo is a ReadFunc over an in-memory repository; keys are paths under .kfactory/.
func repo(t *testing.T, files map[string]string) ReadFunc {
	return func(rel string) (string, bool, error) {
		if !strings.HasPrefix(rel, Path+"/") {
			t.Fatalf("read outside %s: %s", Path, rel)
		}
		text, ok := files[strings.TrimPrefix(rel, Path+"/")]
		return text, ok, nil
	}
}

// base gives the minimal repository with the changes applied; a value "<delete>" removes a file.
func base(changes map[string]string) map[string]string {
	files := map[string]string{"factory.yaml": minFactory, "roles/author.yaml": author}
	for k, v := range changes {
		if v == "<delete>" {
			delete(files, k)
		} else {
			files[k] = v
		}
	}
	return files
}

func withFactory(text string) map[string]string { return base(map[string]string{"factory.yaml": text}) }

func factoryYAML(stages, extra string) string {
	if stages == "" {
		stages = std
	}
	return "version: 1\n" + extra + "stages:\n" + stages
}

func reviewers(names []string) map[string]string {
	files := withFactory(factoryYAML("  - author: author\n  - checks\n  - review: ["+strings.Join(names, ", ")+"]\n  - decide\n", ""))
	for _, n := range names {
		files["roles/"+n+".yaml"] = reviewer
	}
	return files
}

func mustLoad(t *testing.T, files map[string]string) *Definition {
	t.Helper()
	d, err := Load(repo(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if d == nil {
		t.Fatal("no definition")
	}
	return d
}

func loadErr(t *testing.T, files map[string]string) string {
	t.Helper()
	_, err := Load(repo(t, files))
	if err == nil {
		t.Fatal("no error")
	}
	var de *Error
	if !errors.As(err, &de) {
		t.Fatalf("%T is not *Error: %v", err, err)
	}
	return err.Error()
}

func mustStarter(t *testing.T) *Definition {
	t.Helper()
	d, err := LoadStarter()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func defaultPolicy(t *testing.T) policy.Policy {
	p, err := policy.Load("{}", ParseJSON)
	if err != nil {
		t.Fatal(err)
	}
	return *p
}

func TestStarterLoads(t *testing.T) {
	d := mustStarter(t)
	if d.Source != (Source{Kind: "repository"}) || d.Version != 1 {
		t.Fatalf("%+v %d", d.Source, d.Version)
	}
	if want := (Stages{Gate: "spec-gate", Author: "author", Route: "router", Review: []string{"acceptance-tester", "security"}}); !reflect.DeepEqual(d.Stages, want) {
		t.Errorf("%+v", d.Stages)
	}
	if d.Labels.NeedsInfo != "kfactory:needs-info" {
		t.Errorf("%+v", d.Labels)
	}
	if want := (Checks{Required: []string{"ci", "security-scan"}}); !reflect.DeepEqual(d.Checks, want) {
		t.Errorf("%+v", d.Checks)
	}
	if d.Limits != (Limits{Rounds: 3, ChecksTimeoutSeconds: 1800, ReplyWaitSeconds: 60}) {
		t.Errorf("%+v", d.Limits)
	}
	kinds := map[string]string{}
	var security []string
	for n, r := range d.Roles {
		kinds[n] = r.Kind
		if r.Security {
			security = append(security, n)
		}
		if r.Description == "" || !strings.HasPrefix(r.Prompt, "You are the ") || strings.Contains(r.Prompt, "{{") {
			t.Errorf("role %s: %+v", n, r)
		}
	}
	if want := map[string]string{"spec-gate": "gate", "author": "author", "router": "router",
		"acceptance-tester": "reviewer", "security": "reviewer"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("%v", kinds)
	}
	if !reflect.DeepEqual(security, []string{"security"}) || d.Roles["security"].Model != "security" ||
		d.Roles["router"].Model != "security" || d.Roles["acceptance-tester"].Model != "default" {
		t.Errorf("%v %+v", security, d.Roles)
	}
}

// TestStarterFiles: the starter is the whole definition, keyed by its path under the repository
// root, one role file for each role its stages name.
func TestStarterFiles(t *testing.T) {
	files, err := StarterFiles()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for p := range files {
		got = append(got, p)
	}
	sort.Strings(got)
	want := []string{".kfactory/factory.yaml", ".kfactory/issue-spec.md", ".kfactory/policy.yaml", ".kfactory/roles/acceptance-tester.yaml",
		".kfactory/roles/author.yaml", ".kfactory/roles/router.yaml", ".kfactory/roles/security.yaml",
		".kfactory/roles/spec-gate.yaml"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if !strings.HasPrefix(files[".kfactory/factory.yaml"], "# The starter definition") {
		t.Errorf("factory.yaml header: %.80q", files[".kfactory/factory.yaml"])
	}
}

func TestStarterPolicyIsPolicyDefaults(t *testing.T) {
	if d := mustStarter(t); !reflect.DeepEqual(d.Policy, defaultPolicy(t)) {
		t.Fatalf("%+v", d.Policy)
	}
}

func TestDemoRepoLoads(t *testing.T) {
	d, err := Load(diskReader(demoRepo))
	if err != nil || d == nil {
		t.Fatalf("%v", err)
	}
	def := mustStarter(t)
	if d.Source != (Source{Kind: "repository"}) {
		t.Errorf("%+v", d.Source)
	}
	if !reflect.DeepEqual(d.Labels, def.Labels) || !reflect.DeepEqual(d.Checks, def.Checks) || d.Limits != def.Limits ||
		!reflect.DeepEqual(d.Stages, def.Stages) || !reflect.DeepEqual(d.Roles, def.Roles) {
		t.Error("demo repository differs from the starter")
	}
	pp := d.Policy.ProtectedPaths
	if !slices.Contains(pp, ".dockerignore") || slices.Contains(pp, "Makefile") || !slices.Contains(pp, ".kfactory/**") {
		t.Errorf("%v", pp)
	}
}

func TestRoundTrip(t *testing.T) {
	demo, _ := Load(diskReader(demoRepo))
	for _, d := range []*Definition{mustStarter(t), demo, mustLoad(t, base(nil))} {
		again, err := Loads(Dumps(d))
		if err != nil || !reflect.DeepEqual(again, d) {
			t.Fatalf("%s: %v", d.Source.Kind, err)
		}
		d.Source.Sha = strings.Repeat("a", 40)
		text := Dumps(d)
		again, err = Loads(text)
		if err != nil || !reflect.DeepEqual(again, d) || Dumps(again) != text {
			t.Fatalf("%s with sha: %v", d.Source.Kind, err)
		}
	}
}

// TestRoundTripTestPaths: low.test_paths survives Dumps and Loads.
func TestRoundTripTestPaths(t *testing.T) {
	d := mustLoad(t, base(map[string]string{"policy.yaml": `low: {test_paths: ["**/*_test.go", "tests/**"]}`}))
	text := Dumps(d)
	if !strings.Contains(text, `"test_paths":["**/*_test.go","tests/**"]`) {
		t.Fatalf("test_paths missing: %s", text)
	}
	again, err := Loads(text)
	if err != nil || !reflect.DeepEqual(again, d) {
		t.Fatalf("%v", err)
	}
}

func TestNoFactoryFile(t *testing.T) {
	for _, files := range []map[string]string{{}, {"policy.yaml": "{}", "roles/author.yaml": author}} {
		if d, err := Load(repo(t, files)); d != nil || err != nil {
			t.Errorf("%+v %v", d, err)
		}
	}
}

func TestMinimal(t *testing.T) {
	d := mustLoad(t, base(nil))
	if !reflect.DeepEqual(d.Stages, Stages{Author: "author", Review: []string{}}) {
		t.Errorf("%+v", d.Stages)
	}
	if want := map[string]Role{"author": {Kind: "author", Description: "Writes the change.", Model: "default",
		Prompt: "Write the code."}}; !reflect.DeepEqual(d.Roles, want) {
		t.Errorf("%+v", d.Roles)
	}
	if d.Labels.Trigger != "kfactory" || d.Limits.Rounds != 3 || !reflect.DeepEqual(d.Policy, defaultPolicy(t)) {
		t.Errorf("%+v", d)
	}
}

func TestRoleDefaults(t *testing.T) {
	r := mustLoad(t, base(map[string]string{"roles/author.yaml": "kind: author\nprompt: x\n"})).Roles["author"]
	if r.Description != "" || r.Model != "default" || r.Security {
		t.Fatalf("%+v", r)
	}
}

func TestOptionalStagesLeftOut(t *testing.T) {
	d := mustLoad(t, withFactory(factoryYAML("  - author: author\n  - checks\n  - review: []\n  - decide\n", "")))
	if d.Stages.Gate != "" || d.Stages.Route != "" || len(d.Stages.Review) != 0 {
		t.Errorf("%+v", d.Stages)
	}
	files := withFactory(factoryYAML("  - gate: g\n  - author: author\n  - route: r\n  - checks\n  - decide\n", ""))
	files["roles/g.yaml"] = "kind: gate\nprompt: x\n"
	files["roles/r.yaml"] = "kind: router\nprompt: x\n"
	d = mustLoad(t, files)
	if !reflect.DeepEqual(d.Stages, Stages{Gate: "g", Author: "author", Route: "r", Review: []string{}}) {
		t.Errorf("%+v", d.Stages)
	}
}

func TestReviewerCount(t *testing.T) {
	names := func(n int) []string {
		out := []string{}
		for i := 0; i < n; i++ {
			out = append(out, fmt.Sprintf("r%d", i))
		}
		return out
	}
	for _, n := range []int{0, 1, 6} {
		d := mustLoad(t, reviewers(names(n)))
		if !reflect.DeepEqual(d.Stages.Review, names(n)) {
			t.Errorf("%d: %v", n, d.Stages.Review)
		}
		var got []string
		for k := range d.Roles {
			got = append(got, k)
		}
		want := append(names(n), "author")
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%d: %v", n, got)
		}
	}
	if got := loadErr(t, reviewers(names(7))); got != ".kfactory/factory.yaml: stages.review has 7 reviewers; at most 6" {
		t.Errorf("%s", got)
	}
}

func TestSecurityReviewer(t *testing.T) {
	files := reviewers([]string{"sec"})
	files["roles/sec.yaml"] = "kind: reviewer\nmodel: security\nsecurity: true\nprompt: x\n"
	if r := mustLoad(t, files).Roles["sec"]; r.Model != "security" || !r.Security {
		t.Fatalf("%+v", r)
	}
}

func TestPromptSize(t *testing.T) {
	limit := 32 * 1024
	ok := "kind: author\nprompt: '" + strings.Repeat("x", limit) + "'\n"
	if p := mustLoad(t, base(map[string]string{"roles/author.yaml": ok})).Roles["author"].Prompt; len(p) != limit {
		t.Errorf("%d", len(p))
	}
	big := "kind: author\nprompt: '" + strings.Repeat("x", limit+1) + "'\n"
	if got := loadErr(t, base(map[string]string{"roles/author.yaml": big})); got != ".kfactory/roles/author.yaml: prompt is 32769 bytes; at most 32768" {
		t.Errorf("%s", got)
	}
	// counted in bytes, not characters
	wide := "kind: author\nprompt: '" + strings.Repeat("é", limit/2+1) + "'\n"
	if got := loadErr(t, base(map[string]string{"roles/author.yaml": wide})); !strings.Contains(got, "prompt is 32770 bytes") {
		t.Errorf("%s", got)
	}
}

func TestRoleFileMissing(t *testing.T) {
	if got := loadErr(t, base(map[string]string{"roles/author.yaml": "<delete>"})); got != ".kfactory/roles/author.yaml: missing; stages.author names role author" {
		t.Errorf("%s", got)
	}
	files := reviewers([]string{"acceptance-tester"})
	delete(files, "roles/acceptance-tester.yaml")
	if got := loadErr(t, files); !strings.Contains(got, "roles/acceptance-tester.yaml: missing; stages.review names role acceptance-tester") {
		t.Errorf("%s", got)
	}
}

func TestPolicyFile(t *testing.T) {
	d := mustLoad(t, base(map[string]string{"policy.yaml": "protected_paths: []\nlow:\n  max_files: 2\n"}))
	if !reflect.DeepEqual(d.Policy.ProtectedPaths, []string{".kfactory/**"}) || d.Policy.Low.MaxFiles != 2 {
		t.Errorf("%+v", d.Policy)
	}
	if d := mustLoad(t, base(map[string]string{"policy.yaml": ""})); !reflect.DeepEqual(d.Policy, defaultPolicy(t)) {
		t.Errorf("%+v", d.Policy)
	}
}

func TestRoleNameCheckedBeforeReading(t *testing.T) {
	var asked []string
	files := withFactory(factoryYAML("  - author: ../etc\n  - checks\n  - decide\n", ""))
	read := func(rel string) (string, bool, error) {
		asked = append(asked, rel)
		return repo(t, files)(rel)
	}
	if _, err := Load(read); err == nil {
		t.Fatal("no error")
	}
	if !reflect.DeepEqual(asked, []string{".kfactory/factory.yaml"}) {
		t.Fatalf("%v", asked)
	}
}

// TestReadErrorPassedThrough: an error of read comes back
// unchanged, not as an *Error, so a caller can tell a failed read from an invalid definition.
func TestReadErrorPassedThrough(t *testing.T) {
	boom := errors.New("GitHub answered 502")
	for _, at := range []string{".kfactory/factory.yaml", ".kfactory/roles/author.yaml", ".kfactory/policy.yaml"} {
		read := func(rel string) (string, bool, error) {
			if rel == at {
				return "", false, boom
			}
			return repo(t, base(nil))(rel)
		}
		if _, err := Load(read); err != boom {
			t.Errorf("%s: %v", at, err)
		}
	}
}

// TestErrors: a message ending in "..." is checked as a prefix.
func TestErrors(t *testing.T) {
	const F = ".kfactory/factory.yaml: "
	const A = ".kfactory/roles/author.yaml: "
	const P = ".kfactory/policy.yaml: "
	fy := func(stages, extra string) map[string]string { return withFactory(factoryYAML(stages, extra)) }
	roleFile := func(text string) map[string]string { return base(map[string]string{"roles/author.yaml": text}) }
	var eleven []string
	for i := 0; i < 11; i++ {
		eleven = append(eleven, fmt.Sprintf("c%d", i))
	}
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"factory not YAML", withFactory("version: [1"), F + "not valid YAML: ..."},
		{"factory nested too deeply", withFactory(strings.Repeat("[", 5000)), F + "not valid YAML: ..."},
		{"factory not a mapping", withFactory("- 1"), F + "the top level must be a mapping"},
		{"unknown top key", withFactory(minFactory + "label: {}\n"), F + "unknown key(s) at the top level: label"},
		// There are no presets to extend and no inline roles or policy: each is an unknown key.
		{"extends", withFactory("version: 1\nextends: builtin/standard@1\n"), F + "unknown key(s) at the top level: extends"},
		{"inline roles and policy", withFactory(minFactory + "roles: {}\npolicy: {}\n"), F + "unknown key(s) at the top level: policy, roles"},
		{"non-string key", withFactory(minFactory + "1: x\n"), F + "not valid YAML: mapping key 1 is not a string"},
		{"empty factory", withFactory(""), F + "version is required (version: 1)"},
		{"version 2", withFactory(strings.Replace(minFactory, "version: 1", "version: 2", 1)), F + "version must be 1"},
		{"version true", withFactory(strings.Replace(minFactory, "version: 1", "version: true", 1)), F + "version must be 1"},
		{"no stages", withFactory("version: 1\n"), F + "stages is required"},
		{"stages not a list", withFactory("version: 1\nstages: {author: author}\n"), F + "stages must be a list"},
		// labels
		{"unknown label key", fy("", "labels: {needs_info: x}\n"), F + "unknown key(s) in labels: needs_info"},
		{"labels not a mapping", fy("", "labels: [a]\n"), F + "labels must be a mapping"},
		{"label too long", fy("", "labels: {trigger: "+strings.Repeat("a", 51)+"}\n"), F + "labels.trigger is 51 characters; at most 50"},
		{"label newline", fy("", `labels: {ready: "a\nb"}`+"\n"), F + "labels.ready must not contain a newline"},
		{"label empty", fy("", `labels: {ready: ""}`+"\n"), F + "labels.ready must be a non-empty string"},
		{"label not text", fy("", "labels: {ready: 3}\n"), F + "labels.ready must be a non-empty string"},
		{"label comma", fy("", `labels: {trigger: "kfactory,bug"}`+"\n"), F + "labels.trigger must not contain a comma"},
		{"labels equal", fy("", "labels: {ready: kfactory}\n"), F + "labels.trigger and labels.ready are both \"kfactory\"; each label must differ"},
		// checks
		{"unknown checks key", fy("", "checks: {requires: []}\n"), F + "unknown key(s) in checks: requires"},
		{"eleven checks", fy("", "checks: {required: ["+strings.Join(eleven, ", ")+"]}\n"), F + "checks.required has 11 checks; at most 10"},
		{"check twice", fy("", "checks: {required: [ci, ci]}\n"), F + "checks.required names \"ci\" twice"},
		{"check too long", fy("", "checks: {required: ["+strings.Repeat("c", 51)+"]}\n"), F + "checks.required[0] is 51 characters; at most 50"},
		{"required not a list", fy("", "checks: {required: ci}\n"), F + "checks.required must be a list of check names"},
		// limits
		{"unknown limits key", fy("", "limits: {maxRounds: 3}\n"), F + "unknown key(s) in limits: maxRounds"},
		{"rounds 0", fy("", "limits: {rounds: 0}\n"), F + "limits.rounds must be an integer from 1 to 10"},
		{"rounds 11", fy("", "limits: {rounds: 11}\n"), F + "limits.rounds must be an integer from 1 to 10"},
		{"rounds true", fy("", "limits: {rounds: true}\n"), F + "limits.rounds must be an integer from 1 to 10"},
		{"checks timeout 59", fy("", "limits: {checksTimeoutSeconds: 59}\n"), F + "limits.checksTimeoutSeconds must be an integer from 60 to 86400"},
		{"checks timeout 86401", fy("", "limits: {checksTimeoutSeconds: 86401}\n"), F + "limits.checksTimeoutSeconds must be an integer from 60 to 86400"},
		{"reply wait -1", fy("", "limits: {replyWaitSeconds: -1}\n"), F + "limits.replyWaitSeconds must be an integer from 0 to 3600"},
		{"reply wait 3601", fy("", "limits: {replyWaitSeconds: 3601}\n"), F + "limits.replyWaitSeconds must be an integer from 0 to 3600"},
		// stages
		{"unknown stage", fy("  - author: author\n  - test\n  - checks\n  - decide\n", ""),
			F + "stages[1]: unknown stage \"test\"; the stages are gate, author, route, checks, review, decide"},
		{"stage twice", fy(std+"  - decide\n", ""), F + "stages[3]: stage decide appears twice"},
		{"wrong order", fy("  - author: author\n  - decide\n  - checks\n", ""),
			F + "stages[2]: stage checks must come before decide; the order is gate, author, route, checks, review, decide"},
		{"gate after author", fy("  - author: author\n  - gate: g\n  - checks\n  - decide\n", ""), F + "stages[1]: stage gate must come before author; ..."},
		{"no author", fy("  - checks\n  - decide\n", ""), F + "stages: author is required"},
		{"no checks", fy("  - author: author\n  - decide\n", ""), F + "stages: checks is required"},
		{"no decide", fy("  - author: author\n  - checks\n", ""), F + "stages: decide is required"},
		{"checks with a role", fy("  - author: author\n  - checks: x\n  - decide\n", ""), F + "stages[1]: stage checks names no role; write it as '- checks'"},
		{"author without a role", fy("  - author\n  - checks\n  - decide\n", ""), F + "stages[0]: stage author needs a role: '- author: <role>'"},
		{"stage item of two keys", fy("  - {author: author, gate: g}\n  - checks\n  - decide\n", ""),
			F + "stages[0] must be a stage name or a mapping of one stage to its role(s)"},
		{"review not a list", fy("  - author: author\n  - checks\n  - review: acceptance-tester\n  - decide\n", ""),
			F + "stages.review must be a list of reviewer roles ([] for none)"},
		{"review empty value", fy("  - author: author\n  - checks\n  - review:\n  - decide\n", ""),
			F + "stages.review must be a list of reviewer roles ([] for none)"},
		{"role name upper case", fy("  - author: Author\n  - checks\n  - decide\n", ""),
			F + "stages.author: \"Author\" is not a role name (a lowercase letter, then up to 19 lowercase letters, digits or dashes, not ending in a dash)"},
		{"role name ending in a dash", fy("  - author: author\n  - checks\n  - review: [sec-]\n  - decide\n", ""),
			F + "stages.review[0]: \"sec-\" is not a role name ..."},
		{"role name 21 characters", fy("  - author: a"+strings.Repeat("b", 20)+"\n  - checks\n  - decide\n", ""),
			F + "stages.author: \"a" + strings.Repeat("b", 20) + "\" is not a role name ..."},
		{"role name in review", fy("  - author: author\n  - checks\n  - review: [ok, 9bad]\n  - decide\n", ""),
			F + "stages.review[1]: \"9bad\" is not a role name ..."},
		{"reserved reviewer name", fy("  - author: author\n  - checks\n  - review: [decision]\n  - decide\n", ""),
			F + "stages.review[0]: a reviewer cannot be named decision: its status context kfactory/decision is the factory's own"},
		{"reviewer twice", fy("  - author: author\n  - checks\n  - review: [a, a]\n  - decide\n", ""),
			F + "role a is named twice (stages.review and stages.review)"},
		{"one role in two stages", fy("  - gate: author\n  - author: author\n  - checks\n  - decide\n", ""),
			F + "role author is named twice (stages.gate and stages.author)"},
		// role files
		{"role not YAML", roleFile("kind: [author"), A + "not valid YAML: ..."},
		{"role not a mapping", roleFile("just text"), A + "the top level must be a mapping"},
		{"unknown role key", roleFile(author + "tools: [x]\n"), A + "unknown key(s) in the role: tools"},
		{"kind missing", roleFile("prompt: x\n"), A + "kind must be one of gate, author, router, reviewer"},
		{"kind invalid", roleFile("kind: writer\nprompt: x\n"), A + "kind must be one of gate, author, router, reviewer"},
		{"kind does not match stage", roleFile(reviewer), A + "kind is reviewer, but stage author needs a role of kind author"},
		{"security on an author", roleFile(author + "security: true\n"), A + "security: true is only for roles of kind reviewer"},
		{"security not a bool", roleFile(author + "security: maybe\n"), A + "security must be true or false"},
		{"model invalid", roleFile(author + "model: big\n"), A + "model must be one of default, security"},
		{"prompt missing", roleFile("kind: author\n"), A + "prompt is required and must be text"},
		{"prompt blank", roleFile("kind: author\nprompt: '  '\n"), A + "prompt is required and must be text"},
		{"description two lines", roleFile("kind: author\ndescription: \"a\\nb\"\nprompt: x\n"), A + "description must be one line of text"},
		// policy.yaml
		{"policy unknown key", base(map[string]string{"policy.yaml": "protected: []\n"}), P + "unknown key(s): protected"},
		{"policy not YAML", base(map[string]string{"policy.yaml": "low: [\n"}), P + "cannot be parsed: ..."},
		{"policy bad value", base(map[string]string{"policy.yaml": "low: {max_lines: -1}\n"}), P + "low.max_lines must be a non-negative integer"},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.name] {
			t.Fatalf("duplicate case %s", c.name)
		}
		seen[c.name] = true
		t.Run(c.name, func(t *testing.T) {
			got := loadErr(t, c.files)
			if strings.Contains(got, "\n") {
				t.Errorf("message has a newline: %q", got)
			}
			if strings.HasSuffix(c.want, "...") {
				if !strings.HasPrefix(got, strings.TrimSuffix(c.want, "...")) {
					t.Errorf("got %q, want %q", got, c.want)
				}
			} else if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// tampered gives the starter definition's JSON with change applied to its parsed form.
func tampered(t *testing.T, change func(m map[string]any)) string {
	t.Helper()
	v, err := ParseJSON(Dumps(mustStarter(t)))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	change(m)
	text, err := dumpJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func sub(m map[string]any, key string) map[string]any { return m[key].(map[string]any) }

func TestLoadsErrors(t *testing.T) {
	const J = "definition.json: "
	check := func(text, want string) {
		t.Helper()
		_, err := Loads(text)
		if err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	for _, text := range []string{"{", strings.Repeat("[", 100000), "{} {}"} {
		if _, err := Loads(text); err == nil || !strings.HasPrefix(err.Error(), J+"not valid JSON") {
			t.Errorf("%.20q: %v", text, err)
		}
	}
	check("[]", J+"the top level must be a mapping")
	check(tampered(t, func(m map[string]any) { delete(m, "policy") }), J+"policy is required")
	check(tampered(t, func(m map[string]any) { m["extra"] = 1 }), J+"unknown key(s) at the top level: extra")
	check(tampered(t, func(m map[string]any) { sub(m, "source")["sha"] = "a b" }), J+"source.sha must be null or a commit sha on one line")
	check(tampered(t, func(m map[string]any) { sub(m, "source")["sha"] = 7 }), J+"source.sha must be null or a commit sha on one line")
	check(tampered(t, func(m map[string]any) { sub(m, "source")["kind"] = "branch" }), J+"source.kind must be one of repository")
	check(tampered(t, func(m map[string]any) { roles := sub(m, "roles"); roles["extra"] = roles["author"] }),
		J+"roles holds extra, which no stage names")
	check(tampered(t, func(m map[string]any) { delete(sub(m, "roles"), "acceptance-tester") }), J+"roles has no entry for acceptance-tester (stages.review)")
	check(tampered(t, func(m map[string]any) { sub(sub(m, "roles"), "author")["prompt"] = strings.Repeat("x", 32769) }),
		J+"roles.author.prompt is 32769 bytes; at most 32768")
	check(tampered(t, func(m map[string]any) { sub(sub(m, "roles"), "author")["security"] = true }),
		J+"roles.author.security: true is only for roles of kind reviewer")
	check(tampered(t, func(m map[string]any) {
		r := []any{}
		for i := 0; i < 7; i++ {
			r = append(r, "r")
		}
		sub(m, "stages")["review"] = r
	}), J+"stages.review has 7 reviewers; at most 6")
	check(tampered(t, func(m map[string]any) { sub(m, "stages")["author"] = nil }), J+"stages: author is required")
	check(tampered(t, func(m map[string]any) { sub(m, "limits")["rounds"] = 20 }), J+"limits.rounds must be an integer from 1 to 10")
	check(tampered(t, func(m map[string]any) { sub(m, "policy")["protected"] = []any{} }), J+"policy: unknown key(s): protected")
}

func TestPolicyForcedPathSurvives(t *testing.T) {
	d := mustLoad(t, base(map[string]string{"policy.yaml": "protected_paths: [Dockerfile]\n"}))
	again, err := Loads(Dumps(d))
	if err != nil || !reflect.DeepEqual(again.Policy.ProtectedPaths, []string{"Dockerfile", ".kfactory/**"}) {
		t.Fatalf("%+v %v", again, err)
	}
}

// TestLoadsTypes: 3.0 is not an integer and true is not one either, and a null policy means
// every default.
func TestLoadsTypes(t *testing.T) {
	if _, err := Loads(strings.Replace(Dumps(mustStarter(t)), `"rounds":3`, `"rounds":3.0`, 1)); err == nil {
		t.Error("3.0 accepted as rounds")
	}
	if _, err := Loads(strings.Replace(Dumps(mustStarter(t)), `"version":1`, `"version":true`, 1)); err == nil {
		t.Error("true accepted as version")
	}
	d, err := Loads(tampered(t, func(m map[string]any) { m["policy"] = nil }))
	if err != nil || !reflect.DeepEqual(d.Policy, defaultPolicy(t)) {
		t.Errorf("%v", err)
	}
}

// TestLoadsWithoutTestPaths: a policy written without low.test_paths takes the default.
func TestLoadsWithoutTestPaths(t *testing.T) {
	d, err := Loads(tampered(t, func(m map[string]any) { delete(sub(sub(m, "policy"), "low"), "test_paths") }))
	if err != nil || !reflect.DeepEqual(d.Policy, defaultPolicy(t)) {
		t.Errorf("%v", err)
	}
}

var update = flag.Bool("update", false, "rewrite the golden definitions")

// TestGoldenDefinitions checks Dumps against the golden bytes for the starter definition and for
// the demo repository's definition; -update rewrites them.
func TestGoldenDefinitions(t *testing.T) {
	demo, err := Load(diskReader(demoRepo))
	if err != nil {
		t.Fatal(err)
	}
	demo.Source.Sha = "0123abc"
	for name, d := range map[string]*Definition{"starter-definition.json": mustStarter(t), "demo-repo-definition.json": demo} {
		file := "../testdata/golden/" + name
		got := Dumps(d)
		if *update {
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Errorf("%s differs at byte %d: %q vs %q", name, i, got[max(0, i-40):min(len(got), i+40)], string(want[max(0, i-40):min(len(want), i+40)]))
		}
	}
}

// adkPlaceholder is what kagent's Go ADK runtime (the kagent Harness) fills in a system prompt from
// session state: {name}, {name?}, {app:name}, {user:name}, {temp:name} or {artifact.file}, unless
// the brace follows $ or \. A missing key fails the turn before the model is called, so no
// shipped prompt may contain one.
var adkPlaceholder = regexp.MustCompile(`\{+\s*((app|user|temp):)?([\p{L}_][\p{L}\p{N}_]*\??|artifact\.[^{}]*)\s*\}+`)

func TestPromptsHaveNoADKPlaceholders(t *testing.T) {
	check := func(name, text string) {
		for _, m := range adkPlaceholder.FindAllStringIndex(text, -1) {
			if m[0] > 0 && strings.ContainsRune(`$\`, rune(text[m[0]-1])) {
				continue
			}
			t.Errorf("%s: %q would be read as a session-state placeholder by the kagent harness", name, text[m[0]:m[1]])
		}
	}
	roles, err := starterFS.ReadDir("starter/roles")
	if err != nil || len(roles) == 0 {
		t.Fatal(roles, err)
	}
	for _, e := range roles {
		b, err := starterFS.ReadFile("starter/roles/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		check("starter/roles/"+e.Name(), string(b))
	}
	// The pattern itself: these are placeholders, these are not.
	for text, want := range map[string]bool{"GET /items/{id}": true, `"$merge_base^{commit}"`: true, "{user:name}": true,
		"{artifact.notes.txt}": true, "${KFACTORY_GATEWAY}": false, "GET /items/<id>": false, `{"route": "low"}`: false, "{name: x}": false} {
		m := adkPlaceholder.FindStringIndex(text)
		got := m != nil && (m[0] == 0 || !strings.ContainsRune(`$\`, rune(text[m[0]-1])))
		if got != want {
			t.Errorf("%q: placeholder %v, want %v", text, got, want)
		}
	}
}

func TestTooling(t *testing.T) {
	const digest = "@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const claudeImage = "ghcr.io/example-org/demo-tools-claude" + digest
	const kagentImage = "registry.example:5000/tools/kagent" + digest
	// Without tooling the key stays out of the JSON.
	plain := mustLoad(t, withFactory(minFactory))
	if plain.Tooling != nil || strings.Contains(Dumps(plain), "tooling") {
		t.Fatalf("tooling without a tooling key: %v", plain.Tooling)
	}
	d := mustLoad(t, withFactory(factoryYAML("", "tooling:\n  images:\n    claude: "+claudeImage+"\n    kagent: "+kagentImage+"\n")))
	want := map[string]string{"claude": claudeImage, "kagent": kagentImage}
	if d.Tooling == nil || !reflect.DeepEqual(d.Tooling.Images, want) {
		t.Fatalf("tooling: %+v", d.Tooling)
	}
	// Dumps and Loads keep it.
	again, err := Loads(Dumps(d))
	if err != nil || again.Tooling == nil || !reflect.DeepEqual(again.Tooling.Images, want) || Dumps(again) != Dumps(d) {
		t.Fatalf("round trip: %+v, %v", again, err)
	}
	const F = ".kfactory/factory.yaml: "
	for _, c := range []struct{ name, tooling, want string }{
		{"a tag", "  images:\n    claude: ghcr.io/example-org/tools:1.4\n", F + "tooling.images.claude must be an image pinned by digest"},
		{"tag and digest", "  images:\n    claude: ghcr.io/example-org/tools:1.4" + digest + "\n", F + "tooling.images.claude must be an image pinned by digest"},
		{"no registry", "  images:\n    claude: tools" + digest + "\n", F + "tooling.images.claude must be an image pinned by digest"},
		{"short digest", "  images:\n    claude: ghcr.io/example-org/tools@sha256:0123\n", F + "tooling.images.claude must be an image pinned by digest"},
		{"unknown runtime", "  images:\n    gemini: " + claudeImage + "\n", F + "unknown key(s) in tooling.images: gemini"},
		{"no images", "  network: offline\n", F + "unknown key(s) in tooling: network"},
		{"images missing", "  {}\n", F + "tooling.images is required"},
		{"images empty", "  images: {}\n", F + "tooling.images is empty"},
		{"not a map", "  images: [" + claudeImage + "]\n", F + "tooling.images must be a mapping"},
	} {
		got := loadErr(t, withFactory(factoryYAML("", "tooling:\n"+c.tooling)))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want prefix %q", c.name, got, c.want)
		}
	}
}

func TestIssueSpecAndFeatures(t *testing.T) {
	load := func(factoryExtra, spec string) (*Definition, error) {
		files, err := StarterFiles()
		if err != nil {
			t.Fatal(err)
		}
		files[Path+"/factory.yaml"] += factoryExtra
		delete(files, IssueSpecPath)
		if spec != "" {
			files[IssueSpecPath] = spec
		}
		return Load(func(p string) (string, bool, error) { text, ok := files[p]; return text, ok, nil })
	}
	d, err := load("", "")
	if err != nil || d.IssueSpec != "" || d.Features != nil || strings.Contains(Dumps(d), `"issueSpec":`) || strings.Contains(Dumps(d), `"features":`) {
		t.Fatalf("both must be optional: %v", err)
	}
	if d, err = load("features: {}\n", " # Say why\n"); err != nil || d.IssueSpec != "# Say why" || d.Features.Parallel != 1 {
		t.Fatalf("defaults: %+v, %v", d, err)
	}
	back, err := Loads(Dumps(d))
	if err != nil || back.IssueSpec != d.IssueSpec || back.Features.Parallel != 1 {
		t.Fatalf("round trip: %+v, %v", back, err)
	}
	for _, c := range []struct{ extra, spec, want string }{
		{"features: {parallel: 0}\n", "", "features.parallel"},
		{"features: {parallel: 6}\n", "", "features.parallel"},
		{"features: {branches: 2}\n", "", "in features"},
		{"features: true\n", "", "features"},
		{"", strings.Repeat("x", MaxIssueSpecBytes+1), "issue-spec.md: must be at most 16 KiB"},
		{"", "a\x00b", "issue-spec.md: must be UTF-8 text"},
	} {
		if _, err := load(c.extra, c.spec); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.extra, err, c.want)
		}
	}
}
