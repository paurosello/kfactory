package server

// The GitHub HTTP client (github.go) against a local HTTP server: the headers, the GraphQL
// endpoint, the request body as JSON, error statuses returned as data, the
// error text of a failed call, and an unreachable GitHub. Not run against GitHub itself.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

func TestGitHubClient(t *testing.T) {
	type seen struct {
		method, path, body string
		header             http.Header
	}
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.RequestURI(), string(b), r.Header.Clone()})
		switch r.URL.Path {
		case "/api/repos/acme/shop":
			io.WriteString(w, `{"default_branch": "main"}`)
		case "/api/empty":
			w.WriteHeader(204)
		case "/api/missing":
			w.WriteHeader(404)
			io.WriteString(w, `{"message": "Not Found"}`)
		case "/api/invalid":
			w.WriteHeader(422)
			io.WriteString(w, `{"message": "Validation Failed", "errors": [{"code": "custom", "message": "café"}]}`)
		case "/api/html-error":
			w.WriteHeader(502)
			io.WriteString(w, `<html>bad gateway</html>`)
		case "/gql":
			io.WriteString(w, `{"data": {}}`)
		case "/api/repos/acme/shop/actions/jobs/5/logs":
			http.Redirect(w, r, "/blob/job-5.txt?sig=x", http.StatusFound)
		case "/blob/job-5.txt":
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, "line 1\n##[error]boom\n")
		}
	}))
	t.Cleanup(srv.Close)
	cfg := testConfig()
	cfg.GitHubAPI, cfg.GitHubGraphQL = srv.URL+"/api", srv.URL+"/gql"
	gh := httpGitHub(cfg)
	s := newServer(cfg, &logger{}, nil, nil, gh)

	if b, err := s.defaultBranch(authorToken, "acme/shop"); err != nil || b != "main" {
		t.Fatalf("%q %v", b, err)
	}
	h := got[0].header
	for k, want := range map[string]string{"Authorization": "Bearer " + authorToken, "Accept": "application/vnd.github+json",
		"X-Github-Api-Version": "2022-11-28", "User-Agent": "kfactory-mcp", "Content-Type": "application/json"} {
		if h.Get(k) != want {
			t.Errorf("%s: %q", k, h.Get(k))
		}
	}
	if got[0].body != "" {
		t.Errorf("GET with a body: %q", got[0].body)
	}
	status, data, err := gh(reviewToken, "POST", "/graphql", wp.Obj{{K: "query", V: "q"}, {K: "variables", V: wp.Obj{{K: "a", V: "é"}}}})
	if err != nil || status != 200 || got[1].path != "/gql" {
		t.Fatalf("%d %v %v %s", status, data, err, got[1].path)
	}
	if sent, err := wp.Decode([]byte(got[1].body)); err != nil ||
		sent.(map[string]any)["query"] != "q" || sent.(map[string]any)["variables"].(map[string]any)["a"] != "é" {
		t.Errorf("body %q", got[1].body)
	}
	if status, data, err := gh(authorToken, "DELETE", "/empty", nil); err != nil || status != 204 || len(data.(map[string]any)) != 0 {
		t.Errorf("empty answer: %d %v %v", status, data, err)
	}
	if status, data, err := gh(authorToken, "GET", "/html-error", nil); err != nil || status != 502 || len(data.(map[string]any)) != 0 {
		t.Errorf("non-JSON error answer: %d %v %v", status, data, err)
	}
	for path, want := range map[string]string{
		"/missing":    "GitHub answered 404: Not Found",
		"/invalid":    "GitHub answered 422: Validation Failed " + wp.Compact([]any{map[string]any{"code": "custom", "message": "café"}}),
		"/html-error": "GitHub answered 502:",
	} {
		if _, err := s.call(authorToken, "GET", path, nil); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	// A job's log: the redirect is followed and the plain text comes back as a string.
	if status, data, err := gh(authorToken, "GET", "/repos/acme/shop/actions/jobs/5/logs", nil); err != nil || status != 200 ||
		data != "line 1\n##[error]boom\n" {
		t.Errorf("job log: %d %#v %v", status, data, err)
	}
	srv.Close()
	if _, err := s.call(authorToken, "GET", "/repos/acme/shop", nil); err == nil || err.Error() != "GitHub cannot be reached" {
		t.Errorf("unreachable: %v", err)
	}
	for _, g := range got {
		if strings.Contains(g.body, authorToken) {
			t.Error("a token in a request body")
		}
	}
}

// readTail keeps the end of a long answer, from its first whole line.
func TestReadTail(t *testing.T) {
	if got, err := readTail(strings.NewReader("a\nb\n"), 10); err != nil || got != "a\nb\n" {
		t.Fatalf("%q %v", got, err)
	}
	long := strings.Repeat("0123456789\n", 20000) + "##[error]end\n"
	got, err := readTail(strings.NewReader(long), 100)
	if err != nil || len(got) > 100 || !strings.HasPrefix(got, "0123456789\n") || !strings.HasSuffix(got, "##[error]end\n") {
		t.Fatalf("%q %v", got, err)
	}
}
