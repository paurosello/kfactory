package controller

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// Installation tokens of the factory Apps. The App JWT is signed in Go (RS256), with no
// openssl binary. Tested by
// verifying a signature with the public key; no token has been minted from GitHub with it.

func b64url(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

// parseRSAKey reads a PEM private key in PKCS#1 ("RSA PRIVATE KEY") or PKCS#8 ("PRIVATE KEY") form.
func parseRSAKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("no PEM block in the key file")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("not a PKCS#1 or PKCS#8 RSA private key: %v", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the PKCS#8 key is not an RSA key")
	}
	return key, nil
}

// signAppJWT is the App JWT: {"alg": "RS256", "typ": "JWT"}, {"iat": t - 60, "exp": t + 540,
// "iss": "<app id>"}, signed with the App's private key.
func signAppJWT(appID string, keyPEM []byte, t int64) (string, error) {
	key, err := parseRSAKey(keyPEM)
	if err != nil {
		return "", err
	}
	headJSON, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}{"RS256", "JWT"})
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(struct {
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
		Iss string `json:"iss"`
	}{t - 60, t + 540, appID})
	if err != nil {
		return "", err
	}
	head := b64url(headJSON)
	body := b64url(claimsJSON)
	digest := sha256.Sum256([]byte(head + "." + body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return head + "." + body + "." + b64url(sig), nil
}

// defaultAppJWT reads the App's key file on every refresh, so a rotated key needs no restart.
func (c *Controller) defaultAppJWT(app string) (string, error) {
	a := c.cfg.Apps[app]
	keyPEM, err := os.ReadFile(a.KeyFile)
	if err != nil {
		return "", fmt.Errorf("signing with the %s App key failed: %s", app, truncate(err.Error(), 200))
	}
	token, err := signAppJWT(a.ID, keyPEM, int64(c.wall()))
	if err != nil {
		return "", fmt.Errorf("signing with the %s App key failed: %s", app, truncate(err.Error(), 200))
	}
	return token, nil
}

type installation struct {
	ID          int64             `json:"id"`
	AppSlug     string            `json:"app_slug"`
	SuspendedAt *string           `json:"suspended_at"`
	Permissions map[string]string `json:"permissions"`
}

// authorTokenPerms are the permissions of the token in the Secret kfactory-author-token (the
// /author/* route). Actions read, for the log of a failed GitHub Actions job in get_feedback, is
// asked for only when the author App's installation has it: GitHub refuses a token that asks
// for a permission the installation lacks, and that would stop every token.
func authorTokenPerms(inst installation) (map[string]string, bool) {
	perms := map[string]string{"issues": "write", "contents": "write", "pull_requests": "write",
		"statuses": "read", "checks": "read"}
	switch inst.Permissions["actions"] {
	case "read", "write":
		perms["actions"] = "read"
		return perms, true
	}
	return perms, false
}

type accessToken struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

// tokenScope lasts one refresh. The same repositories must work with every App
// because all sessions share the gateway and checkout Secrets.
type tokenScope struct {
	repos         []string
	installations map[string]installation
	jwt           map[string]string
}

// preflight checks even the first repository, which may itself be inaccessible.
// Only a repository with every App's installation can determine the shared IDs.
func (c *Controller) preflight() (tokenScope, error) {
	apps := c.cfg.appNames()
	scope := tokenScope{jwt: make(map[string]string)}
	for _, app := range apps {
		jwt, err := c.appJWT(app)
		if err != nil {
			return scope, err
		}
		scope.jwt[app] = jwt
	}
	for _, repo := range c.cfg.Repos {
		found := make(map[string]installation)
		for _, app := range apps {
			resp, err := c.ghRaw("GET", "/repos/"+repo+"/installation", nil, scope.jwt[app])
			if c.ctx.Err() != nil {
				return scope, c.ctx.Err()
			}
			var inst installation
			var reason string
			switch {
			case err != nil:
				reason = "installation lookup failed"
			case resp.Status == 404:
				reason = "GitHub 404, check the repository name and the App's selected repositories"
			case resp.Status != 200:
				reason = fmt.Sprintf("installation lookup returned GitHub %d", resp.Status)
			case json.Unmarshal(resp.Body, &inst) != nil || inst.ID <= 0:
				reason = "invalid installation response"
			case inst.SuspendedAt != nil:
				reason = "installation suspended"
			case scope.installations != nil && inst.ID != scope.installations[app].ID:
				reason = "different installation for the same owner"
			default:
				found[app] = inst
				continue
			}
			// Never print response bodies or credentials. A confirmed loss of
			// access also disallows fallback to previously minted tokens.
			if resp.Status == 403 || resp.Status == 404 || inst.SuspendedAt != nil {
				delete(c.tokenRepos, repo)
			}
			c.logf(fmt.Sprintf("%s: skipping repository: %s App: %s", repo, app, reason))
		}
		if len(found) == len(apps) {
			if scope.installations == nil {
				scope.installations = found
			}
			scope.repos = append(scope.repos, repo)
		}
	}
	if len(scope.repos) == 0 {
		return scope, errors.New("no watched repository passed all GitHub App installation checks")
	}
	return scope, nil
}

// refreshTokens mints the controller's own token, the Secrets' tokens and the merger's.
func (c *Controller) refreshTokens() error {
	scope, err := c.preflight()
	if err != nil {
		return err // never request a token with an empty repository list
	}
	names := repoNames(scope.repos)
	mint := func(app string, permissions map[string]string) (string, string, error) {
		var answer accessToken
		path := fmt.Sprintf("/app/installations/%d/access_tokens", scope.installations[app].ID)
		if err := c.github("POST", path, map[string]any{"repositories": names, "permissions": permissions}, scope.jwt[app], &answer); err != nil {
			return "", "", fmt.Errorf("%s App: %w", app, err)
		}
		if answer.Token == "" {
			return "", "", fmt.Errorf("GitHub gave no token for the %s App", app)
		}
		return answer.Token, answer.ExpiresAt, nil
	}
	authorPerms := map[string]string{"issues": "write", "contents": "write", "pull_requests": "write",
		"statuses": "read", "checks": "read"}
	own, e1, err := mint("author", authorPerms)
	if err != nil {
		return err
	}
	read, e2, err := mint("author", map[string]string{"contents": "read"})
	if err != nil {
		return err
	}
	routePerms, actions := authorTokenPerms(scope.installations["author"])
	author, e3, err := mint("author", routePerms)
	if err != nil {
		return err
	}
	review, e4, err := mint("reviewer", map[string]string{"contents": "read", "issues": "read",
		"pull_requests": "write", "statuses": "write"})
	if err != nil {
		return err
	}
	merger, e5, err := mint("merger", map[string]string{"pull_requests": "write", "contents": "write", "statuses": "write"})
	if err != nil {
		return err
	}
	gate, e6 := "", ""
	if _, ok := c.cfg.Apps["gate"]; ok { // it reads issues, comments on them and labels them, no more
		if gate, e6, err = mint("gate", map[string]string{"issues": "write"}); err != nil {
			return err
		}
	}
	// Mint the complete set before updating any Secret.
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + read))
	if err := c.kube.PutSecret("kfactory-git-read", map[string]string{"authorization": "Basic " + basic}); err != nil {
		return err
	}
	if err := c.kube.PutSecret("kfactory-author-token", map[string]string{"token": author}); err != nil {
		return err
	}
	if err := c.kube.PutSecret("kfactory-review-token", map[string]string{"token": review}); err != nil {
		return err
	}
	if gate != "" {
		if err := c.kube.PutSecret("kfactory-gate-token", map[string]string{"token": gate}); err != nil {
			return err
		}
	}
	c.tokens = map[string]string{"author": own, "merger": merger}
	c.logins = make(map[string]string)
	for app, inst := range scope.installations {
		if inst.AppSlug != "" {
			c.logins[app] = inst.AppSlug + "[bot]"
		}
	}
	c.tokenRepos = make(map[string]bool)
	for _, repo := range scope.repos {
		c.tokenRepos[repo] = true
	}
	delay := c.cfg.Refresh
	if len(scope.repos) < len(c.cfg.Repos) {
		delay = min(delay, 300) // recheck a skipped repository within five minutes
	}
	c.nextRefresh = c.wall() + float64(delay)
	c.logf(fmt.Sprintf("tokens minted: controller (author App) until %s; Secret kfactory-git-read until %s; "+
		"Secret kfactory-author-token until %s; Secret kfactory-review-token until %s; "+
		"merger (in memory) until %s", e1, e2, e3, e4, e5))
	if gate != "" {
		c.logf("token minted: Secret kfactory-gate-token (gate App) until " + e6)
	}
	if !actions {
		c.logf("the author App has no Actions: read permission: get_feedback gives the author no step or " +
			"log of a failed GitHub Actions job")
	}
	return nil
}
