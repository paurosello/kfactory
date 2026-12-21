package charttest

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRegistrations(t *testing.T) {
	dir := filepath.Join(chart(t), "..", "kfactory-platform")
	render := func(args ...string) (string, error) {
		cmd := exec.Command(helm(t), append([]string{"template", "platform", dir, "-n", "argocd", "-f", filepath.Join(dir, "values.example.yaml")}, args...)...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := render()
	if err != nil {
		t.Fatal(out)
	}
	decoder := yaml.NewDecoder(strings.NewReader(out))
	seen := map[string]bool{}
	for {
		var app struct {
			Kind string
			Spec struct {
				Destination struct{ Namespace string }
				Source      struct {
					Helm struct {
						SkipCRDs bool           `yaml:"skipCrds"`
						Values   map[string]any `yaml:"valuesObject"`
					}
				}
			}
		}
		if err := decoder.Decode(&app); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		ns := app.Spec.Destination.Namespace
		if !app.Spec.Source.Helm.SkipCRDs || app.Kind != "Application" || seen[ns] {
			t.Fatal(out)
		}
		seen[ns] = true
		b, err := yaml.Marshal(app.Spec.Source.Helm.Values)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "values.yaml")
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		text, stderr, ok := helmTemplate(t, "-f", path)
		if !ok {
			t.Fatal(stderr)
		}
		for _, want := range []string{"example-org/" + strings.TrimPrefix(ns, "factory-"), `KFACTORY_HARNESS_NAME, value: "platform-claude"`, `KFACTORY_ISSUE_WORKERS, value: "2"`, "platform-security"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %s", ns, want)
			}
		}
		for _, kind := range []string{"AgentTemplate", "Harness", "ModelConfig", "WorkerPool"} {
			if len(namesOf(documents(text), kind)) > 0 {
				t.Errorf("platform owns %s", kind)
			}
		}
	}
	if !seen["factory-orders"] || !seen["factory-storefront"] {
		t.Fatal(seen)
	}
	for _, value := range []string{"repositories.factory-orders.profile=unknown", "repositories.factory-orders.repository=example-org/Storefront"} {
		if _, err := render("--set", value); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
}

func TestInvalidPlatformSettings(t *testing.T) {
	for _, setting := range []string{"createModels=false", "controller.issueWorkers=0", "controller.agentTemplates.review=x", "controller.agentTemplates.author=ns/name"} {
		if _, _, ok := helmTemplate(t, "-f", valuesFile, "--set", setting); ok {
			t.Errorf("accepted %s", setting)
		}
	}
}
