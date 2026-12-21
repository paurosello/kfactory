package charttest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"gopkg.in/yaml.v3"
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

// discovery is what an API server that knows kinds (apiVersion to kinds) answers, by path.
func discovery(kinds map[string]map[string]bool) map[string]any {
	groups := map[string][]any{}
	out := map[string]any{"/version": map[string]any{"major": "1", "minor": "34", "gitVersion": "v1.34.0"},
		"/api": map[string]any{"kind": "APIVersions", "versions": []string{"v1"}}}
	for apiVersion, names := range kinds {
		path := "/api/v1"
		if group, version, ok := strings.Cut(apiVersion, "/"); ok {
			path = "/apis/" + apiVersion
			groups[group] = append(groups[group], map[string]any{"groupVersion": apiVersion, "version": version})
		}
		var resources []any
		for kind := range names {
			resources = append(resources, map[string]any{"name": strings.ToLower(kind) + "s", "kind": kind,
				"namespaced": kind != "Namespace" && kind != "ClusterTrustBundle", "verbs": []string{"get"}})
		}
		out[path] = map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": apiVersion, "resources": resources}
	}
	var list []any
	for group, versions := range groups {
		list = append(list, map[string]any{"name": group, "versions": versions, "preferredVersion": versions[0]})
	}
	out["/apis"] = map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": list}
	return out
}

// With a cluster to read, the CA is copied from it whatever allowPlaceholderCA says. The API server
// is a fake that has the kinds the chart renders, as Helm 4 requires, and the objects it looks up.
func TestClusterRenderCopiesSubstrateCA(t *testing.T) {
	rendered, stderr, ok := helmTemplate(t, "-f", noCAValues, "--set", "substrate.allowPlaceholderCA=true")
	if !ok {
		t.Fatal(stderr)
	}
	// Which version of ClusterTrustBundle the chart asks for depends on what the cluster serves.
	kinds := map[string]map[string]bool{"v1": {"Namespace": true},
		"certificates.k8s.io/v1": {"ClusterTrustBundle": true}, "certificates.k8s.io/v1beta1": {"ClusterTrustBundle": true}}
	for _, doc := range strings.Split(rendered, "\n---") {
		var object struct {
			APIVersion string `yaml:"apiVersion"`
			Kind       string
		}
		if err := yaml.Unmarshal([]byte(doc), &object); err != nil {
			t.Fatal(err)
		}
		if object.Kind == "" {
			continue
		}
		if kinds[object.APIVersion] == nil {
			kinds[object.APIVersion] = map[string]bool{}
		}
		kinds[object.APIVersion][object.Kind] = true
	}
	var found atomic.Bool // the server reads it in its own goroutines
	objects := discovery(kinds)
	objects["/api/v1/namespaces/kube-system"] = map[string]any{"kind": "Namespace", "apiVersion": "v1", "metadata": map[string]any{"name": "kube-system"}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		answer, ok := objects[r.URL.Path]
		if version, name, isBundle := strings.Cut(strings.TrimPrefix(r.URL.Path, "/apis/certificates.k8s.io/"), "/clustertrustbundles/"); isBundle {
			ok = found.Load() && name == "servicedns.podcert.ate.dev:identity:primary-bundle"
			answer = map[string]any{"kind": "ClusterTrustBundle", "apiVersion": "certificates.k8s.io/" + version,
				"metadata": map[string]any{"name": name}, "spec": map[string]any{"trustBundle": "FROM-THE-CLUSTER\n"}}
		}
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			answer = map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404}
		}
		_ = json.NewEncoder(w).Encode(answer)
	})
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
		// Helm 4 checks a server dry run against the cluster's schemas, which the fake has not.
		args := []string{"-f", noCAValues, "--dry-run=server", "--disable-openapi-validation", "--set", "substrate.allowPlaceholderCA=" + allow}
		found.Store(true)
		contains(t, substrateCA(t, args...), "ca.crt: |\n    FROM-THE-CLUSTER\n", "CA with allowPlaceholderCA="+allow)
		found.Store(false)
		if _, stderr, ok := helmTemplate(t, args...); ok || !strings.Contains(stderr, "was not found. Is Agent Substrate installed?") {
			t.Errorf("allowPlaceholderCA=%s: a missing ClusterTrustBundle must fail, got ok=%v %s", allow, ok, stderr)
		}
	}
}
