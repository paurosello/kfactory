package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The server does not rely on the gateway for identity: it verifies the Actor JWT again itself
// (signature against Substrate's key set, issuer, audience, expiry):
//
//   - the key set is fetched from KFACTORY_JWKS_URL, trusting only the CA in KFACTORY_JWKS_CA
//     (read on first use, so a missing file denies calls instead of stopping the server), with no
//     redirects and a 10 s timeout, and cached for 300 s;
//   - a token whose kid is not in the cached set makes one forced fetch, unless the last fetch is
//     younger than 30 s;
//   - a bad signature makes one forced fetch and a second try, at most once every 30 s (a key
//     rotated under the same kid);
//   - only a key with a kid and a "use" of "sig" (or none) signs; its algorithm is its "alg", or
//     ES256 for an EC P-256 key and RS256 for an RSA key; only RS256 and ES256 are accepted, and a
//     token must name its key's own algorithm;
//   - a key is dropped from the set when its "alg" does not fit its type, when it is an RSA key
//     under 2048 bits or with an exponent that is even or below 3, or when it is an EC key whose
//     "crv" is not P-256 or whose point is not on the curve;
//   - claims: exp, iss, aud and sub required, sub a string, 30 s of leeway.
//
// The JWKS fetch and the checks are covered by the unit tests with an httptest key set; Substrate
// itself has not been called by this code.

const (
	jwksLifespan = 300 * time.Second
	jwksCooldown = 30 * time.Second
	jwtLeeway    = 30 * time.Second
	minRSABits   = 2048
)

var jwtAlgorithms = map[string]bool{"RS256": true, "ES256": true}

// verifyError is a failed verification; reason is a short fixed name for the kind of failure,
// which is logged (the error itself may carry the key set's URL or claim values, and is not).
type verifyError struct {
	reason string
	err    error
}

func (e *verifyError) Error() string { return e.reason + ": " + e.err.Error() }
func (e *verifyError) Unwrap() error { return e.err }

type jwk struct {
	kid, alg string
	key      any
}

type jwksVerifier struct {
	url, caFile, issuer, audience string
	now                           func() time.Time

	mu          sync.Mutex
	client      *http.Client
	keys        []jwk // signing keys of the cached set
	cachedAt    time.Time
	lastFetch   time.Time // last successful fetch
	refetchedAt time.Time // last forced fetch after a bad signature
}

func newJWKSVerifier(cfg Config) *jwksVerifier {
	return &jwksVerifier{url: cfg.JWKSURL, caFile: cfg.JWKSCA, issuer: cfg.JWTIssuer, audience: cfg.JWTAudience, now: time.Now}
}

func (v *jwksVerifier) httpClient() (*http.Client, error) {
	if v.client != nil {
		return v.client, nil
	}
	pem, err := os.ReadFile(v.caFile)
	if err != nil {
		return nil, &verifyError{"ca-unreadable", err}
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, &verifyError{"ca-invalid", fmt.Errorf("no certificate in %s", v.caFile)}
	}
	v.client = &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, Proxy: http.ProxyFromEnvironment},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return v.client, nil
}

// fetch reads the key set; the caller holds mu.
func (v *jwksVerifier) fetch() error {
	client, err := v.httpClient()
	if err != nil {
		return err
	}
	resp, err := client.Get(v.url)
	if err != nil {
		return &verifyError{"jwks-unreachable", err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &verifyError{"jwks-unreachable", fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return &verifyError{"jwks-unreachable", err}
	}
	var set map[string]any
	if err := json.Unmarshal(raw, &set); err != nil {
		return &verifyError{"jwks-invalid", errors.New("the JWKS endpoint did not return a JSON object")}
	}
	keys, err := parseJWKS(set)
	if err != nil {
		return err
	}
	now := v.now()
	v.keys, v.cachedAt, v.lastFetch = keys, now, now
	return nil
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}

// parseJWKS keeps the usable keys (RSA, and EC on P-256), then the signing ones among them.
func parseJWKS(set map[string]any) ([]jwk, error) {
	list, _ := set["keys"].([]any)
	if len(list) == 0 {
		return nil, &verifyError{"jwks-no-keys", errors.New("the JWK Set did not contain any keys")}
	}
	var usable []jwk
	var uses []any
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		str := func(k string) string { s, _ := m[k].(string); return s }
		kty, alg, crv := str("kty"), str("alg"), str("crv")
		var key any
		switch kty {
		case "RSA":
			if alg != "" && alg != "RS256" && alg != "RS384" && alg != "RS512" {
				continue
			}
			n, err1 := b64int(str("n"))
			e, err2 := b64int(str("e"))
			if err1 != nil || err2 != nil || n.BitLen() < minRSABits ||
				!e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31-1 || e.Bit(0) == 0 {
				continue
			}
			key = &rsa.PublicKey{N: n, E: int(e.Int64())}
			if alg == "" {
				alg = "RS256"
			}
		case "EC":
			if crv != "P-256" || (alg != "" && alg != "ES256") {
				continue
			}
			x, err1 := base64.RawURLEncoding.DecodeString(str("x"))
			y, err2 := base64.RawURLEncoding.DecodeString(str("y"))
			if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
				continue
			}
			pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
			if err != nil { // not a point on the curve
				continue
			}
			key = pub
			if alg == "" {
				alg = "ES256"
			}
		default:
			continue
		}
		usable = append(usable, jwk{kid: str("kid"), alg: alg, key: key})
		uses = append(uses, m["use"])
	}
	if len(usable) == 0 {
		return nil, &verifyError{"jwks-no-keys", errors.New("the JWK Set did not contain any usable keys")}
	}
	var signing []jwk
	for i, k := range usable {
		if (uses[i] == nil || uses[i] == "sig") && k.kid != "" {
			signing = append(signing, k)
		}
	}
	if len(signing) == 0 {
		return nil, &verifyError{"jwks-no-signing-key", errors.New("the JWKS endpoint did not contain any signing keys")}
	}
	return signing, nil
}

func matchKid(keys []jwk, kid any) (jwk, bool) {
	for _, k := range keys {
		if s, isStr := kid.(string); isStr && k.kid == s {
			return k, true
		}
	}
	return jwk{}, false
}

// signingKey finds the key for a kid, fetching the set again when needed; the caller holds mu.
func (v *jwksVerifier) signingKey(kid any) (jwk, error) {
	if v.keys == nil || v.now().Sub(v.cachedAt) >= jwksLifespan {
		if err := v.fetch(); err != nil {
			return jwk{}, err
		}
	}
	if k, found := matchKid(v.keys, kid); found {
		return k, nil
	}
	if v.lastFetch.IsZero() || v.now().Sub(v.lastFetch) >= jwksCooldown {
		if err := v.fetch(); err != nil {
			return jwk{}, err
		}
		if k, found := matchKid(v.keys, kid); found {
			return k, nil
		}
	}
	return jwk{}, &verifyError{"unknown-kid", fmt.Errorf("unable to find a signing key that matches: %v", kid)}
}

func (v *jwksVerifier) decode(raw string) (jwt.MapClaims, error) {
	unverified, _, err := jwt.NewParser().ParseUnverified(raw, jwt.MapClaims{})
	if err != nil {
		return nil, &verifyError{"malformed", err}
	}
	v.mu.Lock()
	key, err := v.signingKey(unverified.Header["kid"])
	v.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// Only the key's own algorithm: a token whose header names another one is refused.
	if !jwtAlgorithms[key.alg] || unverified.Method == nil || unverified.Method.Alg() != key.alg {
		return nil, &verifyError{"bad-algorithm", errors.New(key.alg)}
	}
	claims := jwt.MapClaims{}
	_, err = jwt.NewParser(
		jwt.WithValidMethods([]string{key.alg}),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithLeeway(jwtLeeway),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(v.now),
	).ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return key.key, nil })
	if err != nil {
		return nil, &verifyError{jwtReason(err), err}
	}
	if _, has := claims["sub"]; !has {
		return nil, &verifyError{"missing-claim", errors.New("sub")}
	}
	return claims, nil
}

func jwtReason(err error) string {
	switch {
	case errors.Is(err, jwt.ErrTokenSignatureInvalid):
		return "bad-signature"
	case errors.Is(err, jwt.ErrTokenExpired):
		return "expired"
	case errors.Is(err, jwt.ErrTokenInvalidIssuer):
		return "bad-issuer"
	case errors.Is(err, jwt.ErrTokenInvalidAudience):
		return "bad-audience"
	case errors.Is(err, jwt.ErrTokenRequiredClaimMissing):
		return "missing-claim"
	case errors.Is(err, jwt.ErrTokenNotValidYet), errors.Is(err, jwt.ErrTokenUsedBeforeIssued):
		return "not-yet-valid"
	case errors.Is(err, jwt.ErrTokenUnverifiable):
		return "bad-algorithm"
	case errors.Is(err, jwt.ErrTokenMalformed):
		return "malformed"
	}
	return "invalid"
}

func (v *jwksVerifier) refetchKeys() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.refetchedAt.IsZero() && v.now().Sub(v.refetchedAt) < jwksCooldown {
		return false
	}
	v.refetchedAt = v.now()
	_ = v.fetch()
	return true
}

// Subject verifies the token and returns its subject. The error names only the kind of failure:
// the token and its claims are not trusted yet.
func (v *jwksVerifier) Subject(raw string) (string, error) {
	claims, err := v.decode(raw)
	if err != nil && errors.Is(err, jwt.ErrTokenSignatureInvalid) && v.refetchKeys() {
		claims, err = v.decode(raw)
	}
	if err != nil {
		return "", err
	}
	sub, isStr := claims["sub"].(string)
	if !isStr {
		return "", &verifyError{"bad-subject", errors.New("sub is not a string")}
	}
	return sub, nil
}
