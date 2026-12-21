package web

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/paurosello/kfactory/internal/tui"
)

func TestTimeline(t *testing.T) {
	n, pr := 42, 57
	a := tui.Agent{Name: "agent", Role: "author", Kind: "author", Issue: &n, PR: &pr, SessionID: "session-1", TaskID: "omit-this", LastError: "omit-this", Phase: "Idle", PhaseSince: "2025-01-02T03:04:05Z", Round: "2", Head: "1234567"}
	r := tui.Repo{Name: "example/shop", Agents: []int{0}, Definition: &tui.RepoDefinition{Definition: &tui.Definition{Author: "author", Review: []string{"security"}}}}
	s := tui.Snapshot{At: 1800000000, Cluster: tui.Cluster{Repos: []tui.Repo{r}, Agents: []tui.Agent{a}}}
	const base = "https://example.test/ui"
	d := dashboard{}
	d.update(s, base)
	i := d.Repos[0].Issues[0]
	if len(d.Repos[0].Roles) != 2 || i.Round != "2" || i.IssueURL != "https://github.com/example/shop/issues/42" || i.PRURL != "https://github.com/example/shop/pull/57" || i.CommitURL != "https://github.com/example/shop/commit/1234567" || i.Agents[0].SessionURL != base+"/agents/session-1/conversation" {
		t.Fatalf("projection: %+v", i)
	}
	data, _ := json.Marshal(d)
	if strings.Contains(string(data), "omit-this") {
		t.Fatal("sensitive agent details leaked")
	}
	d.update(tui.Snapshot{Err: "connection lost"}, base)
	if d.Status != "stale" || len(d.Repos) != 1 {
		t.Fatal("lost last good data")
	}
	d.update(s, base)
	if d.Status != "live" || len(d.Events) != 1 || d.Events[0].At >= s.At {
		t.Fatal("incorrect initial phase or duplicate on reconnect")
	}
	for range eventLimit + 1 {
		s.At++
		s.Cluster.Agents[0].PhaseSince = time.Unix(s.At, 0).UTC().Format(time.RFC3339)
		d.update(s, base)
	}
	if len(d.Events) != eventLimit || d.Events[0].At != s.At {
		t.Fatal("activity buffer is not bounded or ordered")
	}
	s.Cluster.Repos[0].Agents = nil
	d.update(s, base)
	if d.Events[0].Phase != "Removed" || len(d.Repos[0].Issues) != 0 {
		t.Fatal("stale agent after removal")
	}
}

func TestFeed(t *testing.T) {
	f := new(feed)
	f.publish(dashboard{Status: "connecting"})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = f.handler(srv.Listener.Addr().String())
	srv.Start()
	defer srv.Close()
	cl := srv.Client()
	cl.Timeout = 5 * time.Second
	for _, tc := range []struct {
		method, path, host string
		code               int
	}{
		{"GET", "/", "", 200}, {"GET", "/history", "", 404},
		{"GET", "/app.js", "", 200}, {"GET", "/style.css", "", 200},
		{"POST", "/events", "", 405}, {"GET", "/events", "untrusted.test", 403}, {"GET", "/cli.go", "", 404},
	} {
		req, _ := http.NewRequest(tc.method, srv.URL+tc.path, nil)
		if tc.host != "" {
			req.Host = tc.host
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Fatalf("%+v got %d", tc, resp.StatusCode)
		}
	}
	resp, err := cl.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal("wrong content type")
	}
	reader := bufio.NewReader(resp.Body)
	for _, status := range []string{"connecting", "live", "stale"} {
		if status != "connecting" {
			f.publish(dashboard{Status: status})
		}
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "data: ") || !strings.Contains(line, `"status":"`+status+`"`) {
			t.Fatalf("stream %q: %v", line, err)
		}
		if blank, _ := reader.ReadString('\n'); blank != "\n" {
			t.Fatal("missing event boundary")
		}
	}
}
