package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/apis/kfactory.dev/v1alpha1/namespaces/shop/kfactoryruns":
			http.NotFound(w, r)
		case "/apis/apps/v1/namespaces/shop/deployments":
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`)
		case "/api/v1/namespaces/shop/configmaps":
			if q.Get("fieldSelector") != "metadata.name=kfactory-definition" {
				t.Errorf("missing ConfigMap selector: %v", q)
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMapList","items":[]}`)
		case "/apis/api.kagent.dev/v1alpha3/namespaces/shop/agents":
			if q.Get("labelSelector") != appLabel {
				t.Errorf("missing Agent selector: %v", q)
			}
			if q.Get("watch") != "true" {
				fmt.Fprint(w, `{"apiVersion":"api.kagent.dev/v1alpha3","kind":"AgentList","metadata":{"resourceVersion":"123"},"items":[]}`)
				return
			}
			if q.Get("resourceVersion") != "123" {
				t.Errorf("wrong resourceVersion: %v", q)
			}
			for i, event := range []string{"ADDED", "MODIFIED", "DELETED"} {
				fmt.Fprintf(w, `{"type":"%s","object":{"apiVersion":"api.kagent.dev/v1alpha3","kind":"Agent","metadata":{"name":"one","namespace":"shop","annotations":{"kfactory.dev/phase":"step%d"}}}}`+"\n", event, i)
			}
			fmt.Fprint(w, `{"type":"ERROR","object":{"apiVersion":"v1","kind":"Status","code":410,"reason":"Expired"}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: test
clusters:
- name: local
  cluster: {server: %s}
contexts:
- name: test
  context: {cluster: local}
`, server.URL)
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watchClient(path, "missing"); err == nil {
		t.Fatal("unknown context silently fell back to current")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var got []string
	Watch(ctx, path, "", "shop", func(s Snapshot) {
		if s.Context != "test" || s.At == 0 {
			t.Fatalf("bad snapshot %+v", s)
		}
		switch {
		case s.Err != "":
			got = append(got, "interrupted")
			cancel()
		case s.RunsError == "":
			t.Fatal("missing CRD not reported")
		case len(s.State.Agents) == 0:
			got = append(got, "empty")
		default:
			got = append(got, s.State.Agents[0].Phase)
		}
	})
	if !slices.Equal(got, []string{"empty", "step0", "step1", "empty", "interrupted"}) {
		t.Fatalf("events: %v", got)
	}
}

// The kubeconfig handling, without a reachable cluster: the wanted context wins over the current
// one, and neither a misspelled context nor a missing current one falls back to another.
func TestTheKubeconfigGivesTheContextToWatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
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
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for wanted, want := range map[string]string{"a": "a", "": "b"} {
		if name, client, err := watchClient(path, wanted); err != nil || client == nil || name != want {
			t.Fatalf("watchClient(%q) = %q, %v", wanted, name, err)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Replace(text, "current-context: b\n", "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watchClient(path, ""); err == nil {
		t.Fatal("chose a context with no current one")
	}
}
