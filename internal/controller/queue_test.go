package controller

import (
	"bytes"
	"context"
	"fmt"
	"github.com/paurosello/kfactory/internal/definition"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRepairDrift(t *testing.T) {
	h := newHarness(t)
	h.poll(1, 15)
	w := h.world
	want := w.configmaps[definition.ConfigMap][definition.Key(repoName)]
	delete(w.configmaps, definition.ConfigMap)
	h.poll(1, 15)
	if got := w.configmaps[definition.ConfigMap][definition.Key(repoName)]; got != want || want == "" {
		t.Fatal("deleted definition was not restored")
	}
	w.configmaps[definition.ConfigMap][definition.Key(repoName)] = "{}"
	h.poll(2, 15)
	if w.configmaps[definition.ConfigMap][definition.Key(repoName)] != want || len(w.configmapWrites) != 3 {
		t.Fatal(w.configmapWrites)
	}
}

func TestIssueWorkers(t *testing.T) {
	c := New(&Config{IssueWorkers: 2}, nil, http.DefaultClient)
	entered := make(chan int, 3)
	release := make(chan struct{})
	defer close(release)
	done := make(chan struct{})
	go func() {
		c.runIssues([]int{1, 2, 3}, func(n int) { entered <- n; <-release })
		close(done)
	}()
	timeout := time.After(5 * time.Second)
	seen := map[int]bool{}
	for i := range 3 {
		select {
		case n := <-entered:
			seen[n] = true
		case <-timeout:
			t.Fatal("worker stalled")
		}
		if i == 1 {
			release <- struct{}{}
		}
	}
	release <- struct{}{}
	release <- struct{}{}
	<-done
	if len(seen) != 3 {
		t.Error(seen)
	}
}

func TestBoundedETags(t *testing.T) {
	c := New(&Config{}, nil, http.DefaultClient)
	var wg sync.WaitGroup
	for j := range 4 {
		wg.Go(func() {
			for i := range maxCacheEntries {
				c.remember(fmt.Sprintf("%d-%d", j, i), etagEntry{"etag", make([]byte, 64*1024)})
			}
		})
	}
	wg.Wait()
	if len(c.etags) > maxCacheEntries || c.cacheBytes > maxCacheBytes || len(c.etags)*64*1024 != c.cacheBytes {
		t.Errorf("%d entries %d bytes", len(c.etags), c.cacheBytes)
	}
}

func TestCancelActiveRequest(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done() }))
	defer server.Close()
	c := New(&Config{GitHubAPI: server.URL}, nil, server.Client())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.nextRefresh = c.wall() + 600
	c.tokenRepos[c.cfg.Repo] = true
	c.reconcileFn = func() error { _, err := c.githubCached("/"); return err }
	done := make(chan error, 1)
	go func() { done <- c.run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request never started")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request ignored shutdown")
	}
}

func TestIssueRetryIsolation(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Query().Get("head"), "issue-1") && attempts.Add(1) < 3 {
			http.Error(w, "unavailable", 503)
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer server.Close()
	c := New(&Config{GitHubAPI: server.URL, Repo: "o/r", Owner: "o", IssueWorkers: 2}, nil, server.Client())
	var log bytes.Buffer
	c.decisions = slog.New(slog.NewJSONHandler(&log, nil))
	d := starterDef(t)
	d.Stages.Gate = nil
	issues := map[int]ghIssue{1: {Number: 1}, 2: {Number: 2}}
	now := now0
	c.now = func() float64 { return now }
	run := func() { c.processIssues([]int{1, 2}, issues, nil, d) }
	run()
	run()
	if attempts.Load() != 1 || c.retry[1].until != now+1 || !strings.Contains(log.String(), `"issue":2,"action":"wait"`) {
		t.Fatalf("first retry %+v log %s", c.retry, log.String())
	}
	now++
	run()
	if c.retry[1].until != now+2 {
		t.Fatal(c.retry)
	}
	now += 2
	run()
	if len(c.retry) != 0 || !strings.Contains(log.String(), `"issue":1,"action":"wait"`) {
		t.Fatalf("after recovery %+v log %s", c.retry, log.String())
	}
}
