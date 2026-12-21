package charttest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const placeholderCA = "# placeholder, not a CA"

// The example values set no substrate.caBundle.
var noCAValues = filepath.Join(chartDir, "values.example.yaml")

func substrateCA(t *testing.T, args ...string) string {
	t.Helper()
	out, stderr, ok := helmTemplate(t, args...)
	if !ok {
		t.Fatal(stderr)
	}
	return find(t, documents(out), "ConfigMap", "kfactory-substrate-ca")
}

// Argo CD renders like this: a placeholder here would leave the MCP server without a CA.
func TestOfflineRenderNeedsSubstrateCA(t *testing.T) {
	for _, args := range [][]string{nil, {"--is-upgrade"}} {
		out, stderr, ok := helmTemplate(t, append([]string{"-f", noCAValues}, args...)...)
		if ok {
			t.Fatalf("rendered without a CA %v:\n%s", args, find(t, documents(out), "ConfigMap", "kfactory-substrate-ca"))
		}
		for _, want := range []string{"substrate.caBundle is required", "Argo CD", "helm template", "servicedns.podcert.ate.dev:identity:primary-bundle", "substrate.allowPlaceholderCA=true"} {
			contains(t, stderr, want, "helm template")
		}
	}
}

func TestOfflineRenderWithSubstrateCA(t *testing.T) {
	const pem = "ca.crt: |\n    -----BEGIN CERTIFICATE-----\n    INVENTED-CA-FOR-TESTS\n    -----END CERTIFICATE-----\n"
	// The offline setting does not replace a CA that is set.
	for _, args := range [][]string{nil, {"--set", "substrate.allowPlaceholderCA=true"}} {
		cm := substrateCA(t, append([]string{"-f", valuesFile}, args...)...)
		contains(t, cm, pem, "CA")
		notContains(t, cm, placeholderCA, "CA")
	}
}

func TestPlaceholderCAIsOptIn(t *testing.T) {
	cm := substrateCA(t, "-f", noCAValues, "--set", "substrate.allowPlaceholderCA=true")
	contains(t, cm, "ca.crt: |\n    "+placeholderCA, "CA")
}

// With a cluster to read, the CA is copied from it whatever allowPlaceholderCA says. The API server
// is a fake that serves only what the chart looks up.
func TestClusterRenderCopiesSubstrateCA(t *testing.T) {
	helm(t)
	found := true
	mux := http.NewServeMux()
	serve := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		})
	}
	serve("/version", `{"major":"1","minor":"34","gitVersion":"v1.34.0"}`)
	serve("/api/v1", `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"v1","resources":[{"name":"namespaces","namespaced":false,"kind":"Namespace","verbs":["get"]}]}`)
	serve("/api/v1/namespaces/kube-system", `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system"}}`)
	// Which of the two versions the chart asks for depends on the Kubernetes version helm knows.
	for _, version := range []string{"v1", "v1beta1"} {
		base := "/apis/certificates.k8s.io/" + version
		serve(base, `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"certificates.k8s.io/`+version+`","resources":[{"name":"clustertrustbundles","namespaced":false,"kind":"ClusterTrustBundle","verbs":["get"]}]}`)
		mux.HandleFunc(base+"/clustertrustbundles/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if !found || !strings.HasSuffix(r.URL.Path, "/servicedns.podcert.ate.dev:identity:primary-bundle") {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
				return
			}
			fmt.Fprintf(w, `{"kind":"ClusterTrustBundle","apiVersion":"certificates.k8s.io/%s","metadata":{"name":"bundle"},"spec":{"trustBundle":"FROM-THE-CLUSTER\n"}}`, version)
		})
	}
	api := httptest.NewServer(mux)
	defer api.Close()
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfig, []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters: [{name: fake, cluster: {server: %q}}]
contexts: [{name: fake, context: {cluster: fake, user: fake}}]
users: [{name: fake, user: {}}]
current-context: fake
`, api.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", kubeconfig)
	for _, allow := range []string{"false", "true"} {
		args := []string{"-f", noCAValues, "--dry-run=server", "--set", "substrate.allowPlaceholderCA=" + allow}
		found = true
		contains(t, substrateCA(t, args...), "ca.crt: |\n    FROM-THE-CLUSTER\n", "CA with allowPlaceholderCA="+allow)
		found = false
		if _, stderr, ok := helmTemplate(t, args...); ok || !strings.Contains(stderr, "was not found. Is Agent Substrate installed?") {
			t.Errorf("allowPlaceholderCA=%s: a missing ClusterTrustBundle must fail, got ok=%v %s", allow, ok, stderr)
		}
	}
}
