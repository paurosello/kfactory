package controller

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlatformTemplates(t *testing.T) {
	h := newHarness(t)
	refs, err := parseAgentTemplates(`{"author":"platform-author","router":"platform-router","reviewer":"platform-review","reviewer/security":"platform-security"}`)
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.AgentTemplates = refs
	h.cfg.HarnessName = "platform-runtime"
	w := h.world
	w.pushMain(map[string]*string{".kfactory/factory.yaml": sp(routedFactory)})
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	for role, name := range map[string]string{"author": "platform-author", "router": "platform-router", "acceptance-tester": "platform-review", "security": "platform-security"} {
		agents := w.agentsBy(lRole, role)
		if len(agents) != 1 {
			t.Fatalf("%s: got %d Agents", role, len(agents))
		}
		spec := agents[0]["spec"].(map[string]any)
		want := map[string]any{"ref": map[string]any{"name": name}}
		if !reflect.DeepEqual(spec["template"], want) || !reflect.DeepEqual(spec["harnessRef"], map[string]any{"name": "platform-runtime"}) || (spec["workspace"] != nil) != (role != "router") {
			t.Errorf("%s: unexpected spec %v", role, spec)
		}
	}
	if inlineOf(w.agentsBy(lRole, "spec-gate")[0])["systemPrompt"] == nil {
		t.Error("unmapped gate lost its inline prompt")
	}
}

func TestAgentTemplateConfig(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"gate":""}`, `{"author":"ns/name"}`, `{"router":1}`, `{"reviewer/Bad":"ok"}`, `{"author/security":"ok"}`, `{"review":"ok"}`} {
		if _, err := parseAgentTemplates(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	cfg, err := LoadConfig(func(key string) (string, bool) {
		switch key {
		case "KFACTORY_NAMESPACE", "KFACTORY_KAGENT_URL", "KFACTORY_REVIEW_BOT_LOGIN", "KFACTORY_AUTHOR_APP_ID", "KFACTORY_REVIEWER_APP_ID", "KFACTORY_MERGER_APP_ID":
			return "1", true
		case "KFACTORY_REPOS":
			return "o/r", true
		case "KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME":
			return "test-runtime", true
		case "KFACTORY_AGENT_TEMPLATES":
			return `{"gate":"shared-gate","reviewer/security":"shared-review"}`, true
		}
		return "", false
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AcceptanceTesterHarness != "test-runtime" {
		t.Fatal(cfg.AcceptanceTesterHarness)
	}
	c := &Controller{cfg: cfg}
	got, err := c.agentTemplate("security", "gate", DefRole{})
	if err != nil || !reflect.DeepEqual(got, map[string]any{"ref": map[string]any{"name": "shared-gate"}}) {
		t.Fatalf("renamed gate: %v, %v", got, err)
	}
}

func TestAcceptanceTesterWorkspace(t *testing.T) {
	h := newHarness(t)
	h.cfg.AcceptanceTesterHarness = "offline-tests"
	w := h.world
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	if len(w.agentsBy(lRole, "router")) != 1 {
		t.Fatal("missing default router")
	}
	router := w.agentsBy(lRole, "router")[0]
	if firstWorkspaceRef(router) != nil || inlineOf(router)["modelConfig"].(map[string]any)["name"] != securityModelConfig {
		t.Fatal("default router must use the security model without a checkout")
	}
	head := w.prForIssue(n).Head.SHA
	for _, role := range []string{"acceptance-tester", "security", "author", "spec-gate"} {
		a := w.agentsBy(lRole, role)[0]
		spec := a["spec"].(map[string]any)
		want := harnessName
		if role == "acceptance-tester" {
			want = "offline-tests"
			if ref := firstWorkspaceRef(a); ref == nil || *ref != head || notesOf(a)[aMergeBase] == "" || labelsOf(a)[lKind] != "reviewer" {
				t.Fatal("acceptance tester needs head, merge base and reviewer permissions")
			}
			if inlineOf(a)["systemPrompt"] != starterDef(t).Roles[role].Prompt {
				t.Fatal("missing acceptance tester instructions")
			}
		}
		if spec["harnessRef"].(map[string]any)["name"] != want {
			t.Errorf("%s: %v", role, spec["harnessRef"])
		}
	}
}

func TestStepModels(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"review":{"modelConfig":"m","harness":"h"}}`, `{"author":{"modelConfig":"","harness":"h"}}`, `{"author":{"modelConfig":"m","harness":"Bad"}}`} {
		if _, err := parseStepModels(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	steps, err := parseStepModels(`{"author":{"modelConfig":"kfactory-model-author"},` +
		`"reviewer":{"modelConfig":"kfactory-model-reviewer","harness":"kfactory-codex"},` +
		`"reviewer/acceptance-tester":{"modelConfig":"kfactory-model-reviewer-acceptance-tester"},` +
		`"router":{"modelConfig":"kfactory-model-router","harness":"kfactory-kagent"},` +
		`"gate":{"modelConfig":"kfactory-model-gate","harness":"kfactory-kagent"}}`)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.cfg.StepModels = steps
	h.cfg.AcceptanceTesterHarness = "offline-tests"
	h.cfg.AgentTemplates = map[string]string{"gate": "platform-gate"}
	w := h.world
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	for role, want := range map[string][2]string{
		"author":            {"kfactory-model-author", harnessName},
		"router":            {"kfactory-model-router", "kfactory-kagent"},
		"acceptance-tester": {"kfactory-model-reviewer-acceptance-tester", "offline-tests"}, // no harness in its entry: keeps the acceptance tester's
		"security":          {"kfactory-model-reviewer", "kfactory-codex"},                  // the reviewer entry, with its harness
	} {
		a := w.agentsBy(lRole, role)[0]
		spec := a["spec"].(map[string]any)
		if inlineOf(a)["modelConfig"].(map[string]any)["name"] != want[0] || spec["harnessRef"].(map[string]any)["name"] != want[1] {
			t.Errorf("%s: model %v harness %v", role, inlineOf(a)["modelConfig"], spec["harnessRef"])
		}
	}
	gate := w.agentsBy(lRole, "spec-gate")[0]["spec"].(map[string]any)
	if !reflect.DeepEqual(gate["template"], map[string]any{"ref": map[string]any{"name": "platform-gate"}}) || gate["harnessRef"].(map[string]any)["name"] != harnessName {
		t.Errorf("bound gate took the step model: %v", gate)
	}
}

func TestExistingModelConfigs(t *testing.T) {
	env := map[string]string{"KFACTORY_NAMESPACE": "1", "KFACTORY_KAGENT_URL": "1", "KFACTORY_REVIEW_BOT_LOGIN": "1",
		"KFACTORY_AUTHOR_APP_ID": "1", "KFACTORY_REVIEWER_APP_ID": "1", "KFACTORY_MERGER_APP_ID": "1", "KFACTORY_REPOS": "o/r"}
	get := func(key string) (string, bool) { v, ok := env[key]; return v, ok }
	cfg, err := LoadConfig(get, nil)
	if err != nil || !reflect.DeepEqual(cfg.ModelConfigs, map[string]string{"default": "kfactory-model", "security": "kfactory-security-model"}) {
		t.Fatalf("defaults: %v, %v", cfg, err)
	}
	env["KFACTORY_MODEL_CONFIG"] = "platform-sonnet"
	env["KFACTORY_SECURITY_MODEL_CONFIG"] = "platform-opus"
	cfg, err = LoadConfig(get, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{cfg: cfg}
	for model, want := range map[string]string{"default": "platform-sonnet", "security": "platform-opus"} {
		got, err := c.agentTemplate("author", "author", DefRole{Model: model})
		if err != nil || got["inline"].(map[string]any)["modelConfig"].(map[string]any)["name"] != want {
			t.Errorf("model %s: %v, %v", model, got, err)
		}
	}
	env["KFACTORY_SECURITY_MODEL_CONFIG"] = "other/ns"
	if _, err := LoadConfig(get, nil); err == nil || !strings.Contains(err.Error(), "KFACTORY_SECURITY_MODEL_CONFIG") {
		t.Fatalf("accepted a namespaced ModelConfig: %v", err)
	}
}
