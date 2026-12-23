package server

import (
	"github.com/paurosello/kfactory/internal/definition"

	"fmt"
	"strconv"
	"strings"
	"time"
)

// Config is every environment variable the server reads, with whether it is
// required and its default:
//
//	| Variable                      | Required | Default                             |
//	|-------------------------------|----------|-------------------------------------|
//	| KFACTORY_NAMESPACE            | yes      |                                     |
//	| KFACTORY_REPOS                | yes      |                                     |
//	| KFACTORY_JWT_ISSUER           | yes      |                                     |
//	| KFACTORY_JWT_AUDIENCE         | no       | kfactory-mcp                        |
//	| KFACTORY_JWKS_URL             | yes      |                                     |
//	| KFACTORY_JWKS_CA              | no       | /etc/kfactory/substrate-ca/ca.crt   |
//	| KFACTORY_KUBE_API             | no       | https://kubernetes.default.svc      |
//	| KFACTORY_AGENT_RESYNC_SECONDS | no       | 10                                  |
//	| KFACTORY_AUTHOR_BOT_LOGIN     | no       | (empty)                             |
//	| KFACTORY_GATE_BOT_LOGIN       | no       | (empty)                             |
//	| KFACTORY_REVIEW_BOT_LOGIN     | no       | (empty)                             |
//	| KFACTORY_GATEWAY_URL          | no       | (empty)                             |
//	| GITHUB_API                    | no       | https://api.github.com              |
//	| GITHUB_GRAPHQL                | no       | https://api.github.com/graphql      |
//	| PORT                          | no       | 3000                                |
//
// KFACTORY_NAMESPACE is also the namespace in the Actor JWT subject; KFACTORY_REPOS lists the
// repositories of the install (owner/name, separated by commas or spaces), and Agents naming
// another are not served. With an https
// KFACTORY_KUBE_API the service account token and CA are read from the pod. An empty bot login
// means no criteria (author) or no reviews (reviewer) are ever found; an empty gate login means the
// install has no gate App. KFACTORY_GATEWAY_URL is
// written into get_task's submit command; empty, the command uses $KFACTORY_GATEWAY from the
// sandbox's environment.
type Config struct {
	Namespace      string
	Repos          []string
	JWTIssuer      string
	JWTAudience    string
	JWKSURL        string
	JWKSCA         string
	KubeAPI        string
	Resync         time.Duration
	AuthorBotLogin string
	GateBotLogin   string // the gate's own App; "" when it uses the author App
	ReviewBotLogin string
	GatewayURL     string // without a trailing slash
	GitHubAPI      string
	GitHubGraphQL  string
	Port           int
}

// ConfigFromEnv reads the configuration; lookup is os.LookupEnv. A required variable must be set
// (it may be empty).
func ConfigFromEnv(lookup func(string) (string, bool)) (Config, error) {
	var missing []string
	req := func(k string) string {
		v, ok := lookup(k)
		if !ok {
			missing = append(missing, k)
		}
		return v
	}
	opt := func(k, def string) string {
		if v, ok := lookup(k); ok {
			return v
		}
		return def
	}
	namespace := req("KFACTORY_NAMESPACE")
	repos := req("KFACTORY_REPOS")
	c := Config{
		Namespace:      namespace,
		JWTIssuer:      req("KFACTORY_JWT_ISSUER"),
		JWKSURL:        req("KFACTORY_JWKS_URL"),
		JWTAudience:    opt("KFACTORY_JWT_AUDIENCE", "kfactory-mcp"),
		JWKSCA:         opt("KFACTORY_JWKS_CA", "/etc/kfactory/substrate-ca/ca.crt"),
		KubeAPI:        opt("KFACTORY_KUBE_API", "https://kubernetes.default.svc"),
		AuthorBotLogin: opt("KFACTORY_AUTHOR_BOT_LOGIN", ""),
		GateBotLogin:   opt("KFACTORY_GATE_BOT_LOGIN", ""),
		ReviewBotLogin: opt("KFACTORY_REVIEW_BOT_LOGIN", ""),
		GatewayURL:     strings.TrimRight(opt("KFACTORY_GATEWAY_URL", ""), "/"),
		GitHubAPI:      opt("GITHUB_API", "https://api.github.com"),
		GitHubGraphQL:  opt("GITHUB_GRAPHQL", "https://api.github.com/graphql"),
	}
	if len(missing) > 0 {
		return c, fmt.Errorf("missing environment variable(s): %s", strings.Join(missing, ", "))
	}
	list, err := definition.ParseRepos(repos)
	if err != nil {
		return c, fmt.Errorf("KFACTORY_REPOS: %w", err)
	}
	c.Repos = list
	resync, err := strconv.Atoi(strings.TrimSpace(opt("KFACTORY_AGENT_RESYNC_SECONDS", "10")))
	if err != nil {
		return c, fmt.Errorf("KFACTORY_AGENT_RESYNC_SECONDS is not an integer")
	}
	c.Resync = time.Duration(resync) * time.Second
	port, err := strconv.Atoi(strings.TrimSpace(opt("PORT", "3000")))
	if err != nil {
		return c, fmt.Errorf("PORT is not an integer")
	}
	c.Port = port
	return c, nil
}
