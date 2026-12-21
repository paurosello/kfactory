package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

// The three reads, against client-go's fake dynamic client. The fake applies label selectors
// but not field selectors, so the test also checks what each list call asked for.

func unstructuredOf(apiVersion, kind string, o obj) *unstructured.Unstructured {
	o["apiVersion"] = apiVersion
	o["kind"] = kind
	return &unstructured.Unstructured{Object: o}
}

func TestListMakesTheThreeReadsAndNothingElse(t *testing.T) {
	var objects []runtime.Object
	for _, a := range fixtureAgents() {
		objects = append(objects, unstructuredOf("api.kagent.dev/v1alpha3", "Agent", a))
	}
	// Not a kfactory Agent: the label selector leaves it out.
	objects = append(objects, unstructuredOf("api.kagent.dev/v1alpha3", "Agent", obj{"metadata": obj{"name": "other", "namespace": "kfactory"}}))
	for _, d := range fixtureDeployments() {
		objects = append(objects, unstructuredOf("apps/v1", "Deployment", d))
	}
	objects = append(objects,
		unstructuredOf("v1", "ConfigMap", obj{"metadata": obj{"name": "kfactory-definition", "namespace": "kfactory"},
			"data": obj{"acme.shop.json": fixtureDefinition(), "notes": "not a definition"}}),
		unstructuredOf("v1", "ConfigMap", obj{"metadata": obj{"name": "something-else", "namespace": "kfactory-site"},
			"data": obj{"acme.site.json": "{}"}}),
	)
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)

	c, err := list(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Agents) != 6 || len(c.Repos) != 2 {
		t.Fatalf("agents %d repos %d", len(c.Agents), len(c.Repos))
	}
	if c.Repos[0].Definition == nil || c.Repos[0].Definition.Definition == nil || c.Repos[1].Definition != nil {
		t.Fatalf("definitions %+v %+v", c.Repos[0].Definition, c.Repos[1].Definition)
	}

	actions := client.Actions()
	if len(actions) != 3 {
		t.Fatalf("%d calls: %v", len(actions), actions)
	}
	want := []struct{ resource, labels, fields string }{
		{"agents", "app.kubernetes.io/name=kfactory", ""},
		{"deployments", "", ""},
		{"configmaps", "", "metadata.name=kfactory-definition"},
	}
	for i, a := range actions {
		l, ok := a.(k8stesting.ListAction)
		if !ok || a.GetVerb() != "list" || a.GetNamespace() != "" {
			t.Fatalf("call %d is %s in %q, not a list across all namespaces", i, a.GetVerb(), a.GetNamespace())
		}
		r := l.GetListRestrictions()
		if a.GetResource().Resource != want[i].resource || r.Labels.String() != want[i].labels || r.Fields.String() != want[i].fields {
			t.Fatalf("call %d: %s labels %q fields %q", i, a.GetResource().Resource, r.Labels.String(), r.Fields.String())
		}
	}
}

func TestAFailedListNamesWhatItWasReading(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		agentsResource: "AgentList", deploymentsResource: "DeploymentList", configMapsResource: "ConfigMapList",
	})
	client.PrependReactor("list", "agents", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, os.ErrDeadlineExceeded
	})
	_, err := list(context.Background(), client)
	if err == nil || !strings.HasPrefix(err.Error(), "listing Agents:") {
		t.Fatalf("err %v", err)
	}
}

// The kubeconfig handling, without a reachable cluster: the contexts are read and sorted, the
// wanted context wins over the current one, and a context with no server fails as an error
// snapshot rather than a panic.
func TestTheKubeconfigGivesTheContextsAndTheContextToRead(t *testing.T) {
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "config")
	text := `apiVersion: v1
kind: Config
current-context: b
clusters:
- name: down
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: b
  context: {cluster: down, user: u}
- name: a
  context: {cluster: down, user: u}
users:
- name: u
  user: {token: not-a-real-token}
`
	if err := os.WriteFile(kubeconfig, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newKubeReader(kubeconfig)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // no network: the read fails at once
	s := r.Read(ctx, "a")
	if strings.Join(s.Contexts, ",") != "a,b" || s.Context != "a" || s.Err == "" || !strings.Contains(s.Err, "context a") {
		t.Fatalf("snapshot %+v", s)
	}
	s = r.Read(ctx, "")
	if s.Context != "b" {
		t.Fatalf("current context: %+v", s)
	}
	s = r.Read(ctx, "missing")
	if s.Context != "b" {
		t.Fatalf("an unknown wanted context: %+v", s)
	}
}
