package cluster

import (
	"context"
	"os"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/paurosello/kfactory/internal/runs"
)

// The reads, against client-go's fake dynamic client. The fake applies label selectors
// but not field selectors, so the test also checks what each list call asked for.

func unstructuredOf(apiVersion, kind string, o obj) *unstructured.Unstructured {
	o["apiVersion"] = apiVersion
	o["kind"] = kind
	return &unstructured.Unstructured{Object: o}
}

func listKinds() map[schema.GroupVersionResource]string {
	return map[schema.GroupVersionResource]string{
		agentsResource: "AgentList", deploymentsResource: "DeploymentList",
		configMapsResource: "ConfigMapList", runs.Resource: "KFactoryRunList",
	}
}

func TestTheFirstSnapshotReadsOneNamespaceAndOnlyKfactoryObjects(t *testing.T) {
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
		unstructuredOf("v1", "ConfigMap", obj{"metadata": obj{"name": "something-else", "namespace": "kfactory"},
			"data": obj{"acme.other.json": "{}"}}),
	)
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(), objects...)

	// A client that ignores the field selector must not pick up the other ConfigMap.
	_, definitions, err := readInstallations(t.Context(), client, "kfactory")
	if err != nil || len(definitions) != 1 || definitions[0].Repo != "acme/shop" {
		t.Fatalf("definitions %+v, %v", definitions, err)
	}
	client.ClearActions()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got Snapshot
	if err := streamCluster(ctx, client, "kfactory", func(s Snapshot) {
		got = s
		cancel()
	}); err != nil {
		t.Fatal(err)
	}
	s := got.State
	// The other install is in another namespace.
	if len(s.Agents) != 6 || len(s.Repos) != 1 || s.Repos[0].Definition == nil {
		t.Fatalf("agents %d repos %+v", len(s.Agents), s.Repos)
	}

	selectors := map[string][2]string{
		"agents":       {appLabel, ""},
		"deployments":  {"", ""},
		"configmaps":   {"", "metadata.name=kfactory-definition"},
		"kfactoryruns": {appLabel, ""},
	}
	lists := 0
	for _, a := range client.Actions() {
		if a.GetNamespace() != "kfactory" || (a.GetVerb() != "list" && a.GetVerb() != "watch") {
			t.Fatalf("%s of %s in %q", a.GetVerb(), a.GetResource().Resource, a.GetNamespace())
		}
		l, ok := a.(k8stesting.ListAction)
		if !ok || a.GetVerb() != "list" {
			continue
		}
		lists++
		r := l.GetListRestrictions()
		want, known := selectors[a.GetResource().Resource]
		if !known || r.Labels.String() != want[0] || r.Fields.String() != want[1] {
			t.Fatalf("%s labels %q fields %q", a.GetResource().Resource, r.Labels.String(), r.Fields.String())
		}
	}
	if lists != len(selectors) {
		t.Fatalf("%d lists: %v", lists, client.Actions())
	}
}

func TestAFailedListNamesWhatItWasReading(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds())
	client.PrependReactor("list", "agents", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, os.ErrDeadlineExceeded
	})
	err := streamCluster(t.Context(), client, "kfactory", func(Snapshot) { t.Fatal("emitted a snapshot") })
	if err == nil || !strings.HasPrefix(err.Error(), "listing Agents:") {
		t.Fatalf("err %v", err)
	}
}
