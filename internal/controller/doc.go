// Package controller is `kfactory controller`.
// It takes the labelled issues of the watched GitHub repositories (KFACTORY_REPOS) to a pull
// request ready for a person (or merged, for the classes listed in KFACTORY_AUTO_CLASSES) by
// driving kagent Agents through the stages of each repository's definition (.kfactory/). A
// repository without .kfactory/factory.yaml has an invalid definition: no issue starts there
// until `kfactory init` has created one. One Controller works on one repository; the
// first one runs the loop and the others are its peers (Controller.peers).
//
// # Configuration
//
// The environment variables and their defaults (the definition is not configured: it is each
// repository's .kfactory/):
//
//	KFACTORY_NAMESPACE              namespace; the ServiceAccount namespace file when unset or empty
//	KFACTORY_REPOS                  owner/name list, one owner, comma or space separated (required)
//	KFACTORY_REVIEW_BOT_LOGIN       the reviewer App's login (required)
//	KFACTORY_{AUTHOR,REVIEWER,MERGER}_APP_ID   App ids (required)
//	KFACTORY_{AUTHOR,REVIEWER,MERGER}_APP_KEY  key files, /etc/kfactory/<app>/private-key.pem
//	KFACTORY_GITHUB_API             https://api.github.com (GraphQL at <api>/graphql)
//	KFACTORY_KUBE_API               https://kubernetes.default.svc; overrides the in-cluster host
//	KFACTORY_KAGENT_URL             kagent controller URL (required)
//	KFACTORY_KAGENT_TOKEN_FILE      /var/run/secrets/kagent/token (projected token, read per call)
//	KFACTORY_POLL_SECONDS           15
//	KFACTORY_WEBHOOK_PORT           0 (polling); otherwise POST /webhook on this port
//	KFACTORY_WEBHOOK_SECRET_FILE    /etc/kfactory/webhook/secret
//	KFACTORY_RESYNC_SECONDS         300 (webhook mode; 0 for none)
//	KFACTORY_TOKEN_REFRESH_SECONDS  1800
//	KFACTORY_TURN_TIMEOUT_SECONDS   1800
//	KFACTORY_READY_TIMEOUT_SECONDS  360
//	KFACTORY_MAX_ATTEMPTS           3
//	KFACTORY_RETRY_BACKOFF_SECONDS  60
//	KFACTORY_AUTO_CLASSES           "" (comma separated: low, security-patch)
//	KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME optional local Harness for reviewer/acceptance-tester
//	KFACTORY_HARNESS_NAME          kfactory (existing local Harness)
//	KFACTORY_RUNS_ENABLED          false (Helm sets true by default)
//	KFACTORY_RUNS_RETENTION_DAYS   30 (1..3650 days for terminal runs)
//	KFACTORY_RUNS_INCLUDE_TITLES   false (opt in to storing issue titles)
//	KFACTORY_ISSUE_WORKERS         1 (1..16 concurrent issues)
//	KFACTORY_FEATURES_ENABLED      false (build sub-issues on feature branches where the definition has features)
//	KFACTORY_AGENT_TEMPLATES        JSON map of kind or reviewer/<role> to local AgentTemplate name (default {})
//	KFACTORY_MODEL_CONFIG           kfactory-model (the ModelConfig of `model: default` for inline roles)
//	KFACTORY_SECURITY_MODEL_CONFIG  kfactory-security-model (the ModelConfig of `model: security`)
//	KFACTORY_STEP_MODELS            JSON map of kind or reviewer/<role> to {modelConfig, harness} for inline roles (default {})
//	KFACTORY_TOOLING_IMAGES         "" (comma-separated image repository prefixes the definition's tooling images may use)
//	KFACTORY_GATEWAY_URL            "" (replaces ${KFACTORY_GATEWAY} in role prompts)
//
// # Layout
//
// The decision is nextStep (step.go), a pure function over a View; reconcile.go gathers the view
// and executes the step. feature.go holds the feature branches: planFeature, pure too, and the reading of
// sub-issues and their dependencies. GitHub is net/http (github.go), App JWTs are signed with RS256 in Go
// (tokens.go), kagent is gRPC-Web with hand-written protobuf plus A2A JSON-RPC (kagent.go), and
// Kubernetes is client-go behind the Kube interface (kube.go). The rule packages (definition,
// policy, merge) supply the definition, patch evidence and merge checks.
//
// # What is tested
//
// The tests cover nextStep as a table, and the controller end to end
// against an in-memory world (world_test.go) that fakes GitHub and kagent at the
// http.RoundTripper level, so the real wire code runs, and fakes Kubernetes at the Kube interface.
// The protobuf encoding is checked against pinned wire bytes, and
// the JWT is verified with the public key. kubeClient's requests (methods, paths, merge patches, the create and patch
// fallbacks) are checked against an httptest server in the http:// mode. Not tested: the
// in-cluster https:// mode, a real API server, and anything against the real GitHub or kagent. On a cluster this package has taken one issue to kfactory/decision
// (no gate stage, class low, round 1, shadow merge); the other paths have not run there.
package controller
