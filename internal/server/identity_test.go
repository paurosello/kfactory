package server

// The Actor JWT check (identity.go) against a key set served over TLS, with a clock the tests
// move: the algorithms, the required claims, the 30 s leeway, the key set cache (300 s), the
// refetch for an unknown kid (at most every 30 s), the one refetch after a bad signature (at most
// every 30 s), the keys dropped from a set, the pinned fetch (CA, no redirects) and the reasons of
// the failures, which the server logs. A token and key set in Substrate's own form are accepted;
// Substrate itself is not called.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type verifierFixture struct {
	j      *jwksServer
	v      *jwksVerifier
	cfg    Config
	clock  time.Time
	rsaKey *rsa.PrivateKey
	ecKey  *ecdsa.PrivateKey
}

func newVerifierFixture(t *testing.T) *verifierFixture {
	f := &verifierFixture{j: newJWKSServer(t), clock: time.Now()}
	f.rsaKey, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.ecKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.j.publish(rsaJWK("rsa-1", f.rsaKey), ecJWK("ec-1", f.ecKey))
	f.cfg = testConfig()
	f.cfg.JWKSURL, f.cfg.JWKSCA = f.j.srv.URL+"/jwks", f.j.caFile
	f.v = newJWKSVerifier(f.cfg)
	f.v.now = func() time.Time { return f.clock }
	return f
}

func (f *verifierFixture) claims() jwt.MapClaims {
	return jwt.MapClaims{"iss": f.cfg.JWTIssuer, "aud": f.cfg.JWTAudience, "sub": "actor/kfactory/session-s1",
		"iat": f.clock.Unix(), "exp": f.clock.Add(5 * time.Minute).Unix()}
}

func failure(err error) string {
	var ve *verifyError
	if errors.As(err, &ve) {
		return ve.reason
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func TestJWTAcceptsRS256AndES256(t *testing.T) {
	f := newVerifierFixture(t)
	for _, tok := range []string{
		sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims()),
		sign(t, jwt.SigningMethodES256, "ec-1", f.ecKey, f.claims()),
	} {
		sub, err := f.v.Subject(tok)
		if err != nil || sub != "actor/kfactory/session-s1" {
			t.Fatalf("%q %v", sub, err)
		}
	}
	if n := f.j.hits.Load(); n != 1 {
		t.Fatalf("%d key set fetches, want 1 (cached)", n)
	}
}

func TestJWTClaimsAndAlgorithms(t *testing.T) {
	f := newVerifierFixture(t)
	with := func(change func(jwt.MapClaims)) string {
		c := f.claims()
		change(c)
		return sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, c)
	}
	cases := []struct {
		name, token, want string
	}{
		{"expired beyond the leeway", with(func(c jwt.MapClaims) { c["exp"] = f.clock.Add(-31 * time.Second).Unix() }), "expired"},
		{"expired within the leeway", with(func(c jwt.MapClaims) { c["exp"] = f.clock.Add(-20 * time.Second).Unix() }), ""},
		{"no exp", with(func(c jwt.MapClaims) { delete(c, "exp") }), "missing-claim"},
		{"no iss", with(func(c jwt.MapClaims) { delete(c, "iss") }), "missing-claim"},
		{"no aud", with(func(c jwt.MapClaims) { delete(c, "aud") }), "missing-claim"},
		{"no sub", with(func(c jwt.MapClaims) { delete(c, "sub") }), "missing-claim"},
		{"other issuer", with(func(c jwt.MapClaims) { c["iss"] = "https://elsewhere.example" }), "bad-issuer"},
		{"other audience", with(func(c jwt.MapClaims) { c["aud"] = "someone-else" }), "bad-audience"},
		{"audience list", with(func(c jwt.MapClaims) { c["aud"] = []string{"x", f.cfg.JWTAudience} }), ""},
		{"sub not a string", with(func(c jwt.MapClaims) { c["sub"] = 7 }), "bad-subject"},
		{"issued in the future", with(func(c jwt.MapClaims) { c["iat"] = f.clock.Add(time.Hour).Unix() }), "not-yet-valid"},
		{"RSA key named, EC algorithm", sign(t, jwt.SigningMethodES256, "rsa-1", f.ecKey, f.claims()), "bad-algorithm"},
		{"HS256 with the public key as secret", sign(t, jwt.SigningMethodHS256, "rsa-1", []byte("secret"), f.claims()), "bad-algorithm"},
		{"not a JWT", "a.b.c", "malformed"},
	}
	for _, c := range cases {
		_, err := f.v.Subject(c.token)
		if got := failure(err); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestJWTUnknownKidRefetchesAtMostEvery30Seconds(t *testing.T) {
	f := newVerifierFixture(t)
	if _, err := f.v.Subject(sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims())); err != nil {
		t.Fatal(err)
	}
	newKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	f.j.publish(rsaJWK("rsa-1", f.rsaKey), rsaJWK("rsa-2", newKey))
	tok := func() string { return sign(t, jwt.SigningMethodRS256, "rsa-2", newKey, f.claims()) }
	f.clock = f.clock.Add(10 * time.Second)
	if _, err := f.v.Subject(tok()); failure(err) != "unknown-kid" {
		t.Fatalf("within 30 s of the last fetch: %v", err)
	}
	if n := f.j.hits.Load(); n != 1 {
		t.Fatalf("%d fetches", n)
	}
	f.clock = f.clock.Add(25 * time.Second)
	if _, err := f.v.Subject(tok()); err != nil {
		t.Fatalf("after 30 s: %v", err)
	}
	if n := f.j.hits.Load(); n != 2 {
		t.Fatalf("%d fetches", n)
	}
	// The set is fetched again once it is 300 s old.
	f.clock = f.clock.Add(301 * time.Second)
	if _, err := f.v.Subject(tok()); err != nil {
		t.Fatal(err)
	}
	if n := f.j.hits.Load(); n != 3 {
		t.Fatalf("%d fetches", n)
	}
}

func TestJWTBadSignatureRefetchesOncePer30Seconds(t *testing.T) {
	f := newVerifierFixture(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := sign(t, jwt.SigningMethodRS256, "rsa-1", other, f.claims())
	if _, err := f.v.Subject(forged); failure(err) != "bad-signature" {
		t.Fatal(err)
	}
	if n := f.j.hits.Load(); n != 2 { // the first fetch, then the refetch after the bad signature
		t.Fatalf("%d fetches", n)
	}
	if _, err := f.v.Subject(forged); failure(err) != "bad-signature" {
		t.Fatal(err)
	}
	if n := f.j.hits.Load(); n != 2 {
		t.Fatalf("%d fetches: refetched again within 30 s", n)
	}
	// A rotated key under the same kid is picked up by that refetch.
	f.clock = f.clock.Add(31 * time.Second)
	f.j.publish(rsaJWK("rsa-1", other))
	if _, err := f.v.Subject(sign(t, jwt.SigningMethodRS256, "rsa-1", other, f.claims())); err != nil {
		t.Fatal(err)
	}
}

func TestJWTKeySetProblems(t *testing.T) {
	f := newVerifierFixture(t)
	tok := sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims())
	cases := []struct {
		name string
		set  string
		want string
	}{
		{"no keys", `{"keys": []}`, "jwks-no-keys"},
		{"no usable key", `{"keys": [{"kty": "oct", "k": "c2VjcmV0", "kid": "x"}]}`, "jwks-no-keys"},
		{"no signing key", `{"keys": [{"kty": "RSA", "kid": "rsa-1", "use": "enc", "n": "` + b64(f.rsaKey.N.Bytes()) + `", "e": "AQAB"}]}`, "jwks-no-signing-key"},
		{"not JSON", `<html>`, "jwks-invalid"},
	}
	for _, c := range cases {
		f.j.set.Store([]byte(c.set))
		v := newJWKSVerifier(f.cfg)
		if _, err := v.Subject(tok); failure(err) != c.want {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		}
	}
	cfg := f.cfg
	cfg.JWKSCA = "/nonexistent/ca.crt"
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "ca-unreadable" {
		t.Errorf("missing CA: %v", err)
	}
	cfg = f.cfg
	cfg.JWKSURL = "https://127.0.0.1:9/jwks"
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "jwks-unreachable" {
		t.Errorf("unreachable: %v", err)
	}
}

func TestJWTTokenShapes(t *testing.T) {
	f := newVerifierFixture(t)
	with := func(change func(jwt.MapClaims)) string {
		c := f.claims()
		change(c)
		return sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, c)
	}
	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, f.claims())
	unsigned.Header["kid"] = "rsa-1"
	none, err := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	noKid, err := jwt.NewWithClaims(jwt.SigningMethodRS256, f.claims()).SignedString(f.rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, token, want string
	}{
		{"alg none", none, "bad-algorithm"},
		{"no kid", noKid, "unknown-kid"},
		{"nbf beyond the leeway", with(func(c jwt.MapClaims) { c["nbf"] = f.clock.Add(31 * time.Second).Unix() }), "not-yet-valid"},
		{"nbf within the leeway", with(func(c jwt.MapClaims) { c["nbf"] = f.clock.Add(20 * time.Second).Unix() }), ""},
		{"signature stripped", strings.Join(strings.Split(with(func(jwt.MapClaims) {}), ".")[:2], ".") + ".", "bad-signature"},
	}
	for _, c := range cases {
		_, err := f.v.Subject(c.token)
		if got := failure(err); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestJWTSubstrateShapedToken is a token and a key set in the form Substrate writes them
// (internal/localjwtauthority/jwks.go and the actor JWT minted by ate-api): every key with kid,
// "use": "sig" and alg; aud a list; nbf, iat, jti, cnf and the actor.ate.dev claim present.
func TestJWTSubstrateShapedToken(t *testing.T) {
	f := newVerifierFixture(t)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	point, err := ecKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	f.j.set.Store([]byte(`{"keys":[{"kty":"EC","kid":"Gx1d","use":"sig","alg":"ES256","crv":"P-256","x":"` +
		b64(point[1:33]) + `","y":"` + b64(point[33:65]) + `"}]}`))
	now := f.clock.Truncate(time.Second)
	claims := jwt.MapClaims{
		"iss": f.cfg.JWTIssuer, "sub": "actor/kfactory/session-s1", "aud": []string{f.cfg.JWTAudience},
		"exp": now.Add(10 * time.Minute).Unix(), "nbf": now.Add(-time.Minute).Unix(), "iat": now.Unix(),
		"jti": "c2f3", "cnf": map[string]any{"x5t#S256": "q83v"},
		"actor.ate.dev": map[string]any{"atespace": "kfactory", "actorName": "session-s1", "actorUID": "u-1"},
	}
	sub, err := f.v.Subject(sign(t, jwt.SigningMethodES256, "Gx1d", ecKey, claims))
	if err != nil || sub != "actor/kfactory/session-s1" {
		t.Fatalf("%q %v", sub, err)
	}
}

// Keys whose parameters do not fit are dropped from the set, so a token cannot be checked
// against them.
func TestJWKSDropsUnfitKeys(t *testing.T) {
	f := newVerifierFixture(t)
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	ecPoint := ecJWK("ec-1", f.ecKey)
	rsaWith := func(change func(map[string]any)) map[string]any {
		k := rsaJWK("rsa-1", f.rsaKey)
		change(k)
		return k
	}
	ecWith := func(change func(map[string]any)) map[string]any {
		k := ecJWK("ec-1", f.ecKey)
		change(k)
		return k
	}
	cases := []struct {
		name string
		key  map[string]any
	}{
		{"RSA under 2048 bits", rsaJWK("rsa-1", weak)},
		{"RSA exponent 1", rsaWith(func(k map[string]any) { k["e"] = b64([]byte{1}) })},
		{"RSA even exponent", rsaWith(func(k map[string]any) { k["e"] = b64([]byte{1, 0, 0}) })},
		{"RSA key with an EC algorithm", rsaWith(func(k map[string]any) { k["alg"] = "ES256" })},
		{"RSA key with an HMAC algorithm", rsaWith(func(k map[string]any) { k["alg"] = "HS256" })},
		{"EC key with an RSA algorithm", ecWith(func(k map[string]any) { k["alg"] = "RS256" })},
		{"EC key without crv", ecWith(func(k map[string]any) { delete(k, "crv") })},
		{"EC key on P-384", ecWith(func(k map[string]any) { k["crv"] = "P-384" })},
		{"EC point off the curve", ecWith(func(k map[string]any) { k["y"] = ecPoint["x"] })},
		{"EC coordinate too short", ecWith(func(k map[string]any) { k["x"] = b64(make([]byte, 31)) })},
	}
	for _, c := range cases {
		f.j.publish(c.key)
		if _, err := newJWKSVerifier(f.cfg).Subject(sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims())); failure(err) != "jwks-no-keys" {
			t.Errorf("%s: %v, want jwks-no-keys", c.name, err)
		}
	}
	// An unfit key beside a good one leaves the good one in use.
	f.j.publish(rsaJWK("rsa-weak", weak), rsaJWK("rsa-1", f.rsaKey))
	v := newJWKSVerifier(f.cfg)
	if _, err := v.Subject(sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims())); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Subject(sign(t, jwt.SigningMethodRS256, "rsa-weak", weak, f.claims())); failure(err) != "unknown-kid" {
		t.Fatalf("token from the dropped key: %v", err)
	}
}

// The key set is fetched only from the configured URL, over TLS with the configured CA.
func TestJWKSFetchIsPinned(t *testing.T) {
	f := newVerifierFixture(t)
	tok := sign(t, jwt.SigningMethodRS256, "rsa-1", f.rsaKey, f.claims())

	// A redirect is not followed, even to a server the CA trusts.
	redirect := httptest.NewTLSServer(http.RedirectHandler(f.j.srv.URL+"/jwks", http.StatusFound))
	t.Cleanup(redirect.Close)
	cfg := f.cfg
	cfg.JWKSURL = redirect.URL + "/jwks"
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "jwks-unreachable" {
		t.Errorf("redirect: %v", err)
	}
	if n := f.j.hits.Load(); n != 0 {
		t.Errorf("the redirect was followed: %d fetches", n)
	}

	// Another status than 200.
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(gone.Close)
	cfg.JWKSURL = gone.URL + "/jwks"
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "jwks-unreachable" {
		t.Errorf("404: %v", err)
	}

	// A server certificate the configured CA did not sign.
	cfg = f.cfg
	cfg.JWKSCA = writeOtherCA(t)
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "jwks-unreachable" {
		t.Errorf("other CA: %v", err)
	}
	if n := f.j.hits.Load(); n != 0 {
		t.Errorf("the key set was read over an untrusted connection: %d fetches", n)
	}

	// A CA file that holds no certificate is refused before any fetch.
	cfg = f.cfg
	cfg.JWKSCA = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(cfg.JWKSCA, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newJWKSVerifier(cfg).Subject(tok); failure(err) != "ca-invalid" {
		t.Errorf("CA without a certificate: %v", err)
	}
}

func writeOtherCA(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "other-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "other-ca.crt")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}
