package runs

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestListPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/apis/kfactory.dev/v1alpha1/namespaces/shop/kfactoryruns" || q.Get("limit") != "250" || q.Get("labelSelector") != "test=yes" {
			t.Errorf("unexpected request %s", r.URL)
		}
		name, next := "first", "next"
		if q.Get("continue") == "next" {
			name, next = "second", ""
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"apiVersion":"kfactory.dev/v1alpha1","kind":"KFactoryRunList","metadata":{"resourceVersion":"42","continue":%q},"items":[{"metadata":{"name":%q,"annotations":{"private":"omit"}},"spec":{"repository":"example/shop","issue":5}}]}`, next, name)
	}))
	defer srv.Close()
	client, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	rows, rv, err := List(t.Context(), client.Resource(Resource).Namespace("shop"), "test=yes")
	if err != nil || rv != "42" || len(rows) != 2 || rows[1].Name != "second" || rows[0].Annotations != nil {
		t.Fatalf("rows %+v, version %q, err %v", rows, rv, err)
	}
}
