package controller

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// kubeClient (client-go) against an httptest server in the plain http:// mode: the methods, paths,
// patch types and bodies it sends, and its create-or-patch fallbacks.
// Not tested: the https:// in-cluster mode (rest.InClusterConfig) and a real API server.

type kubeReq struct {
	method, path, query, contentType string
	body                             map[string]any
}

type fakeAPI struct {
	mu     sync.Mutex
	reqs   []kubeReq
	answer func(r kubeReq) (int, string)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	req := kubeReq{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, contentType: r.Header.Get("Content-Type")}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req.body)
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	status, body := f.answer(req)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func statusBody(code int, reason, message string) string {
	return fmt.Sprintf(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"message":%q,"code":%d}`, reason, message, code)
}

func newFakeKube(t *testing.T, answer func(r kubeReq) (int, string)) (*kubeClient, *fakeAPI) {
	t.Helper()
	api := &fakeAPI{answer: answer}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	k, err := newKubeClient(&Config{Namespace: "kf", KubeAPI: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return k, api
}

const (
	secretsPath = "/api/v1/namespaces/kf/secrets"
	cmsPath     = "/api/v1/namespaces/kf/configmaps"
	agents      = "/apis/api.kagent.dev/v1alpha3/namespaces/kf/agents"
)

func TestKubeClient(t *testing.T) {
	t.Run("PutSecret patches, and creates on 404", func(t *testing.T) {
		k, api := newFakeKube(t, func(r kubeReq) (int, string) {
			if r.method == "PATCH" {
				return 404, statusBody(404, "NotFound", "secrets \"s\" not found")
			}
			return 201, `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"s"}}`
		})
		if err := k.PutSecret("s", map[string]string{"token": "abc"}); err != nil {
			t.Fatal(err)
		}
		if len(api.reqs) != 2 {
			t.Fatalf("%+v", api.reqs)
		}
		p, c := api.reqs[0], api.reqs[1]
		if p.method != "PATCH" || p.path != secretsPath+"/s" || p.contentType != "application/merge-patch+json" ||
			!reflect.DeepEqual(p.body, map[string]any{"data": map[string]any{"token": "YWJj"}}) {
			t.Errorf("patch %+v", p)
		}
		meta, _ := c.body["metadata"].(map[string]any)
		if c.method != "POST" || c.path != secretsPath || c.contentType != "application/json" || c.body["type"] != "Opaque" || meta["name"] != "s" ||
			!reflect.DeepEqual(meta["labels"], map[string]any{"app.kubernetes.io/name": "kfactory"}) ||
			!reflect.DeepEqual(c.body["data"], map[string]any{"token": "YWJj"}) {
			t.Errorf("create %+v", c)
		}
	})

	t.Run("PutSecret error names the Secret and the status", func(t *testing.T) {
		k, _ := newFakeKube(t, func(r kubeReq) (int, string) { return 403, statusBody(403, "Forbidden", "no") })
		err := k.PutSecret("s", map[string]string{"token": "abc"})
		if err == nil || err.Error() != "Secret s: Kubernetes answered 403: no" {
			t.Error(err)
		}
	})

	t.Run("PutConfigMap creates, and patches on 409", func(t *testing.T) {
		k, api := newFakeKube(t, func(r kubeReq) (int, string) {
			if r.method == "POST" {
				return 409, statusBody(409, "AlreadyExists", "exists")
			}
			return 200, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c"}}`
		})
		if err := k.PutConfigMap("c", map[string]string{"k": "v"}); err != nil {
			t.Fatal(err)
		}
		c, p := api.reqs[0], api.reqs[1]
		if c.method != "POST" || c.path != cmsPath || c.body["metadata"].(map[string]any)["name"] != "c" {
			t.Errorf("create %+v", c)
		}
		if p.method != "PATCH" || p.path != cmsPath+"/c" || p.contentType != "application/merge-patch+json" ||
			!reflect.DeepEqual(p.body, map[string]any{"data": map[string]any{"k": "v"}}) {
			t.Errorf("patch %+v", p)
		}
	})

	t.Run("GetConfigMap absent and present", func(t *testing.T) {
		k, _ := newFakeKube(t, func(r kubeReq) (int, string) {
			if strings.HasSuffix(r.path, "/missing") {
				return 404, statusBody(404, "NotFound", "not found")
			}
			return 200, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c"},"data":{"k":"v"}}`
		})
		if _, found, err := k.GetConfigMap("missing"); found || err != nil {
			t.Error(found, err)
		}
		if data, found, err := k.GetConfigMap("c"); !found || err != nil || data["k"] != "v" {
			t.Error(data, found, err)
		}
	})

	t.Run("Agents", func(t *testing.T) {
		k, api := newFakeKube(t, func(r kubeReq) (int, string) {
			switch {
			case r.method == "POST" && r.body["metadata"].(map[string]any)["name"] == "taken":
				return 409, statusBody(409, "AlreadyExists", "exists")
			case r.method == "DELETE":
				return 404, statusBody(404, "NotFound", "gone")
			case r.method == "GET":
				return 200, `{"apiVersion":"api.kagent.dev/v1alpha3","kind":"AgentList","metadata":{},"items":[{"apiVersion":"api.kagent.dev/v1alpha3","kind":"Agent","metadata":{"name":"a"}}]}`
			}
			return 200, `{"apiVersion":"api.kagent.dev/v1alpha3","kind":"Agent","metadata":{"name":"a"}}`
		})
		body := func(name string) map[string]any {
			return map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Agent", "metadata": map[string]any{"name": name}}
		}
		if ok, err := k.CreateAgent(body("a")); !ok || err != nil {
			t.Error(ok, err)
		}
		if ok, err := k.CreateAgent(body("taken")); ok || err != nil {
			t.Error("409 is false with no error:", ok, err)
		}
		if _, err := k.PatchAgent("a", map[string]any{"x": "1"}, map[string]any{"gone": nil}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := k.PatchAgent("a", nil, nil, map[string]any{"s": 1}); err != nil {
			t.Fatal(err)
		}
		list, err := k.ListAgents()
		if err != nil || len(list) != 1 {
			t.Error(list, err)
		}
		if err := k.DeleteAgent("a"); err != nil {
			t.Error("a 404 on delete is not an error:", err)
		}
		r := api.reqs
		if r[0].method != "POST" || r[0].path != agents {
			t.Errorf("create %+v", r[0])
		}
		want := map[string]any{"metadata": map[string]any{"labels": map[string]any{"x": "1"}, "annotations": map[string]any{"gone": nil}}}
		if r[2].method != "PATCH" || r[2].path != agents+"/a" || r[2].contentType != "application/merge-patch+json" || !reflect.DeepEqual(r[2].body, want) {
			t.Errorf("patch %+v", r[2])
		}
		if !reflect.DeepEqual(r[3].body, map[string]any{"metadata": map[string]any{}, "spec": map[string]any{"s": 1.0}}) {
			t.Errorf("spec patch %+v", r[3])
		}
		if r[4].method != "GET" || r[4].path != agents || r[4].query != "labelSelector=app.kubernetes.io%2Fname%3Dkfactory" {
			t.Errorf("list %+v", r[4])
		}
		if r[5].method != "DELETE" || r[5].path != agents+"/a" {
			t.Errorf("delete %+v", r[5])
		}
	})
}
