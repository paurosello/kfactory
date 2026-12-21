package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/definition"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// Kube is all the server reads from Kubernetes: a page of kfactory Agents in its namespace, and
// the one ConfigMap kfactory-definition. RBAC needed: list Agents, get that ConfigMap (no watch).
type Kube interface {
	// ListAgents lists one page of Agents with the label selector; next is the continue token.
	ListAgents(ctx context.Context, selector string, limit int64, cont string) (items []map[string]any, next string, err error)
	// DefinitionConfigMap is the ConfigMap kfactory-definition as JSON, or found false for a 404.
	DefinitionConfigMap(ctx context.Context) (cm map[string]any, found bool, err error)
}

// kubeError is an error status from Kubernetes ("Kubernetes answered 403 listing Agents"); any
// other failure (Kubernetes unreachable) is logged by its kind only.
type kubeError struct{ msg string }

func (e *kubeError) Error() string { return e.msg }

const (
	saDir = "/var/run/secrets/kubernetes.io/serviceaccount"
)

var (
	agentsGVR     = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}
	configMapsGVR = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
)

type clientKube struct {
	dyn       dynamic.Interface
	namespace string
}

// newClientKube talks to KFACTORY_KUBE_API with the pod's service account token and CA when the
// URL is https (the token file is read again as the kubelet rotates it), and with nothing for an
// http URL. Client-side rate limiting is off: the server lists at most once a
// second. Not run against a cluster.
func newClientKube(cfg Config) (*clientKube, error) {
	rc := &rest.Config{Host: cfg.KubeAPI, Timeout: 10 * time.Second, QPS: -1}
	if strings.HasPrefix(cfg.KubeAPI, "https") {
		rc.BearerTokenFile = saDir + "/token"
		rc.TLSClientConfig.CAFile = saDir + "/ca.crt"
	}
	dyn, err := dynamic.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	return &clientKube{dyn: dyn, namespace: cfg.Namespace}, nil
}

func statusError(err error, what string) error {
	if s, isStatus := err.(apierrors.APIStatus); isStatus && s.Status().Code != 0 {
		return &kubeError{fmt.Sprintf("Kubernetes answered %d %s", s.Status().Code, what)}
	}
	return err
}

func (k *clientKube) ListAgents(ctx context.Context, selector string, limit int64, cont string) ([]map[string]any, string, error) {
	list, err := k.dyn.Resource(agentsGVR).Namespace(k.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector, Limit: limit, Continue: cont})
	if err != nil {
		return nil, "", statusError(err, "listing Agents")
	}
	items := make([]map[string]any, 0, len(list.Items))
	for _, it := range list.Items {
		items = append(items, it.Object)
	}
	return items, list.GetContinue(), nil
}

func (k *clientKube) DefinitionConfigMap(ctx context.Context) (map[string]any, bool, error) {
	cm, err := k.dyn.Resource(configMapsGVR).Namespace(k.namespace).Get(ctx, definition.ConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, statusError(err, "reading the ConfigMap kfactory-definition")
	}
	return cm.Object, true, nil
}
