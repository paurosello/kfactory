package server

// The environment variables and their defaults.

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{"KFACTORY_NAMESPACE": "kf", "KFACTORY_REPOS": "acme/shop",
		"KFACTORY_JWT_ISSUER": "https://issuer.example", "KFACTORY_JWKS_URL": "https://issuer.example/jwks",
		"KFACTORY_GATEWAY_URL": "http://gw.example:8080//"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c, err := ConfigFromEnv(lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Namespace: "kf", Repos: []string{"acme/shop"}, JWTIssuer: "https://issuer.example",
		JWKSURL: "https://issuer.example/jwks", JWTAudience: "kfactory-mcp", JWKSCA: "/etc/kfactory/substrate-ca/ca.crt",
		KubeAPI: "https://kubernetes.default.svc", GatewayURL: "http://gw.example:8080",
		GitHubAPI: "https://api.github.com", GitHubGraphQL: "https://api.github.com/graphql",
		Resync: 10 * time.Second, Port: 3000}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("%+v", c)
	}
	delete(env, "KFACTORY_REPOS")
	delete(env, "KFACTORY_JWKS_URL")
	if _, err := ConfigFromEnv(lookup); err == nil || !strings.Contains(err.Error(), "KFACTORY_REPOS, KFACTORY_JWKS_URL") {
		t.Fatal(err)
	}
	env["KFACTORY_REPOS"], env["KFACTORY_JWKS_URL"], env["PORT"] = "a/b", "u", "x"
	if _, err := ConfigFromEnv(lookup); err == nil {
		t.Fatal("PORT x accepted")
	}
	env["PORT"] = "3000"
	env["KFACTORY_REPOS"] = " acme/shop, acme/api\nacme/SHOP "
	if c, err := ConfigFromEnv(lookup); err != nil || !reflect.DeepEqual(c.Repos, []string{"acme/shop", "acme/api"}) {
		t.Fatalf("%v %v", c.Repos, err)
	}
	for _, bad := range []string{"", " , ", "shop", "acme/shop/x"} {
		env["KFACTORY_REPOS"] = bad
		if _, err := ConfigFromEnv(lookup); err == nil {
			t.Fatalf("KFACTORY_REPOS %q accepted", bad)
		}
	}
}
