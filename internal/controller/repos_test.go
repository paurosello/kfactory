package controller

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

// One controller, two watched repositories of one owner, each with its own issue #1: every
// GitHub call, Agent and definition stays with its repository, and the tokens cover both.

type splitGitHub struct{ a, b *world }

func (s splitGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasPrefix(req.URL.Path, "/repos/"+s.b.repo+"/") || req.URL.Path == "/repos/"+s.b.repo {
		return s.b.RoundTrip(req)
	}
	return s.a.RoundTrip(req)
}

func TestTwoRepositories(t *testing.T) {
	const second = "o/r2"
	clk := &clock{now0}
	a, b := newWorld(t, clk), newWorld(t, clk)
	b.repo = second
	a.tokenRepos, b.tokenRepos = `["r","r2"]`, `["r","r2"]`
	a.hold = func(string, string) bool { return true } // turns stay running: the fake agents act on a only
	cfg := testConfig(t)
	cfg.Repos = []string{repoName, second}
	var logs []string
	c := New(cfg, a, &http.Client{Transport: splitGitHub{a, b}})
	c.now = func() float64 { return clk.t }
	c.appJWT = func(app string) (string, error) { return "jwt-" + app, nil }
	c.logf = func(s string) { logs = append(logs, s) }
	p := c.addPeer(second)
	if p.cfg.Repo != second || p.cfg.Name != "r2" || c.cfg.Repo != repoName {
		t.Fatal(p.cfg.Repo, c.cfg.Repo)
	}
	na, nb := a.newIssue("In r", "", ""), b.newIssue("In r2", "", "")
	if na != 1 || nb != 1 {
		t.Fatal(na, nb)
	}
	for i := 0; i < 4; i++ {
		clk.t += 15
		if err := c.pass(true); err != nil {
			t.Fatal(err)
		}
	}

	if got := slices.Sorted(maps.Keys(a.configmaps[definition.ConfigMap])); !reflect.DeepEqual(got, []string{"o.r.json", "o.r2.json"}) {
		t.Fatal(got)
	}
	byRepo := map[string][]string{}
	for _, ag := range a.agents {
		ref := notesOf(ag)[aIssue].(string)
		key := labelsOf(ag)[lRepo].(string)
		repo, _, _ := strings.Cut(ref, "#")
		if key != repoKey(repo) {
			t.Errorf("Agent %s: label %s, issue %s", nameOf(ag), key, ref)
		}
		byRepo[ref] = append(byRepo[ref], nameOf(ag))
	}
	if len(byRepo["o/r#1"]) == 0 || len(byRepo["o/r2#1"]) == 0 || len(byRepo) != 2 {
		t.Fatal(byRepo)
	}
	if len(b.agents) != 0 {
		t.Fatal("Agents written to the second world's Kubernetes")
	}
	for _, call := range b.ghCalls {
		if call[1] != "/repos/"+second && !strings.HasPrefix(call[1], "/repos/"+second+"/") {
			t.Errorf("second repository's GitHub got %s %s", call[0], call[1])
		}
	}
	if len(b.ghCalls) == 0 {
		t.Fatal("the second repository was never read")
	}
	for _, call := range a.ghCalls {
		if strings.HasPrefix(call[1], "/repos/"+second) {
			t.Errorf("first repository's GitHub got %s %s", call[0], call[1])
		}
	}

	// A failing repository leaves the other to its passes.
	b.githubHook = func(string, string, url.Values, map[string]any, string) (int, any, bool) {
		return 500, map[string]any{"message": "down"}, true
	}
	before := len(a.ghCalls)
	clk.t += 15
	if err := c.pass(true); err != nil {
		t.Fatal(err)
	}
	if len(a.ghCalls) == before {
		t.Fatal("the first repository was not read while the second failed")
	}
	found := false
	for _, l := range logs {
		found = found || strings.HasPrefix(l, second+": tick error:")
	}
	if !found || !c.again {
		t.Fatal(found, c.again, logs[len(logs)-3:])
	}
}

func TestReposConfig(t *testing.T) {
	env := map[string]string{"KFACTORY_NAMESPACE": "kf", "KFACTORY_KAGENT_URL": "http://k", "KFACTORY_REVIEW_BOT_LOGIN": "b",
		"KFACTORY_AUTHOR_APP_ID": "1", "KFACTORY_REVIEWER_APP_ID": "2", "KFACTORY_MERGER_APP_ID": "3",
		"KFACTORY_REPOS": "acme/shop, acme/api"}
	get := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	cfg, err := LoadConfig(get, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repo != "acme/shop" || cfg.Owner != "acme" || cfg.Name != "shop" || !reflect.DeepEqual(repoNames(cfg.Repos), []string{"shop", "api"}) {
		t.Fatal(cfg.Repo, repoNames(cfg.Repos))
	}
	if f := cfg.forRepo("acme/api"); f.Name != "api" || cfg.Name != "shop" {
		t.Fatal(f.Name, cfg.Name)
	}
	env["KFACTORY_REPOS"] = "acme/shop other/api"
	if _, err := LoadConfig(get, nil); err == nil || !strings.Contains(err.Error(), "different owners") {
		t.Fatal(err)
	}
	delete(env, "KFACTORY_REPOS")
	if _, err := LoadConfig(get, nil); err == nil || !strings.Contains(err.Error(), "KFACTORY_REPOS") {
		t.Fatal(err)
	}
}

// The preview URL names the pull request's own repository, so two repositories' pull request 1
// link two previews; a template with {number} alone is unchanged.
func TestPreviewURL(t *testing.T) {
	cfg := testConfig(t)
	cfg.Repos = []string{repoName, "o/r2"}
	for _, tc := range []struct{ tmpl, repo, want string }{
		{"https://pr-{number}.preview.example", repoName, "https://pr-7.preview.example"},
		{"https://pr-{number}-{repo}.preview.example", repoName, "https://pr-7-r.preview.example"},
		{"https://pr-{number}-{repo}.preview.example", "o/r2", "https://pr-7-r2.preview.example"},
		{"https://{owner}.example/{repo}/pulls/{number}/{number}", "o/r2", "https://o.example/r2/pulls/7/7"},
		{"", "o/r2", ""},
	} {
		c := cfg.forRepo(tc.repo)
		c.PreviewURL = tc.tmpl
		if got := c.previewURL(7); got != tc.want {
			t.Errorf("%s for %s: %s, want %s", tc.tmpl, tc.repo, got, tc.want)
		}
	}
}

// An App missing from either end of the list must narrow all five tokens,
// regardless of which App or which controller owns the affected repository.
func TestPartialAppAccess(t *testing.T) {
	const second = "o/r2"
	for _, tc := range []struct {
		repo      string
		app       string
		status    int
		wantNames string
	}{
		{repoName, "author", 404, `["r2"]`},
		{second, "reviewer", 404, `["r"]`},
		{repoName, "merger", 502, `["r2"]`},
	} {
		t.Run(tc.app, func(t *testing.T) {
			clk := &clock{now0}
			a, b := newWorld(t, clk), newWorld(t, clk)
			b.repo = second
			a.tokenRepos = tc.wantNames
			cfg := testConfig(t)
			cfg.Repos = []string{repoName, second}
			c := New(cfg, a, &http.Client{Transport: splitGitHub{a, b}})
			c.now = func() float64 { return clk.t }
			c.wall = c.now
			var logs []string
			c.logf = func(s string) { logs = append(logs, s) }
			c.appJWT = func(name string) (string, error) { return "jwt-" + name, nil }
			p := c.addPeer(second)
			affected := a
			if tc.repo == second {
				affected = b
			}
			checks := 0
			affected.githubHook = func(method, path string, _ url.Values, _ map[string]any, app string) (int, any, bool) {
				if strings.HasSuffix(path, "/installation") {
					checks++
					if app == "jwt-"+tc.app {
						return tc.status, map[string]any{"message": "sensitive reply"}, true
					}
				}
				return 0, nil, false
			}
			var passes []string
			for _, x := range []*Controller{c, p} {
				x.reconcileFn = func() error {
					passes = append(passes, x.cfg.Repo)
					x.again = false
					return nil
				}
				x.tickFn = x.reconcileFn
			}
			for _, full := range []bool{true, false} {
				if err := c.pass(full); err != nil {
					t.Fatal(err)
				}
			}
			good := second
			if tc.repo == second {
				good = repoName
			}
			if !reflect.DeepEqual(passes, []string{good, good}) || len(a.minted) != 5 || checks != 3 || c.again {
				t.Fatalf("passes %v, minted %d, checks %d, again %v", passes, len(a.minted), checks, c.again)
			}
			if s := strings.Join(logs, "\n"); !strings.Contains(s, tc.repo+": skipping repository: "+tc.app+" App") || strings.Contains(s, "sensitive reply") {
				t.Fatal(s)
			}
			affected.githubHook = nil
			a.tokenRepos = `["r","r2"]`
			// Even without a delivery or periodic resync, the loop schedules
			// one full pass for recovery and can then go idle again.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg.WebhookPort, cfg.Resync = 8090, 0
			c.startWebhookFn = func() error { return nil }
			wake := &loopWake{answer: func(n int) bool {
				if n == 1 {
					clk.t += 300
					passes = nil
				} else {
					cancel()
				}
				return false
			}}
			c.wake = wake
			if err := c.run(ctx); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(wake.waits, []float64{300, -1}) {
				t.Fatal(wake.waits)
			}
			if !reflect.DeepEqual(passes, cfg.Repos) || len(a.minted) != 10 {
				t.Fatal(passes, len(a.minted))
			}
		})
	}
}

func TestNoAccessibleRepository(t *testing.T) {
	h := newHarness(t)
	c, w := h.ctrl, h.world
	calls := 0
	c.reconcileFn = func() error { calls++; return nil }
	for _, status := range []int{502, 404} {
		c.nextRefresh = 0
		w.githubHook = func(method, path string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
			if strings.HasSuffix(path, "/installation") {
				return status, nil, true
			}
			return 0, nil, false
		}
		err := c.pass(true)
		// The transient outage keeps the previous credentials usable. An explicit
		// denial stops the repository even when the previous token is still in memory.
		if (err != nil) != (status == 404) || calls != 1 || len(w.minted) != 5 {
			t.Fatalf("GitHub %d: error %v, passes %d, minted %d", status, err, calls, len(w.minted))
		}
	}
}

func TestFailedMintLeavesSecretsAlone(t *testing.T) {
	h := newHarness(t)
	w := h.world
	before := w.secrets["kfactory-author-token"]["token"]
	w.githubHook = func(method, path string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if path == "/app/installations/13/access_tokens" {
			return 502, nil, true
		}
		return 0, nil, false
	}
	if err := h.ctrl.refreshTokens(); err == nil || w.secrets["kfactory-author-token"]["token"] != before {
		t.Fatal("late mint failure must not publish a partial set of tokens")
	}
}
