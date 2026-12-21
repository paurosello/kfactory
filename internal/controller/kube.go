package controller

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Kube is what the controller asks of Kubernetes: Agents (api.kagent.dev/v1alpha3), the token
// Secrets and the definition ConfigMap, all in one namespace. An Agent is its JSON object as a
// map. kubeClient implements it with client-go; the tests use an
// in-memory fake.
type Kube interface {
	// PutSecret writes the keys in place (a merge patch); creates the Secret only if it does not exist.
	PutSecret(name string, data map[string]string) error
	// ListAgents lists the Agents labelled app.kubernetes.io/name=kfactory, in the API's order.
	ListAgents() ([]map[string]any, error)
	// CreateAgent returns false if an Agent of that name already exists.
	CreateAgent(body map[string]any) (bool, error)
	// PatchAgent is a merge patch of the Agent's labels and annotations (a nil value removes
	// that key) and, when given, of its spec. A merge patch replaces a list whole.
	PatchAgent(name string, labels, annotations map[string]any, spec map[string]any) (map[string]any, error)
	// GetConfigMap returns the ConfigMap's data, or nil and false when it does not exist.
	GetConfigMap(name string) (map[string]string, bool, error)
	// PutConfigMap creates the ConfigMap, or patches its keys when it already exists.
	PutConfigMap(name string, data map[string]string) error
	// DeleteAgent deletes an Agent; one that is already gone is no error.
	DeleteAgent(name string) error
	// GetHarness returns a Harness as its JSON object, or nil and false when it does not exist.
	GetHarness(name string) (map[string]any, bool, error)
	// CreateHarness returns false if a Harness of that name already exists.
	CreateHarness(body map[string]any) (bool, error)
}

var agentResource = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}
var harnessResource = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "harnesses"}

const kubeTimeout = 30 * time.Second

// kubeClient is Kube over client-go: the typed client for Secrets and ConfigMaps, the dynamic
// client for Agents. Not run against a cluster; the request shapes (merge patches, create on a
// 404 or patch on a 409) are checked against an httptest server (kube_test.go).
type kubeClient struct {
	parent  context.Context
	ns      string
	typed   kubernetes.Interface
	dynamic dynamic.Interface
}

// kubeConfig is the in-cluster configuration, with the API host taken from KFACTORY_KUBE_API
// when that is set. An http:// address gets no ServiceAccount token and no CA: neither is sent
// to a plain-HTTP API.
// Bodies are JSON, not the typed client's default protobuf.
func kubeConfig(c *Config) (*rest.Config, error) {
	cfg := &rest.Config{Host: c.KubeAPI}
	if strings.HasPrefix(c.KubeAPI, "https") {
		var err error
		if cfg, err = rest.InClusterConfig(); err != nil {
			return nil, err
		}
		if c.KubeAPISet {
			cfg.Host = c.KubeAPI
		}
	}
	cfg.ContentType = "application/json"
	cfg.AcceptContentTypes = "application/json"
	return cfg, nil
}

func newKubeClient(c *Config) (*kubeClient, error) {
	cfg, err := kubeConfig(c)
	if err != nil {
		return nil, err
	}
	typed, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &kubeClient{ns: c.Namespace, typed: typed, dynamic: dyn}, nil
}

// kubeError words a failed call: "<what>: Kubernetes answered <code>: <message>".
func kubeError(what string, err error) error {
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		s := status.Status()
		return transientIf(transientStatus(int(s.Code)),
			fmt.Errorf("%s: Kubernetes answered %d: %s", what, s.Code, truncate(s.Message, 300)))
	}
	return transientError{fmt.Errorf("%s: %w", what, err)} // no answer at all
}

func (k *kubeClient) ctx() (context.Context, context.CancelFunc) {
	parent := k.parent
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, kubeTimeout)
}

func (k *kubeClient) PutSecret(name string, data map[string]string) error {
	encoded := map[string]string{}
	raw := map[string][]byte{}
	for key, v := range data {
		encoded[key] = base64.StdEncoding.EncodeToString([]byte(v))
		raw[key] = []byte(v)
	}
	body, _ := json.Marshal(map[string]any{"data": encoded})
	c, cancel := k.ctx()
	defer cancel()
	secrets := k.typed.CoreV1().Secrets(k.ns)
	_, err := secrets.Patch(c, name, types.MergePatchType, body, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		_, err = secrets.Create(c, secret(name, k.ns, raw), metav1.CreateOptions{})
	}
	if err != nil {
		return kubeError("Secret "+name, err)
	}
	return nil
}

func (k *kubeClient) agents() dynamic.ResourceInterface {
	return k.dynamic.Resource(agentResource).Namespace(k.ns)
}

func (k *kubeClient) ListAgents() ([]map[string]any, error) {
	c, cancel := k.ctx()
	defer cancel()
	list, err := k.agents().List(c, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=kfactory"})
	if err != nil {
		return nil, kubeError("listing Agents", err)
	}
	out := make([]map[string]any, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, item.Object)
	}
	return out, nil
}

func (k *kubeClient) CreateAgent(body map[string]any) (bool, error) {
	c, cancel := k.ctx()
	defer cancel()
	_, err := k.agents().Create(c, &unstructured.Unstructured{Object: body}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return false, nil
	}
	if err != nil {
		name, _, _ := meta(body)
		return false, kubeError("creating Agent "+name, err)
	}
	return true, nil
}

// agentPatch is the merge patch body PatchAgent sends: metadata always, labels and annotations
// only when not empty, spec only when given.
func agentPatch(labels, annotations, spec map[string]any) []byte {
	m := map[string]any{}
	if len(labels) > 0 {
		m["labels"] = labels
	}
	if len(annotations) > 0 {
		m["annotations"] = annotations
	}
	body := map[string]any{"metadata": m}
	if len(spec) > 0 {
		body["spec"] = spec
	}
	raw, _ := json.Marshal(body)
	return raw
}

func (k *kubeClient) PatchAgent(name string, labels, annotations, spec map[string]any) (map[string]any, error) {
	c, cancel := k.ctx()
	defer cancel()
	obj, err := k.agents().Patch(c, name, types.MergePatchType, agentPatch(labels, annotations, spec), metav1.PatchOptions{})
	if err != nil {
		return nil, kubeError("patching Agent "+name, err)
	}
	return obj.Object, nil
}

func (k *kubeClient) GetConfigMap(name string) (map[string]string, bool, error) {
	c, cancel := k.ctx()
	defer cancel()
	cm, err := k.typed.CoreV1().ConfigMaps(k.ns).Get(c, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, kubeError("reading ConfigMap "+name, err)
	}
	if cm.Data == nil {
		return map[string]string{}, true, nil
	}
	return cm.Data, true, nil
}

func (k *kubeClient) PutConfigMap(name string, data map[string]string) error {
	c, cancel := k.ctx()
	defer cancel()
	cms := k.typed.CoreV1().ConfigMaps(k.ns)
	_, err := cms.Create(c, configMap(name, k.ns, data), metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		body, _ := json.Marshal(map[string]any{"data": data})
		_, err = cms.Patch(c, name, types.MergePatchType, body, metav1.PatchOptions{})
	}
	if err != nil {
		return kubeError("ConfigMap "+name, err)
	}
	return nil
}

func (k *kubeClient) DeleteAgent(name string) error {
	c, cancel := k.ctx()
	defer cancel()
	err := k.agents().Delete(c, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return kubeError("deleting Agent "+name, err)
	}
	return nil
}

func kfactoryLabels() map[string]string {
	return map[string]string{"app.kubernetes.io/name": "kfactory"}
}

// secret is the Secret PutSecret creates when the patch finds none. Data holds the raw bytes:
// client-go encodes them as base64 itself.
func secret(name, ns string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: kfactoryLabels()},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}
}

func configMap(name, ns string, data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: kfactoryLabels()},
		Data:       data,
	}
}

func (k *kubeClient) GetHarness(name string) (map[string]any, bool, error) {
	c, cancel := k.ctx()
	defer cancel()
	obj, err := k.dynamic.Resource(harnessResource).Namespace(k.ns).Get(c, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, kubeError("reading Harness "+name, err)
	}
	return obj.Object, true, nil
}

func (k *kubeClient) CreateHarness(body map[string]any) (bool, error) {
	c, cancel := k.ctx()
	defer cancel()
	_, err := k.dynamic.Resource(harnessResource).Namespace(k.ns).Create(c, &unstructured.Unstructured{Object: body}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return false, nil
	}
	if err != nil {
		name, _, _ := meta(body)
		return false, kubeError("creating Harness "+name, err)
	}
	return true, nil
}
