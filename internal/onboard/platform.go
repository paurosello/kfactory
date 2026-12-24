package onboard

import (
	"github.com/paurosello/kfactory/internal/definition"

	"encoding/json"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Inspect names from the installed controller. Never fetch the contents of credential Secrets.
func (o options) platformChecks(add func(string, string)) {
	data, err := o.command("kubectl", "--namespace", o.namespace, "get", "deployment/kfactory-controller", "-o", "json")
	if err != nil {
		add("error", err.Error())
		return
	}
	var dep appsv1.Deployment
	if err := json.Unmarshal(data, &dep); err != nil {
		add("error", "cannot decode controller deployment")
		return
	}
	env := controllerEnv(dep)
	repos, err := definition.ParseRepos(env["KFACTORY_REPOS"])
	if err != nil {
		add("error", "controller has no repository")
		return
	}
	if o.repo != "" && !slices.ContainsFunc(repos, func(r string) bool { return strings.EqualFold(r, o.repo) }) {
		add("error", "controller does not watch this repository")
	}
	for _, app := range []string{"AUTHOR", "REVIEWER", "MERGER"} {
		if env["KFACTORY_"+app+"_APP_ID"] == "" {
			add("error", "missing "+app+" App ID")
		}
	}
	if env["KFACTORY_GATE_APP_ID"] == "" {
		add("ok", "no gate App: the gate comments as the author App")
	}
	resources, err := platformResources(env)
	if err != nil {
		add("error", err.Error())
		return
	}
	for _, resource := range resources {
		if _, err := o.command("kubectl", "--namespace", o.namespace, "get", resource, "-o", "name"); err != nil {
			add("error", resource+": "+err.Error())
		} else {
			add("ok", resource+" present")
		}
	}
}

func controllerEnv(dep appsv1.Deployment) map[string]string {
	env := map[string]string{}
	for _, container := range dep.Spec.Template.Spec.Containers {
		if container.Name == "controller" {
			for _, v := range container.Env {
				env[v.Name] = v.Value
			}
		}
	}
	return env
}

func platformResources(env map[string]string) ([]string, error) {
	harness := env["KFACTORY_HARNESS_NAME"]
	if harness == "" {
		harness = "kfactory"
	}
	var refs map[string]string
	if raw := env["KFACTORY_AGENT_TEMPLATES"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &refs); err != nil || refs == nil {
			return nil, fmt.Errorf("invalid KFACTORY_AGENT_TEMPLATES")
		}
	}
	resources := []string{"harness.api.kagent.dev/" + harness}
	if env["KFACTORY_GATE_APP_ID"] != "" {
		resources = append(resources, "remotemcpserver.api.kagent.dev/kfactory-gate")
	}
	for _, name := range refs {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return nil, fmt.Errorf("invalid AgentTemplate name %q", name)
		}
		resources = append(resources, "agenttemplate.api.kagent.dev/"+name)
	}
	for _, kind := range []string{"gate", "author", "router", "reviewer"} {
		if refs[kind] == "" {
			for _, m := range [][2]string{{"KFACTORY_MODEL_CONFIG", "kfactory-model"}, {"KFACTORY_SECURITY_MODEL_CONFIG", "kfactory-security-model"}} {
				name := env[m[0]]
				if name == "" {
					name = m[1]
				}
				if len(validation.IsDNS1123Subdomain(name)) != 0 {
					return nil, fmt.Errorf("invalid %s %q", m[0], name)
				}
				resources = append(resources, "modelconfig.api.kagent.dev/"+name)
			}
			break
		}
	}
	if raw := env["KFACTORY_STEP_MODELS"]; raw != "" {
		var steps map[string]struct{ ModelConfig, Harness string }
		if err := json.Unmarshal([]byte(raw), &steps); err != nil || steps == nil {
			return nil, fmt.Errorf("invalid KFACTORY_STEP_MODELS")
		}
		for key, step := range steps {
			if refs[key] != "" { // a bound AgentTemplate supplies the model
				continue
			}
			if len(validation.IsDNS1123Subdomain(step.ModelConfig)) != 0 || (step.Harness != "" && len(validation.IsDNS1123Subdomain(step.Harness)) != 0) {
				return nil, fmt.Errorf("invalid step model for %s", key)
			}
			resources = append(resources, "modelconfig.api.kagent.dev/"+step.ModelConfig)
			if step.Harness != "" {
				resources = append(resources, "harness.api.kagent.dev/"+step.Harness)
			}
		}
	}
	slices.Sort(resources)
	return slices.Compact(resources), nil
}
