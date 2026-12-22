// Package cluster watches one namespace's kfactory Agents, controller Deployments, published
// definitions and run records. It only reads.
package cluster

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/runs"
)

const (
	readTimeout = 10 * time.Second
	// inClusterContext names the pod's own service account when there is no kubeconfig.
	inClusterContext = "in-cluster"
)

var (
	agentsResource      = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}
	deploymentsResource = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	configMapsResource  = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
)

// Snapshot is the state of the watched namespace at one moment.
type Snapshot struct {
	Runs      []runs.Run
	RunsError string
	// Context is the kubeconfig context that was read.
	Context string
	State   State
	// Err is why the cluster could not be read; State is empty then.
	Err string
	// At is Unix seconds.
	At int64
}

func now() int64 { return time.Now().Unix() }

func objects(list *unstructured.UnstructuredList) []map[string]any {
	out := make([]map[string]any, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, item.Object)
	}
	return out
}

func readInstallations(ctx context.Context, client dynamic.Interface, namespace string) ([]map[string]any, []namespacedText, error) {
	deployments, err := client.Resource(deploymentsResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("listing Deployments: %w", err)
	}
	configMaps, err := client.Resource(configMapsResource).Namespace(namespace).List(ctx, metav1.ListOptions{FieldSelector: "metadata.name=" + definitionConfigMap})
	if err != nil {
		return nil, nil, fmt.Errorf("listing ConfigMaps: %w", err)
	}
	var definitions []namespacedText
	for _, c := range objects(configMaps) {
		// The field selector already asks for the name; a client that ignores it must not
		// pick up other ConfigMaps.
		if str(c, "metadata", "name") != definitionConfigMap {
			continue
		}
		ns := str(c, "metadata", "namespace")
		data, _ := get(c, "data").(map[string]any)
		for key, v := range data {
			text, ok := v.(string)
			if repo := definition.RepoOfKey(key); ns != "" && ok && repo != "" {
				definitions = append(definitions, namespacedText{ns, repo, text})
			}
		}
	}
	return objects(deployments), definitions, nil
}
