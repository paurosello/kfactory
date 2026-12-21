package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type sourceRoundTrip func(*http.Request) (*http.Response, error)

func (f sourceRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadSecuritySource(t *testing.T) {
	h := newHarness(t)
	status := 200
	calls := 0
	body := `{"id":"CVE-2099-1234"}`
	h.s.sourceTransport = sourceRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || len(r.Header) != 0 || r.Body != nil {
			t.Fatal("expected a fresh anonymous GET")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Location": {"https://private.invalid/"}}}, nil
	})
	const name = "read_security_source"
	const record = "https://api.osv.dev/v1/vulns/CVE-2099-1234"
	args := map[string]any{"url": record}
	h.refusedWith("security reviewer", name, "acceptance-tester", "", args)
	for _, url := range []string{
		"http://api.osv.dev/v1/vulns/CVE-2099-1234", record + "?key=x", record + "/../x", record + "%2fother",
		"https://api.github.com@private.invalid/advisories/GHSA-ab",
		"https://api.github.com/user",
	} {
		h.refusedWith("supported", name, "security", "", map[string]any{"url": url})
	}
	if calls != 0 {
		t.Fatal("unexpected outbound request")
	}
	for _, url := range []string{
		record,
		"https://api.github.com/advisories/GHSA-aaaa-bbbb-cccc",
		"https://cveawg.mitre.org/api/cve/CVE-2099-1234",
		"https://api.github.com/repos/example/widget/releases/tags/v1.1",
		"https://api.github.com/repos/example/widget/commits/" + strings.Repeat("a", 40),
	} {
		result := h.ok(name, "security", map[string]any{"url": url})
		if result["url"] != url || result["untrusted_record"] != body {
			t.Fatal(result)
		}
	}
	status = 302
	h.refusedWith("HTTP 302", name, "security", "", args)
	if calls != 6 {
		t.Fatal("followed redirect")
	}
	status = 200
	for _, body = range []string{"invalid", strings.Repeat(" ", 256<<10) + "{}"} {
		h.refusedWith("invalid", name, "security", "", args)
	}
}
