package tui

// Reads the cluster: list calls, nothing else. The UI never writes to the cluster.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/klog/v2"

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

// Snapshot is one read of the kubeconfig and, when it names a usable context, of that cluster.
type Snapshot struct {
	Runs      []runs.Run
	RunsError string
	Contexts  []string
	// Context is the context this snapshot was read from ("" when none could be used).
	Context string
	Cluster Cluster
	// Err is why the cluster could not be read; Cluster is empty then.
	Err string
	// At is Unix seconds when the read finished.
	At int64
}

// Reader reads a snapshot. wanted is the context to read; when it is empty or not in the
// kubeconfig, the kubeconfig's current context is read.
type Reader interface {
	Read(ctx context.Context, wanted string) Snapshot
}

// kubeReader reads through client-go: the kubeconfig found by the usual loading rules
// (KUBECONFIG, ~/.kube/config, or an explicit path), else the pod's in-cluster config.
type kubeReader struct {
	kubeconfig string
}

func newKubeReader(kubeconfig string) *kubeReader {
	// client-go logs to stderr, which would draw over the terminal UI.
	klog.SetLogger(logr.Discard())
	return &kubeReader{kubeconfig: kubeconfig}
}

func now() int64 { return time.Now().Unix() }

func (k *kubeReader) Read(ctx context.Context, wanted string) (snap Snapshot) {
	// A panic in the client must reach the UI as an error, not leave it loading.
	defer func() {
		if r := recover(); r != nil {
			snap = Snapshot{Context: wanted, Err: fmt.Sprintf("the cluster reader stopped unexpectedly: %v", r), At: now()}
		}
	}()
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = k.kubeconfig
	raw, err := rules.Load()
	if err != nil {
		return Snapshot{Err: fmt.Sprintf("kubeconfig: %v", err), At: now()}
	}
	if len(raw.Contexts) == 0 && k.kubeconfig == "" {
		// No kubeconfig at all: running in a pod, perhaps.
		config, err := rest.InClusterConfig()
		if err != nil {
			return Snapshot{Err: "no kubeconfig found and not running in a pod: " + err.Error(), At: now()}
		}
		snap := Snapshot{Contexts: []string{inClusterContext}, Context: inClusterContext}
		err = snap.listWith(ctx, config)
		if err != nil {
			snap.Err = err.Error()
		}
		snap.At = now()
		return snap
	}
	contexts := make([]string, 0, len(raw.Contexts))
	for name := range raw.Contexts {
		contexts = append(contexts, name)
	}
	sort.Strings(contexts)
	snap = Snapshot{Contexts: contexts}
	switch {
	case wanted != "" && raw.Contexts[wanted] != nil:
		snap.Context = wanted
	case raw.Contexts[raw.CurrentContext] != nil:
		snap.Context = raw.CurrentContext
	default:
		snap.Err = "the kubeconfig has no current context; choose one"
		snap.At = now()
		return snap
	}
	config, err := clientcmd.NewNonInteractiveClientConfig(*raw, snap.Context, &clientcmd.ConfigOverrides{}, rules).ClientConfig()
	if err != nil {
		snap.Err = fmt.Sprintf("context %s: %v", snap.Context, err)
		snap.At = now()
		return snap
	}
	err = snap.listWith(ctx, config)
	if err != nil {
		snap.Err = fmt.Sprintf("context %s: %v", snap.Context, err)
	}
	snap.At = now()
	return snap
}

func (snap *Snapshot) listWith(ctx context.Context, config *rest.Config) error {
	config = rest.CopyConfig(config)
	config.Timeout = readTimeout
	config.WarningHandler = rest.NoWarnings{}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	snap.Cluster, err = list(ctx, client)
	if err != nil {
		return err
	}
	history, _, err := runs.List(ctx, client.Resource(runs.Resource).Namespace(metav1.NamespaceAll), appLabel)
	if err != nil {
		snap.RunsError = runWarning
		return nil
	}
	snap.setRuns(history)
	return nil
}

// list makes the three reads, across all namespaces.
func list(ctx context.Context, client dynamic.Interface) (Cluster, error) {
	agents, err := client.Resource(agentsResource).List(ctx, metav1.ListOptions{LabelSelector: appLabel})
	if err != nil {
		return Cluster{}, fmt.Errorf("listing Agents: %w", err)
	}
	deployments, definitions, err := readInstallations(ctx, client, metav1.NamespaceAll)
	if err != nil {
		return Cluster{}, err
	}
	return build(objects(agents), deployments, definitions), nil
}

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
