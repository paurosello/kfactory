package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"time"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

// Restrict outbound requests to public records, never arbitrary URLs supplied
// in issue text. No query strings, escaped path separators or redirects.
var publicRecord = regexp.MustCompile(`^https://(api\.osv\.dev/v1/vulns/[a-zA-Z0-9][-a-zA-Z0-9_.]{0,127}|` +
	`cveawg\.mitre\.org/api/cve/CVE-[0-9]{4}-[0-9]{4,}|` +
	`api\.github\.com/(advisories/GHSA-[-a-zA-Z0-9]+|` +
	`repos/[a-zA-Z0-9][-a-zA-Z0-9]*/[a-zA-Z0-9_][-a-zA-Z0-9_.]*/` +
	`(releases/tags/[a-zA-Z0-9][-a-zA-Z0-9_.+]*|commits/[0-9a-f]{40})))$`)

func (s *Server) readSecuritySource(h http.Header, a toolArgs) (wp.Obj, error) {
	c, err := s.identify(h, "read_security_source")
	if err != nil {
		return nil, err
	}
	if !c.d.Security[c.e.Role] || !slices.Contains(c.d.Review, c.e.Role) {
		return nil, errors.New("only a current security reviewer can read public sources")
	}
	url := a.strs["url"]
	if len(url) > 512 || !publicRecord.MatchString(url) {
		return nil, errors.New("use a supported public advisory, release or commit API URL")
	}
	// Build a fresh request without the session headers or App credentials.
	client := http.Client{
		Transport:     s.sourceTransport,
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(url)
	if err != nil {
		return nil, errors.New("public source unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("public source returned HTTP %d", resp.StatusCode)
	}
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit || !json.Valid(data) {
		return nil, errors.New("incomplete, invalid or oversized public record")
	}
	return wp.Obj{{"url", url}, {"untrusted_record", string(data)}}, nil
}
