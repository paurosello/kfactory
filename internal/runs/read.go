package runs

import (
	"context"
	"encoding/json"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
)

// Decode deliberately drops arbitrary metadata before projection to consumers.
func Decode(item *unstructured.Unstructured) (Run, error) {
	var r Run
	data, err := json.Marshal(item.Object)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return Run{}, err
	}
	r.ObjectMeta = metav1.ObjectMeta{Name: r.Name, Namespace: r.Namespace, ResourceVersion: r.ResourceVersion, UID: r.UID, CreationTimestamp: r.CreationTimestamp}
	return r, nil
}

// List retrieves a consistent snapshot and the resource version for a following watch.
func List(ctx context.Context, resource dynamic.ResourceInterface, selector string) ([]Run, string, error) {
	opts := metav1.ListOptions{LabelSelector: selector, Limit: 250}
	var records []Run
	for {
		page, err := resource.List(ctx, opts)
		if err != nil {
			return nil, "", err
		}
		for i := range page.Items {
			r, err := Decode(&page.Items[i])
			if err != nil {
				return nil, "", err
			}
			records = append(records, r)
		}
		opts.Continue = page.GetContinue()
		if opts.Continue == "" {
			return records, page.GetResourceVersion(), nil
		}
	}
}
