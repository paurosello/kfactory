package server

// The Kubernetes client (kube.go) against a local HTTP server standing in for the API server
// (plain http, as KFACTORY_KUBE_API allows): the request paths and query, paging through the
// continue token, a missing ConfigMap, and the text of an error status. Not run against a cluster.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestClientKube(t *testing.T) {
	var queries []string
	cmStatus := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/api.kagent.dev/v1alpha3/namespaces/kf/agents":
			q := r.URL.Query()
			queries = append(queries, q.Get("labelSelector")+" "+q.Get("limit")+" "+q.Get("continue"))
			if q.Get("continue") == "" {
				io.WriteString(w, `{"apiVersion":"api.kagent.dev/v1alpha3","kind":"AgentList","metadata":{"continue":"next"},
					"items":[{"apiVersion":"api.kagent.dev/v1alpha3","kind":"Agent","metadata":{"name":"a1"}}]}`)
			} else {
				io.WriteString(w, `{"apiVersion":"api.kagent.dev/v1alpha3","kind":"AgentList","metadata":{},
					"items":[{"apiVersion":"api.kagent.dev/v1alpha3","kind":"Agent","metadata":{"name":"a2"}}]}`)
			}
		case "/api/v1/namespaces/kf/configmaps/kfactory-definition":
			w.WriteHeader(cmStatus)
			switch cmStatus {
			case 200:
				io.WriteString(w, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"kfactory-definition"},"data":{"definition.json":"{}"}}`)
			default:
				io.WriteString(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","code":`+strconv.Itoa(cmStatus)+`}`)
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := testConfig()
	cfg.Namespace, cfg.KubeAPI = "kf", srv.URL
	k, err := newClientKube(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(cfg, &logger{}, k, nil, nil)
	if _, err := s.listAgents(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(queries, "|") != "app.kubernetes.io/name=kfactory 500 |app.kubernetes.io/name=kfactory 500 next" {
		t.Fatal(queries)
	}
	cm, found, err := k.DefinitionConfigMap(context.Background())
	if err != nil || !found || cm["data"].(map[string]any)["definition.json"] != "{}" {
		t.Fatalf("%v %v %v", cm, found, err)
	}
	cmStatus = 404
	if _, found, err := k.DefinitionConfigMap(context.Background()); found || err != nil {
		t.Fatalf("404: %v %v", found, err)
	}
	cmStatus = 403
	if _, _, err := k.DefinitionConfigMap(context.Background()); err == nil ||
		err.Error() != "Kubernetes answered 403 reading the ConfigMap kfactory-definition" {
		t.Fatalf("403: %v", err)
	}
}
