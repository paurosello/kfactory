package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWatchCluster(t *testing.T) {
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
	WatchCluster(ctx, path, "", "shop", func(s Snapshot) {
		if s.Context != "test" || s.At == 0 {
			t.Fatalf("bad snapshot %+v", s)
		}
		switch {
		case s.Err != "":
			got = append(got, "interrupted")
			cancel()
		case s.RunsError == "":
			t.Fatal("missing CRD not reported")
		case len(s.Cluster.Agents) == 0:
			got = append(got, "empty")
		default:
			got = append(got, s.Cluster.Agents[0].Phase)
		}
	})
	if !slices.Equal(got, []string{"empty", "step0", "step1", "empty", "interrupted"}) {
		t.Fatalf("events: %v", got)
	}
}
