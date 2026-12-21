package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/paurosello/kfactory/internal/runs"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// WatchCluster streams the initial state and subsequent Agent changes. Re-listing
// after a disconnect also recovers from expired Kubernetes resource versions.
func WatchCluster(ctx context.Context, kubeconfig, wanted, namespace string, emit func(Snapshot)) {
	var client dynamic.Interface
	name := wanted
	for ctx.Err() == nil {
		var err error
		if client == nil {
			name, client, err = watchClient(kubeconfig, wanted)
		}
		if err == nil {
			err = streamCluster(ctx, client, namespace, func(s Snapshot) {
				s.Context, s.At = name, now()
				emit(s)
			})
		}
		if err != nil && ctx.Err() == nil {
			emit(Snapshot{Context: name, At: now(), Err: err.Error()})
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}
	}
}

// Pin the selected cluster for the lifetime of the server. A misspelled
// --context must never expose the user's current cluster instead.
func watchClient(path, name string) (string, dynamic.Interface, error) {
	if name == inClusterContext && path == "" {
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return name, nil, err
		}
		cfg.WarningHandler = rest.NoWarnings{}
		client, err := dynamic.NewForConfig(cfg)
		return name, client, err
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = path
	raw, err := rules.Load()
	if err != nil {
		return name, nil, err
	}
	var cfg *rest.Config
	switch {
	case len(raw.Contexts) == 0 && path == "" && name == "":
		name = inClusterContext
		cfg, err = rest.InClusterConfig()
	default:
		if name == "" {
			name = raw.CurrentContext
		}
		if name == "" || raw.Contexts[name] == nil {
			return name, nil, fmt.Errorf("unknown kubeconfig context %q", name)
		}
		cfg, err = clientcmd.NewNonInteractiveClientConfig(*raw, name, &clientcmd.ConfigOverrides{}, rules).ClientConfig()
	}
	if err != nil {
		return name, nil, err
	}
	cfg.WarningHandler = rest.NoWarnings{}
	client, err := dynamic.NewForConfig(cfg)
	return name, client, err
}

func streamCluster(ctx context.Context, client dynamic.Interface, namespace string, emit func(Snapshot)) error {
	listCtx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	resource := client.Resource(agentsResource).Namespace(namespace)
	opts := metav1.ListOptions{LabelSelector: appLabel}
	list, err := resource.List(listCtx, opts)
	if err != nil {
		return fmt.Errorf("listing Agents: %w", err)
	}
	deployments, definitions, err := readInstallations(listCtx, client, namespace)
	if err != nil {
		return err
	}
	records, version, runErr := runs.List(listCtx, client.Resource(runs.Resource).Namespace(namespace), appLabel)
	cancel()

	// Bound silent connections and refresh installations even in an idle cluster.
	watchCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	opts.ResourceVersion = list.GetResourceVersion()
	stream, err := resource.Watch(watchCtx, opts)
	if err != nil {
		return fmt.Errorf("watching Agents: %w", err)
	}
	defer stream.Stop()
	var changes <-chan watch.Event
	history := map[string]runs.Run{}
	warning := ""
	if runErr == nil {
		for _, run := range records {
			history[run.Name] = run
		}
		var runStream watch.Interface
		runStream, runErr = client.Resource(runs.Resource).Namespace(namespace).Watch(watchCtx, metav1.ListOptions{LabelSelector: appLabel, ResourceVersion: version})
		if runErr == nil {
			defer runStream.Stop()
			changes = runStream.ResultChan()
		}
	}
	if runErr != nil {
		warning = runWarning
	}
	agents := make(map[string]map[string]any, len(list.Items))
	for _, item := range list.Items {
		agents[item.GetNamespace()+"/"+item.GetName()] = item.Object
	}
	for {
		snap := Snapshot{Cluster: build(slices.Collect(maps.Values(agents)), deployments, definitions), RunsError: warning}
		snap.setRuns(slices.Collect(maps.Values(history)))
		emit(snap)
		select {
		case <-watchCtx.Done():
			return nil
		case event, open := <-changes:
			if watchCtx.Err() != nil {
				return nil
			}
			obj, ok := event.Object.(*unstructured.Unstructured)
			if !open || !ok || event.Type == watch.Error {
				changes, warning = nil, runWarning
				continue
			}
			switch event.Type {
			case watch.Deleted:
				delete(history, obj.GetName())
			case watch.Added, watch.Modified:
				run, err := runs.Decode(obj)
				if err != nil {
					warning = runWarning
					continue
				}
				history[run.Name] = run
			}
		case event, open := <-stream.ResultChan():
			if !open && watchCtx.Err() != nil {
				return nil
			}
			obj, ok := event.Object.(*unstructured.Unstructured)
			if !open || !ok || event.Type == watch.Error {
				return errors.New("Agent watch interrupted")
			}
			key := obj.GetNamespace() + "/" + obj.GetName()
			switch event.Type {
			case watch.Added, watch.Modified:
				agents[key] = obj.Object
			case watch.Deleted:
				delete(agents, key)
			}
		}
	}
}
