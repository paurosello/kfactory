package web

import (
	"errors"
	"flag"
	"io"
	"testing"
)

func TestWebFlags(t *testing.T) {
	var o cliOptions
	if err := o.parse(nil, io.Discard); err != nil || o.Namespace != "kfactory" || o.port != 8080 || o.KagentURL != "" || o.ClusterService {
		t.Fatalf("defaults: %+v, %v", o, err)
	}
	if err := o.parse([]string{"--context", "shop", "--namespace", "shop-dev", "--kubeconfig", "/test", "--port", "8181", "--kagent-url", "https://example.test/agents-ui/"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if o.Options != (Options{Context: "shop", Namespace: "shop-dev", Kubeconfig: "/test", KagentURL: "https://example.test/agents-ui"}) || o.port != 8181 {
		t.Fatalf("flags: %+v", o)
	}
	if err := o.parse([]string{"--help"}, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: %v", err)
	}
}

func TestWebClusterService(t *testing.T) {
	var o cliOptions
	if err := o.parse([]string{"--cluster-service"}, io.Discard); err != nil || !o.ClusterService {
		t.Fatalf("cluster service: %+v, %v", o, err)
	}
	for _, flag := range []string{"--context=shop", "--kubeconfig=/test", "--context="} {
		if err := o.parse([]string{"--cluster-service", flag}, io.Discard); err == nil {
			t.Errorf("accepted cluster service with %s", flag)
		}
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if code := Main([]string{"--cluster-service"}); code != 1 {
		t.Errorf("cluster service outside a pod returned %d", code)
	}
}

func TestWebRejectsInvalidFlags(t *testing.T) {
	for _, arg := range []string{
		"extra", "--port=0", "--port=65536", "--namespace=", "--namespace=../bad",
		"--github-repo=example/shop",
		"--kagent-url=javascript:alert(1)", "--kagent-url=http://", "--kagent-url=https://a@b",
		"--kagent-url=http://example.test/?x", "--kagent-url=https://example.test/#frag",
	} {
		if err := new(cliOptions).parse([]string{arg}, io.Discard); err == nil {
			t.Errorf("accepted %q", arg)
		}
	}
}
