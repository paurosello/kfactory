package controller

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/paurosello/kfactory/internal/runs"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

// RunStore is separate from factory actions. The next reconciliation lists
// fresh versions before retrying a conflicting write.
type RunStore interface {
	ListRuns(repo string) ([]runs.Run, error)
	CreateRun(run runs.Run) (runs.Run, error)
	UpdateRunStatus(run runs.Run) (runs.Run, error)
	DeleteRun(run runs.Run) error
}

var _ RunStore = (*kubeClient)(nil)

func (k *kubeClient) runResource() dynamic.ResourceInterface {
	return k.dynamic.Resource(runs.Resource).Namespace(k.ns)
}

func (k *kubeClient) ListRuns(repo string) ([]runs.Run, error) {
	ctx, cancel := k.ctx()
	defer cancel()
	records, _, err := runs.List(ctx, k.runResource(), lName+"=kfactory,"+lRepo+"="+repoKey(repo))
	if err != nil {
		return nil, kubeError("listing KFactoryRuns", err)
	}
	result := records[:0]
	for _, record := range records {
		if record.Spec.Repository == repo {
			result = append(result, record)
		}
	}
	return result, nil
}

func (k *kubeClient) CreateRun(run runs.Run) (runs.Run, error) {
	ctx, cancel := k.ctx()
	defer cancel()
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": runs.Resource.GroupVersion().String(), "kind": "KFactoryRun",
		"spec": map[string]any{"repository": run.Spec.Repository, "issue": int64(run.Spec.Issue)},
	}}
	obj.SetNamespace(k.ns)
	obj.SetName(run.Name)
	obj.SetLabels(map[string]string{lName: "kfactory", lRepo: repoKey(run.Spec.Repository), lIssue: strconv.Itoa(run.Spec.Issue)})
	created, err := k.runResource().Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		return runs.Run{}, kubeError("creating KFactoryRun", err)
	}
	return runs.Decode(created)
}

func (k *kubeClient) UpdateRunStatus(run runs.Run) (runs.Run, error) {
	if run.ResourceVersion == "" {
		return runs.Run{}, fmt.Errorf("missing KFactoryRun resource version")
	}
	// Replace the entire status, including maps, to discard superseded head evidence.
	body, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/resourceVersion", "value": run.ResourceVersion},
		{"op": "add", "path": "/status", "value": run.Status},
	})
	if err != nil {
		return runs.Run{}, err
	}
	ctx, cancel := k.ctx()
	defer cancel()
	updated, err := k.runResource().Patch(ctx, run.Name, types.JSONPatchType, body, metav1.PatchOptions{}, "status")
	if err != nil {
		return runs.Run{}, kubeError("patching KFactoryRun status", err)
	}
	return runs.Decode(updated)
}

func (k *kubeClient) DeleteRun(run runs.Run) error {
	if run.ResourceVersion == "" || run.UID == "" {
		return fmt.Errorf("missing KFactoryRun deletion preconditions")
	}
	ctx, cancel := k.ctx()
	defer cancel()
	err := k.runResource().Delete(ctx, run.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &run.UID, ResourceVersion: &run.ResourceVersion}})
	if err != nil && !apierrors.IsNotFound(err) {
		return kubeError("deleting KFactoryRun", err)
	}
	return nil
}
