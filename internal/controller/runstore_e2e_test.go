//go:build e2e

package controller

import (
	"os"
	"testing"

	"github.com/paurosello/kfactory/internal/runs"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// The disposable server created by scripts/e2e.sh supplies only the run API.
// GitHub, kagent and all other Kubernetes operations stay in the test world.
func TestRunAPI(t *testing.T) {
	raw, err := clientcmd.LoadFromFile(os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	const name = "kwok-kfactory-e2e"
	if raw.Contexts[name] == nil {
		t.Fatal("missing disposable kwok context")
	}
	cfg, err := clientcmd.NewNonInteractiveClientConfig(*raw, name, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.QPS = 100
	cfg.Burst = 100
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	store := &kubeClient{ns: "storefront-factory", dynamic: client}
	h := newHarness(t)
	h.cfg.RunsEnabled = true
	h.cfg.RunsRetentionDays = 30
	h.ctrl.kube = struct {
		Kube
		RunStore
	}{h.world, store}
	only := func() runs.Run {
		t.Helper()
		rows, err := store.ListRuns(repoName)
		if err != nil || len(rows) != 1 {
			t.Fatalf("history: %v, %v", rows, err)
		}
		return rows[0]
	}
	w := h.world
	n := w.newIssue("private title", "private body", "")
	w.verdicts[[2]string{"security", "1"}] = "changes"
	h.poll(1, 15)
	start := only()
	if start.Status.Stage != "gate" || start.Status.Title != "" {
		t.Fatalf("initial status: %+v", start.Status)
	}
	h.pollUntil(func() bool { return w.gateOn(n) }, 15)
	ready := only()
	if ready.Status.Phase != "Ready" || ready.Status.Round != 2 || ready.Status.Reviews["security"] != "pass" {
		t.Fatalf("before merge: %+v", ready.Status)
	}
	if _, err = store.UpdateRunStatus(start); err == nil {
		t.Fatal("stale status accepted")
	}
	if err = store.DeleteRun(start); err == nil {
		t.Fatal("stale deletion accepted")
	}
	pr := w.prForIssue(n)
	stamp := iso(h.clock.t)
	pr.State, pr.MergedAt, w.items[n].State = "closed", &stamp, "closed"
	h.poll(2, 15)
	end := only()
	if end.Name != start.Name || end.Status.Phase != "Merged" || end.Status.CompletedAt == "" || len(w.agents) != 0 {
		t.Fatalf("after cleanup: %+v", end.Status)
	}
	// Keep the terminal summary for the TUI smoke test.
}
