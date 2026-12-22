package charttest

import (
	"strings"
	"testing"
)

func TestWebDashboard(t *testing.T) {
	out, _ := rendered(t)
	if strings.Contains(out, "kfactory-web") {
		t.Fatal("default install includes the dashboard")
	}
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "web.enabled=true")
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	const name = "kfactory-web"
	find(t, docs, "ServiceAccount", name)
	role := find(t, docs, "Role", name)
	contains(t, role, `rules:
  - apiGroups: [api.kagent.dev]
    resources: [agents]
    verbs: [list, watch]
  - apiGroups: [apps]
    resources: [deployments]
    verbs: [list]
  - apiGroups: [""]
    resources: [configmaps]
    resourceNames: [kfactory-definition]
    verbs: [list]`, "namespace read-only rules")
	if strings.Contains(role, "secrets") || strings.Count(role, "verbs:") != 4 {
		t.Error("unexpected dashboard permission")
	}
	contains(t, role, `apiGroups: [kfactory.dev]
    resources: [kfactoryruns]
    verbs: [list, watch]`, "read-only run access")
	binding := find(t, docs, "RoleBinding", name)
	contains(t, binding, "kind: Role, name: kfactory-web", "web binding")
	contains(t, binding, "kind: ServiceAccount, name: kfactory-web, namespace: kfactory", "web binding")
	policy := find(t, docs, "NetworkPolicy", name)
	contains(t, policy, "podSelector: {matchLabels: {app: kfactory-web}}", "web isolation")
	contains(t, policy, "policyTypes: [Ingress]\n  ingress: []", "web isolation")
	deploy := find(t, docs, "Deployment", name)
	for _, item := range []string{"serviceAccountName: kfactory-web", "labels: {app: kfactory-web}", `image: "registry.example/kfactory:` + appVersion + `"`, `- web
            - --cluster-service
            - --namespace
            - "kfactory"
            - --port
            - "8080"`} {
		contains(t, deploy, item, "web deployment")
	}
	for _, item := range []string{"readinessProbe:", "ports:", "GH_TOKEN", "secretKeyRef", "--github-repo", "--kagent-url"} {
		if strings.Contains(deploy, item) {
			t.Errorf("unexpected %s in basic dashboard", item)
		}
	}
	for _, d := range docs {
		if (d.kind == "Service" || d.kind == "Gateway" || d.kind == "HTTPRoute" || d.kind == "Ingress") && strings.Contains(d.text, name) {
			t.Error("dashboard exposed by Service, gateway or ingress")
		}
	}
}

func TestWebOptions(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "web.enabled=true,web.kagentUrl=https://agents.example/ui")
	if !ok {
		t.Fatal(stderr)
	}
	deploy := find(t, documents(out), "Deployment", "kfactory-web")
	contains(t, deploy, `- --kagent-url
            - "https://agents.example/ui"`, "configured dashboard")
	if strings.Contains(deploy, "secretKeyRef") || strings.Contains(deploy, "GH_TOKEN") {
		t.Error("unexpected dashboard credentials")
	}
	if _, err, ok := helmTemplate(t, "-f", valuesFile, "--set", "web.enabled=true,web.kagentUrl=https://user:password@agents.example"); ok || !strings.Contains(err, "web.kagentUrl") {
		t.Errorf("expected a URL validation error, got %q", err)
	}
}

func TestRunTracking(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--include-crds")
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	crd := find(t, docs, "CustomResourceDefinition", "kfactoryruns.kfactory.dev")
	for _, text := range []string{"group: kfactory.dev", "scope: Namespaced", "kind: KFactoryRun", "name: v1alpha1", "status: {}", "jsonPath: .status.phase", "rule: self == oldSelf",
		"parent: {type: integer, minimum: 1}", "waitsFor: {type: array, maxItems: 100, items: {type: integer, minimum: 1}}"} {
		contains(t, crd, text, "run API")
	}
	ctl := find(t, docs, "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_RUNS_ENABLED", "true")
	wantEnv(t, ctl, "KFACTORY_RUNS_RETENTION_DAYS", "30")
	wantEnv(t, ctl, "KFACTORY_RUNS_INCLUDE_TITLES", "false")
	out, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set", "web.enabled=true,runs.enabled=false,runs.retentionDays=60,runs.includeTitles=true")
	if !ok {
		t.Fatal(stderr)
	}
	if strings.Contains(out, "kfactoryruns") {
		t.Error("unexpected run RBAC with tracking disabled")
	}
	ctl = find(t, documents(out), "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_RUNS_ENABLED", "false")
	wantEnv(t, ctl, "KFACTORY_RUNS_RETENTION_DAYS", "60")
	wantEnv(t, ctl, "KFACTORY_RUNS_INCLUDE_TITLES", "true")
	for _, arg := range []string{"retentionDays=0", "retentionDays=3651", "retentionDays=1.5", "includeTitles=invalid", "enabled=invalid"} {
		if _, err, ok := helmTemplate(t, "-f", valuesFile, "--set", "runs."+arg); ok || !strings.Contains(err, "runs.") {
			t.Errorf("expected a runs validation error for %s, got %q", arg, err)
		}
	}
}
