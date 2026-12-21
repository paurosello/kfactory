package server

// The MCP endpoint over HTTP: tools/list, tool calls with valid, lenient and bad arguments, and
// the Accept header. The end-to-end test signs a real JWT and serves the key set over TLS, so the
// JWT path is the one the server runs; it does not exercise a real gateway or identity provider.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

type rpcAnswer struct {
	status int
	ctype  string
	raw    []byte
	body   map[string]any
}

func rpc(t *testing.T, url string, hd http.Header, method string, params any) rpcAnswer {
	t.Helper()
	h := http.Header{"Accept": {"application/json, text/event-stream"}}
	for k, v := range hd {
		h[k] = v
	}
	return rpcWith(t, url, h, method, params)
}

// rpcWith posts one JSON-RPC request with exactly the given headers (and the JSON Content-Type).
func rpcWith(t *testing.T, url string, hd http.Header, method string, params any) rpcAnswer {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", url+"/mcp", bytes.NewReader(payload))
	for k, v := range hd {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	a := rpcAnswer{status: resp.StatusCode, ctype: resp.Header.Get("Content-Type"), raw: raw}
	if len(raw) > 0 {
		if v, err := wp.Decode(raw); err == nil {
			a.body, _ = v.(map[string]any)
		}
	}
	return a
}

func initializeParams() map[string]any {
	return map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "t", "version": "1"}}
}

func mcpServerOf(t *testing.T, h *harness) string {
	srv := httptest.NewServer(h.s.Handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestToolsListReturnsTheTools(t *testing.T) {
	h := newHarness(t)
	a := rpc(t, mcpServerOf(t, h), headers("spec-gate", ""), "tools/list", map[string]any{})
	if a.status != 200 {
		t.Fatalf("tools/list: %d %s", a.status, a.raw)
	}
	var got, want []string
	for _, tl := range a.body["result"].(map[string]any)["tools"].([]any) {
		m := tl.(map[string]any)
		got = append(got, m["name"].(string))
		if m["description"] == "" || m["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("%s: %v", m["name"], m)
		}
	}
	for _, tl := range tools {
		want = append(want, tl.name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tools/list: %v, want %v", got, want)
	}
}

func TestBadArgumentIsAnErrorResult(t *testing.T) {
	h := newHarness(t)
	url := mcpServerOf(t, h)
	for _, c := range []struct {
		role, tool string
		args       map[string]any
		want       string
	}{
		{"spec-gate", "ask", map[string]any{}, "Error executing tool ask: invalid arguments: questions: required"},
		{"router", "set_route", map[string]any{"route_class": "low", "preview": "maybe", "reasons": "r"},
			"Error executing tool set_route: invalid arguments: preview: must be a boolean"},
		{"acceptance-tester", "post_review", map[string]any{"body": "b", "verdict": "pass",
			"comments": []any{map[string]any{"path": "a", "line": "x"}}},
			"Error executing tool post_review: invalid arguments: comments[0].line: must be an integer; comments[0].body: required"},
	} {
		a := rpc(t, url, headers(c.role, ""), "tools/call", map[string]any{"name": c.tool, "arguments": c.args})
		if text, isErr := toolText(t, a); !isErr || text != c.want {
			t.Errorf("%s: %v %q, want %q", c.tool, isErr, text, c.want)
		}
	}
	if calls := h.gh.CallsSnapshot(); len(calls) != 0 {
		t.Errorf("GitHub called for bad arguments: %v", calls[0].Path)
	}
}

// Models send booleans as strings and lists as JSON text; both reach the tool.
func TestLenientArgumentsOverMCP(t *testing.T) {
	h := newHarness(t)
	url := mcpServerOf(t, h)
	a := rpc(t, url, headers("router", ""), "tools/call", map[string]any{"name": "set_route",
		"arguments": map[string]any{"route_class": "low", "preview": "false", "reasons": "docs"}})
	if text, isErr := toolText(t, a); isErr || !strings.Contains(text, `"accepted": true`) {
		t.Errorf("set_route: %v %s", isErr, text)
	}
	a = rpc(t, url, headers("acceptance-tester", ""), "tools/call", map[string]any{"name": "post_review",
		"arguments": map[string]any{"body": "b", "verdict": "pass", "comments": "[]"}})
	if text, isErr := toolText(t, a); isErr || !strings.Contains(text, `"status": "posted"`) {
		t.Errorf("post_review: %v %s", isErr, text)
	}
}

func TestLaxArgumentParsing(t *testing.T) {
	setRoute, postReview := toolByName("set_route"), toolByName("post_review")
	for _, v := range []any{true, "true", "Yes", "1", json.Number("1"), json.Number("1.0")} {
		if a, msg := validate(setRoute.fields, wp.Obj{{K: "route_class", V: "low"}, {K: "preview", V: v}, {K: "reasons", V: "r"}}); msg != "" || !a.bools["preview"] {
			t.Errorf("preview %v: %q", v, msg)
		}
	}
	for _, c := range []struct {
		line any
		n    int64
		text string
	}{{json.Number("12"), 12, "12"}, {"12", 12, "12"}, {json.Number("12.0"), 12, "12"}, {" +1_2 ", 12, "12"},
		{json.Number("99999999999999999999"), 1<<63 - 1, "99999999999999999999"}} {
		args := wp.Obj{{K: "body", V: "b"}, {K: "verdict", V: "pass"},
			{K: "comments", V: `[{"path": "a", "line": ` + wp.Compact(c.line) + `, "body": "c"}]`}}
		a, msg := validate(postReview.fields, args)
		if msg != "" || len(a.comments) != 1 || a.comments[0].Line != c.n || a.comments[0].LineText != c.text {
			t.Errorf("line %v: %q %+v", c.line, msg, a.comments)
		}
	}
	if _, msg := validate(postReview.fields, wp.Obj{{K: "body", V: "b"}, {K: "verdict", V: "pass"},
		{K: "comments", V: []any{wp.Obj{{K: "path", V: "a"}, {K: "line", V: json.Number("1.5")}, {K: "body", V: "c"}}}}}); msg == "" {
		t.Error("a fractional line was accepted")
	}
}

// The SDK requires Accept to list both JSON and event streams; requests that list only one, or
// none, are answered all the same.
func TestAcceptHeaderIsNotRequired(t *testing.T) {
	h := newHarness(t)
	url := mcpServerOf(t, h)
	for _, accept := range []string{"", "application/json", "text/event-stream", "*/*"} {
		hd := headers("spec-gate", "")
		if accept != "" {
			hd.Set("Accept", accept)
		}
		a := rpcWith(t, url, hd, "tools/list", map[string]any{})
		if a.status != 200 || a.body["result"] == nil {
			t.Errorf("Accept %q: %d %s", accept, a.status, a.raw)
		}
	}
	a := rpcWith(t, url, headers("spec-gate", ""), "initialize", initializeParams())
	if a.status != 200 || a.body["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "kfactory" {
		t.Errorf("initialize: %d %s", a.status, a.raw)
	}
}

// -- end to end, with a signed JWT --

type jwksServer struct {
	srv    *httptest.Server
	caFile string
	set    atomic.Value // []byte
	hits   atomic.Int32
}

func newJWKSServer(t *testing.T) *jwksServer {
	j := &jwksServer{}
	j.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		j.hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write(j.set.Load().([]byte))
	}))
	t.Cleanup(j.srv.Close)
	j.caFile = filepath.Join(t.TempDir(), "ca.crt")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: j.srv.Certificate().Raw})
	if err := os.WriteFile(j.caFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return j
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func rsaJWK(kid string, k *rsa.PrivateKey) map[string]any {
	return map[string]any{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
		"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}
}

func ecJWK(kid string, k *ecdsa.PrivateKey) map[string]any {
	pad := func(b []byte) []byte { return append(make([]byte, 32-len(b)), b...) }
	return map[string]any{"kty": "EC", "kid": kid, "crv": "P-256",
		"x": b64(pad(k.X.Bytes())), "y": b64(pad(k.Y.Bytes()))}
}

func (j *jwksServer) publish(keys ...map[string]any) {
	data, _ := json.Marshal(map[string]any{"keys": keys})
	j.set.Store(data)
}

func sign(t *testing.T, method jwt.SigningMethod, kid string, key any, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(method, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func claimsFor(cfg Config, sid string) jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{"iss": cfg.JWTIssuer, "aud": cfg.JWTAudience, "sub": "actor/kfactory/session-" + sid,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}
}

func toolText(t *testing.T, a rpcAnswer) (string, bool) {
	t.Helper()
	res, isMap := a.body["result"].(map[string]any)
	if !isMap {
		t.Fatalf("no result: %s", a.raw)
	}
	return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"] == true
}

// TestEndToEndOverMCP drives /mcp with JSON-RPC as a client would: initialize, tools/list, one
// tool of each kind, a denied call, a forged token and an unknown key, with Actor JWTs signed by
// test keys whose key set is served over TLS, checked by the server's own verifier.
func TestEndToEndOverMCP(t *testing.T) {
	h := newHarness(t)
	j := newJWKSServer(t)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	j.publish(rsaJWK("rsa-1", rsaKey), ecJWK("ec-1", ecKey))
	cfg := testConfig()
	cfg.JWKSURL, cfg.JWKSCA = j.srv.URL+"/jwks", j.caFile
	h.s.cfg = cfg
	h.s.verify = newJWKSVerifier(cfg).Subject
	srv := httptest.NewServer(h.s.Handler())
	t.Cleanup(srv.Close)

	bearer := func(role, route, token string) http.Header {
		hd := headers(role, route)
		hd.Set("Authorization", "Bearer "+token)
		return hd
	}
	gateTok := sign(t, jwt.SigningMethodRS256, "rsa-1", rsaKey, claimsFor(cfg, sid["spec-gate"]))
	init := rpc(t, srv.URL, bearer("spec-gate", "", gateTok), "initialize", initializeParams())
	if init.status != 200 || init.body["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "kfactory" {
		t.Fatalf("initialize: %d %s", init.status, init.raw)
	}
	list := rpc(t, srv.URL, bearer("spec-gate", "", gateTok), "tools/list", map[string]any{})
	names := []string{}
	for _, tl := range list.body["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if len(names) != len(tools) {
		t.Fatalf("tools/list: %v", names)
	}

	call := func(role, tok, name string, args map[string]any) (string, bool) {
		a := rpc(t, srv.URL, bearer(role, "", tok), "tools/call", map[string]any{"name": name, "arguments": args})
		h.answers = append(h.answers, string(a.raw))
		return toolText(t, a)
	}
	expectOK := func(role, tok, name string, args map[string]any, want string) {
		text, isErr := call(role, tok, name, args)
		if isErr || !strings.Contains(text, want) {
			t.Fatalf("%s as %s: %v %s", name, role, isErr, text)
		}
	}
	expectOK("spec-gate", gateTok, "get_issue", map[string]any{}, `"title": "Add a guide"`)
	authorTok := sign(t, jwt.SigningMethodES256, "ec-1", ecKey, claimsFor(cfg, sid["author"]))
	expectOK("author", authorTok, "get_task", map[string]any{}, `"branch": "kfactory/issue-7"`)
	routerTok := sign(t, jwt.SigningMethodRS256, "rsa-1", rsaKey, claimsFor(cfg, sid["router"]))
	expectOK("router", routerTok, "set_route", map[string]any{"route_class": "low", "preview": false, "reasons": "docs"},
		`"accepted": true`)
	reviewerTok := sign(t, jwt.SigningMethodRS256, "rsa-1", rsaKey, claimsFor(cfg, sid["acceptance-tester"]))
	expectOK("acceptance-tester", reviewerTok, "post_review", map[string]any{"body": "Fine.", "verdict": "pass"}, `"status": "posted"`)

	// A gate calling an author tool is denied.
	if text, isErr := call("spec-gate", gateTok, "get_task", map[string]any{}); !isErr ||
		text != "Error executing tool get_task: get_task is not available to a role of kind gate" {
		t.Fatalf("denied: %v %s", isErr, text)
	}
	// A token signed by another key under a known kid, and a token for an unknown kid.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := sign(t, jwt.SigningMethodRS256, "rsa-1", other, claimsFor(cfg, sid["spec-gate"]))
	const unverified = "Error executing tool get_issue: caller identity cannot be verified"
	if text, isErr := call("spec-gate", forged, "get_issue", map[string]any{}); !isErr || text != unverified {
		t.Fatalf("forged: %v %s", isErr, text)
	}
	unknown := sign(t, jwt.SigningMethodRS256, "rsa-2", other, claimsFor(cfg, sid["spec-gate"]))
	if text, isErr := call("spec-gate", unknown, "get_issue", map[string]any{}); !isErr || text != unverified {
		t.Fatalf("unknown kid: %v %s", isErr, text)
	}
	logged := strings.Join(h.records, "\n")
	for _, want := range []string{"denied reason=jwt-invalid error=bad-signature",
		"denied reason=jwt-invalid error=unknown-kid"} {
		if !strings.Contains(logged, want) {
			t.Errorf("not logged: %s\n%s", want, logged)
		}
	}
	// Rotation: a new key published under a new kid is fetched when a token names it.
	j.publish(rsaJWK("rsa-2", other), ecJWK("ec-1", ecKey))
	h.s.verify = newJWKSVerifier(cfg).Subject // a fresh cache: the refetch cooldown is tested in identity_test.go
	expectOK("spec-gate", unknown, "get_issue", map[string]any{}, `"title": "Add a guide"`)
	for _, line := range h.records {
		if strings.Contains(line, gateTok) || strings.Contains(line, forged) {
			t.Fatal("a JWT reached the log")
		}
	}
}

// TestWritePathIdentityWithSignedJWT drives POST /author/change with signed JWTs: only an
// author session's own token with the author route's GitHub header gets past identity, and
// nothing reaches GitHub before it does.
func TestWritePathIdentityWithSignedJWT(t *testing.T) {
	h := newHarness(t)
	j := newJWKSServer(t)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	j.publish(rsaJWK("rsa-1", key))
	cfg := testConfig()
	cfg.JWKSURL, cfg.JWKSCA = j.srv.URL+"/jwks", j.caFile
	h.s.cfg = cfg
	h.s.verify = newJWKSVerifier(cfg).Subject

	withSub := func(sub string) jwt.MapClaims {
		c := claimsFor(cfg, sid["author"])
		c["sub"] = sub
		return c
	}
	author := sign(t, jwt.SigningMethodRS256, "rsa-1", key, claimsFor(cfg, sid["author"]))
	cases := []struct {
		name   string
		header http.Header
		want   int
	}{
		{"the author's own token", http.Header{"Authorization": {"Bearer " + author}}, 415},
		{"no token", http.Header{"Authorization": {""}}, 403},
		{"signed by another key", http.Header{"Authorization": {"Bearer " + sign(t, jwt.SigningMethodRS256, "rsa-1", other, claimsFor(cfg, sid["author"]))}}, 403},
		{"a worker acting for the actor", http.Header{"Authorization": {"Bearer " + sign(t, jwt.SigningMethodRS256, "rsa-1", key, withSub("worker-for-actor/kfactory/session-"+sid["author"]))}}, 403},
		{"a session of another namespace", http.Header{"Authorization": {"Bearer " + sign(t, jwt.SigningMethodRS256, "rsa-1", key, withSub("actor/elsewhere/session-"+sid["author"]))}}, 403},
		{"a gate session", http.Header{"Authorization": {"Bearer " + sign(t, jwt.SigningMethodRS256, "rsa-1", key, claimsFor(cfg, sid["spec-gate"]))}}, 403},
		{"the author's token without the author GitHub header", http.Header{"Authorization": {"Bearer " + author},
			"X-Github-Author-Token": {""}, "X-Github-Review-Token": {reviewToken}}, 403},
	}
	for _, c := range cases {
		// text/plain: a request that passes identity is then refused with 415, before any GitHub call.
		if r := h.postChange("author", []byte("x"), "text/plain", c.header); r.status != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, r.status, r.body, c.want)
		}
	}
	if calls := h.gh.CallsSnapshot(); len(calls) != 0 {
		t.Fatalf("GitHub was called: %v", calls)
	}
}
