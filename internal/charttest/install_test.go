package charttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use real client rendering and fake every call that could reach a cluster.
func TestInstallScript(t *testing.T) {
	realHelm := helm(t)
	dir := t.TempDir()
	writeCommand := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -eu\necho \"$*\" >>\"$CALLS\"\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeCommand("helm", `
case "$1" in
  lint) exec "$HELM_BIN" "$@" ;;
  template)
    case "$*" in
      # No cluster here: stand in for the CA the server render copies from it.
      *--dry-run=server*) exec "$HELM_BIN" template "$2" "$3" "$4" "$5" "$6" "$7" --set substrate.caBundle=from-cluster ;;
      *) exec "$HELM_BIN" "$@" ;;
    esac ;;
  upgrade) exit 0 ;;
  *) exit 1 ;;
esac
`)
	writeCommand("kubectl", `
case "$*" in
  "config current-context") echo example-context ;;
  *"api-resources -o name") cat <<'RESOURCES'
agents.api.kagent.dev
harnesses.api.kagent.dev
modelconfigs.api.kagent.dev
remotemcpservers.api.kagent.dev
gateways.gateway.networking.k8s.io
httproutes.gateway.networking.k8s.io
agentgatewaybackends.agentgateway.dev
agentgatewayparameters.agentgateway.dev
agentgatewaypolicies.agentgateway.dev
workerpools.ate.dev
RESOURCES
  ;;
  *"get secret example-key -o name") exit 1 ;;
  *"get "*) exit 0 ;;
  *) exit 1 ;;
esac
`)
	t.Setenv("HELM_BIN", realHelm)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KUBECONFIG", filepath.Join(dir, "no-cluster"))
	// The example values set no substrate.caBundle, as in an ordinary install.
	valuesFile := filepath.Join(chartDir, "values.example.yaml")
	badValues := filepath.Join(dir, "missing key.yaml")
	if err := os.WriteFile(badValues, []byte(readFile(t, valuesFile)+"\ncontroller:\n  webhook:\n    enabled: true\n    secret: {name: example-key}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name               string
		args               []string
		ok, cluster, apply bool
	}{
		{"missing values", nil, false, false, false},
		{"conflicting options", []string{"-f", valuesFile, "--offline", "--apply"}, false, false, false},
		{"offline", []string{"-f", valuesFile, "--offline"}, true, false, false},
		{"default", []string{"-f", valuesFile}, true, true, false},
		{"missing secret", []string{"-f", badValues, "--apply"}, false, true, false},
		{"apply", []string{"-f", valuesFile, "--apply"}, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "calls")
			t.Setenv("CALLS", log)
			cmd := exec.Command("../../scripts/install.sh", tc.args...)
			out, err := cmd.CombinedOutput()
			raw, _ := os.ReadFile(log)
			calls := string(raw)
			if (err == nil) != tc.ok || strings.Contains(calls, "--dry-run=server") != tc.cluster || strings.Contains(calls, "upgrade --install kfactory") != tc.apply {
				t.Fatalf("err %v\n%s\n%s", err, out, calls)
			}
			for _, call := range strings.Split(calls, "\n") {
				if strings.Contains(call, "allowPlaceholderCA") && (strings.Contains(call, "--dry-run=server") || strings.HasPrefix(call, "upgrade")) {
					t.Errorf("placeholder CA allowed on the cluster: %s", call)
				}
			}
			if tc.cluster && tc.ok {
				for _, want := range []string{"--kube-context example-context", "get gatewayclass agentgateway", "get secret kfactory-model", "get secret kfactory-author-app-key", "get secret kfactory-reviewer-app-key", "get secret kfactory-merger-app-key"} {
					if !strings.Contains(calls, want) {
						t.Errorf("missing %q in %s", want, calls)
					}
				}
			}
		})
	}
}
