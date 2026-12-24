package onboard

import (
	"slices"
	"testing"
)

func TestPlatformResources(t *testing.T) {
	got, err := platformResources(map[string]string{"KFACTORY_HARNESS_NAME": "platform", "KFACTORY_AGENT_TEMPLATES": `{"author":"writer","gate":"writer","reviewer":"reader","router":"reader"}`})
	if err != nil || !slices.Equal(got, []string{"agenttemplate.api.kagent.dev/reader", "agenttemplate.api.kagent.dev/writer", "harness.api.kagent.dev/platform"}) {
		t.Fatal(got, err)
	}
	got, err = platformResources(nil)
	if err != nil || len(got) != 3 || !slices.Contains(got, "harness.api.kagent.dev/kfactory") {
		t.Fatal(got, err)
	}
	got, err = platformResources(map[string]string{"KFACTORY_AGENT_TEMPLATES": `{"author":"writer"}`,
		"KFACTORY_STEP_MODELS": `{"author":{"modelConfig":"kfactory-model-author","harness":"kfactory"},"reviewer":{"modelConfig":"kfactory-model-reviewer","harness":"kfactory-codex"}}`})
	if err != nil || slices.Contains(got, "modelconfig.api.kagent.dev/kfactory-model-author") ||
		!slices.Contains(got, "modelconfig.api.kagent.dev/kfactory-model-reviewer") || !slices.Contains(got, "harness.api.kagent.dev/kfactory-codex") {
		t.Fatal(got, err)
	}
	got, err = platformResources(map[string]string{"KFACTORY_MODEL_CONFIG": "platform-sonnet", "KFACTORY_SECURITY_MODEL_CONFIG": "platform-sonnet"})
	if err != nil || !slices.Equal(got, []string{"harness.api.kagent.dev/kfactory", "modelconfig.api.kagent.dev/platform-sonnet"}) {
		t.Fatal(got, err)
	}
	got, err = platformResources(map[string]string{"KFACTORY_GATE_APP_ID": "104"})
	if err != nil || !slices.Contains(got, "remotemcpserver.api.kagent.dev/kfactory-gate") {
		t.Fatal(got, err)
	}
	if _, err := platformResources(map[string]string{"KFACTORY_MODEL_CONFIG": "ns/model"}); err == nil {
		t.Fatal("accepted a namespaced ModelConfig")
	}
	if _, err := platformResources(map[string]string{"KFACTORY_STEP_MODELS": `[]`}); err == nil {
		t.Fatal("accepted a list")
	}
}
