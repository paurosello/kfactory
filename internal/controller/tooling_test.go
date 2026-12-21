package controller

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	toolsClaude = "ghcr.io/example-org/tools-claude@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	toolsKagent = "ghcr.io/example-org/tools-kagent@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func harnessObj(name, runtime string) map[string]any {
	return map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Harness",
		"metadata": map[string]any{"name": name},
		"spec": map[string]any{runtime: map[string]any{},
			"substrate": map[string]any{"workerPoolRef": map[string]any{"name": "platform-pool"},
				"snapshotPolicy": map[string]any{"location": "s3://example-bucket/snapshots"}}}}
}

func TestToolingAllowed(t *testing.T) {
	cfg := &Config{ToolingImages: []string{"ghcr.io/example-org", "registry.example:5000/team/"}}
	for image, want := range map[string]bool{
		toolsClaude: true,
		"ghcr.io/example-org@sha256:" + strings.Repeat("c", 64):                  true,  // the prefix itself
		"ghcr.io/example-org-other/tools@sha256:" + strings.Repeat("c", 64):      false, // not on a path boundary
		"ghcr.io/example/tools@sha256:" + strings.Repeat("c", 64):                false,
		"registry.example:5000/team/tools@sha256:" + strings.Repeat("c", 64):     true,
		"registry.example:5000/teamwork/tools@sha256:" + strings.Repeat("c", 64): false,
	} {
		if got := cfg.toolingAllowed(image); got != want {
			t.Errorf("%s: allowed %v, want %v", image, got, want)
		}
	}
	if (&Config{}).toolingAllowed(toolsClaude) {
		t.Error("an empty allowlist admitted an image")
	}
}

func TestParseToolingImages(t *testing.T) {
	got, err := parseToolingImages(" ghcr.io/example-org , localhost:5000/lab,,registry.example/team/ ")
	if err != nil || !reflect.DeepEqual(got, []string{"ghcr.io/example-org", "localhost:5000/lab", "registry.example/team/"}) {
		t.Fatal(got, err)
	}
	if got, err := parseToolingImages(""); err != nil || got != nil {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"example-org", "ghcr.io/x@sha256:abc", "/ghcr.io", "ghcr.io/a b"} {
		if _, err := parseToolingImages(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// toolingHarness falls back to the step's own Harness whenever it cannot apply the tooling.
func TestToolingHarnessFallbacks(t *testing.T) {
	h := newHarness(t)
	h.cfg.ToolingImages = []string{"ghcr.io/example-org"}
	h.world.harnesses["codex-base"] = harnessObj("codex-base", "codex")
	byo := harnessObj("byo-base", "byo")
	byo["spec"].(map[string]any)["workload"] = map[string]any{"image": "registry.example/byo@sha256:" + strings.Repeat("d", 64)}
	h.world.harnesses["byo-base"] = byo
	d := &Def{Tooling: &DefTooling{Images: map[string]string{"claude": toolsClaude, "kagent": toolsKagent}}}
	for _, c := range []struct{ base, why string }{
		{"codex-base", "no image for the codex runtime"},
		{"byo-base", "a byo Harness has no runtime to replace"},
		{"missing", "the Harness does not exist"},
	} {
		got, err := h.ctrl.toolingHarness(c.base, d, "o/r#1")
		if err != nil || got != c.base {
			t.Errorf("%s (%s): %q, %v", c.base, c.why, got, err)
		}
	}
	if got, err := h.ctrl.toolingHarness("kfactory", &Def{}, "o/r#1"); err != nil || got != "kfactory" {
		t.Errorf("no tooling: %q, %v", got, err)
	}
	// An image outside the allowlist is refused, with a log line, before any Harness call.
	calls := h.world.harnessCalls
	other := &Def{Tooling: &DefTooling{Images: map[string]string{"claude": "ghcr.io/example-org-other/tools@sha256:" + strings.Repeat("e", 64)}}}
	if got, err := h.ctrl.toolingHarness("kfactory", other, "o/r#1"); err != nil || got != "kfactory" {
		t.Errorf("disallowed image: %q, %v", got, err)
	}
	if !strings.Contains(h.tail(1), "no tooling image of the definition is among the install's allowed tooling images (tooling.allowedImages); the step runs on Harness kfactory") {
		t.Error(h.tail(1))
	}
	if h.world.harnessCalls != calls {
		t.Error("a disallowed image read a Harness")
	}
	if len(h.world.harnesses) != 3 {
		t.Errorf("created a Harness: %v", h.world.harnesses)
	}
}

// The copy keeps the base Harness's runtime and Substrate policy and is shared by repositories.
func TestToolingHarnessCopy(t *testing.T) {
	h := newHarness(t)
	h.cfg.ToolingImages = []string{"ghcr.io/example-org"}
	h.world.harnesses["platform"] = harnessObj("platform", "claude") // existingHarness
	d := &Def{Tooling: &DefTooling{Images: map[string]string{"claude": toolsClaude}}}
	name, err := h.ctrl.toolingHarness("platform", d, "example-org/one#1")
	if err != nil || name != copyOf(t, h.world, "platform", toolsClaude) || !strings.HasPrefix(name, "kfactory-tools-") {
		t.Fatal(name, err)
	}
	clone := h.world.harnesses[name]
	wantSpec := harnessObj("platform", "claude")["spec"].(map[string]any)
	wantSpec["workload"] = map[string]any{"image": toolsClaude}
	if !reflect.DeepEqual(clone["spec"], wantSpec) {
		t.Errorf("spec: %v", clone["spec"])
	}
	m := clone["metadata"].(map[string]any)
	if !reflect.DeepEqual(m["labels"], map[string]any{lName: "kfactory", lToolingBase: "platform"}) ||
		!reflect.DeepEqual(m["annotations"], map[string]any{aToolingImage: toolsClaude}) {
		t.Errorf("metadata: %v", m)
	}
	// A second repository with the same base and image gets the same Harness, created once (the
	// name depends on the base and the image only).
	before, count := len(h.logs), len(h.world.harnesses)
	again, err := h.ctrl.toolingHarness("platform", d, "example-org/two#4")
	if err != nil || again != name || len(h.world.harnesses) != count {
		t.Fatal(again, err)
	}
	for _, l := range h.logs[before:] {
		if strings.Contains(l, "created from") {
			t.Errorf("created twice: %s", l)
		}
	}
	// Another image is another Harness: the old one stays for the Agents that still name it.
	newer := &Def{Tooling: &DefTooling{Images: map[string]string{"claude": strings.Replace(toolsClaude, "aaaa", "ffff", 1)}}}
	third, err := h.ctrl.toolingHarness("platform", newer, "example-org/one#2")
	if err != nil || third == name || h.world.harnesses[name] == nil || h.world.harnesses[third] == nil {
		t.Fatal(third, err)
	}
	// So is a change to the base Harness: a copy is never patched, so it would keep the old spec.
	h.world.harnesses["platform"]["spec"].(map[string]any)["env"] = []any{map[string]any{"name": "GOFLAGS", "value": "-mod=mod"}}
	fourth, err := h.ctrl.toolingHarness("platform", d, "example-org/one#3")
	if err != nil || fourth == name || h.world.harnesses[fourth]["spec"].(map[string]any)["env"] == nil {
		t.Fatal(fourth, err)
	}
}

// End to end: each step takes the image of the runtime its Harness runs, and the install's acceptance tester
// Harness is left as it is.
func TestToolingSteps(t *testing.T) {
	h := newHarness(t)
	w := h.world
	h.cfg.ToolingImages = []string{"ghcr.io/example-org"}
	h.cfg.AcceptanceTesterHarness = "offline-tests"
	// A template-bound step still runs on the controller's Harness, so it takes the copy too.
	h.cfg.AgentTemplates = map[string]string{"gate": "platform-gate"}
	h.cfg.StepModels = map[string]StepModel{"reviewer/security": {ModelConfig: "kfactory-model-reviewer-security", Harness: "kfactory-kagent"}}
	w.harnesses["kfactory-kagent"] = harnessObj("kfactory-kagent", "kagent")
	factory := chartFile(t, "factory.yaml") + "tooling:\n  images:\n    claude: " + toolsClaude + "\n    kagent: " + toolsKagent + "\n"
	w.pushMain(repoFiles(t, factory, map[string]string{"router": "", "spec-gate": "", "author": "", "acceptance-tester": "", "security": ""}, nil))
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	harnessOf := func(role string) string {
		return w.agentsBy(lRole, role)[0]["spec"].(map[string]any)["harnessRef"].(map[string]any)["name"].(string)
	}
	claude, kagent := copyOf(t, w, "kfactory", toolsClaude), copyOf(t, w, "kfactory-kagent", toolsKagent)
	for role, want := range map[string]string{"spec-gate": claude, "author": claude, "security": kagent, "acceptance-tester": "offline-tests"} {
		if got := harnessOf(role); got != want {
			t.Errorf("%s runs on %s, want %s", role, got, want)
		}
	}
	if w.harnesses[kagent]["spec"].(map[string]any)["kagent"] == nil {
		t.Error("the kagent copy lost its runtime")
	}
}

// The default install allows no tooling image: a definition with tooling then runs as without it,
// and never touches Harnesses, which the chart grants no access to.
func TestToolingIgnoredWithoutAllowlist(t *testing.T) {
	h := newHarness(t)
	w := h.world
	factory := chartFile(t, "factory.yaml") + "tooling:\n  images:\n    claude: " + toolsClaude + "\n"
	w.pushMain(repoFiles(t, factory, map[string]string{"router": "", "spec-gate": "", "author": "", "acceptance-tester": "", "security": ""}, nil))
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	for _, role := range []string{"spec-gate", "author", "acceptance-tester", "security"} {
		if got := w.agentsBy(lRole, role)[0]["spec"].(map[string]any)["harnessRef"].(map[string]any)["name"]; got != "kfactory" {
			t.Errorf("%s runs on %v", role, got)
		}
	}
	if w.harnessCalls != 0 || len(w.harnesses) != 1 {
		t.Errorf("%d Harness calls, Harnesses %v", w.harnessCalls, w.harnesses)
	}
}

// copyOf is the name of base's copy with image, from base's spec as the world holds it.
func copyOf(t *testing.T, w *world, base, image string) string {
	t.Helper()
	raw, err := json.Marshal(w.harnesses[base]["spec"])
	if err != nil {
		t.Fatal(err)
	}
	return toolingHarnessName(base, raw, image)
}
