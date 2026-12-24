---
title: "Environment variables"
weight: 50
---

# Environment variables

The controller and MCP server are configured by environment variables, nearly all named `KFACTORY_*`. The
Helm chart sets them from [Helm values](../helm-values); you only need this page when running
the binary yourself or debugging a rendered Deployment. The defaults below are the binary's,
used when a variable is unset.

## `kfactory controller`

| Variable | Helm value | Meaning |
| --- | --- | --- |
| `KFACTORY_RUNS_ENABLED` | `runs.enabled` | Publish run status and prune terminal records. Binary default `false`, chart default `true`. |
| `KFACTORY_RUNS_RETENTION_DAYS` | `runs.retentionDays` | Terminal run retention in days, 1–3650. Default `30`. |
| `KFACTORY_RUNS_INCLUDE_TITLES` | `runs.includeTitles` | Include issue titles in run summaries. Default `false`. |
| `KFACTORY_NAMESPACE` | (the pod's namespace) | Namespace of the Agents, Secrets and ConfigMap. Unset or empty: read from the pod's ServiceAccount. |
| `KFACTORY_REPOS` | `github.repositories` | The watched repositories, `owner/name`, separated by commas or spaces, all of one owner. |
| `KFACTORY_REVIEW_BOT_LOGIN` | `github.apps.reviewer.botLogin` | Only this bot's reviews count. |
| `KFACTORY_AUTHOR_APP_ID` | `github.apps.author.appId` | Author App ID. |
| `KFACTORY_AUTHOR_APP_KEY` | (mounted `keySecret`) | Path to the author App's private key. Default `/etc/kfactory/author/private-key.pem`. |
| `KFACTORY_REVIEWER_APP_ID` | `github.apps.reviewer.appId` | Reviewer App ID. |
| `KFACTORY_REVIEWER_APP_KEY` | (mounted `keySecret`) | Path to the reviewer App's private key. Default `/etc/kfactory/reviewer/private-key.pem`. |
| `KFACTORY_MERGER_APP_ID` | `github.apps.merger.appId` | Merger App ID. |
| `KFACTORY_MERGER_APP_KEY` | (mounted `keySecret`) | Path to the merger App's private key. Default `/etc/kfactory/merger/private-key.pem`. |
| `KFACTORY_GATE_APP_ID` | `github.apps.gate.appId` | Gate App ID. Empty (default): the gate uses the author App. |
| `KFACTORY_GATE_APP_KEY` | (mounted `keySecret`) | Path to the gate App's private key. Default `/etc/kfactory/gate/private-key.pem`. |
| `KFACTORY_GITHUB_API` | `github.apiUrl` | GitHub REST base URL; GraphQL is `<this>/graphql`. Default `https://api.github.com`. |
| `KFACTORY_KUBE_API` | `kubeApi` | Kubernetes API URL. Unset: the in-cluster address. An `https` URL uses the pod's ServiceAccount token and CA, so the process must run in a pod. An `http` URL is called without credentials. |
| `KFACTORY_KAGENT_URL` | `kagent.url` | kagent controller URL. |
| `KFACTORY_KAGENT_TOKEN_FILE` | (projected token) | ServiceAccount token for kagent (audience `kagent-invocation`). Default `/var/run/secrets/kagent/token`. |
| `KFACTORY_POLL_SECONDS` | `controller.pollSeconds` | Poll interval. Default `15`. |
| `KFACTORY_WEBHOOK_PORT` | `controller.webhook.port` | Webhook port; `0` (default) means polling only. The chart sets `0` unless `controller.webhook.enabled`. |
| `KFACTORY_WEBHOOK_SECRET_FILE` | (mounted `controller.webhook.secret`) | Path to the webhook shared secret. Default `/etc/kfactory/webhook/secret`. |
| `KFACTORY_RESYNC_SECONDS` | `controller.webhook.resyncSeconds` | Full-pass interval in webhook mode. Default `300`. |
| `KFACTORY_TOKEN_REFRESH_SECONDS` | `controller.tokenRefreshSeconds` | Token minting interval. Default `1800`. |
| `KFACTORY_TURN_TIMEOUT_SECONDS` | `controller.turnTimeoutSeconds` | Turn time limit. Default `1800`. |
| `KFACTORY_READY_TIMEOUT_SECONDS` | `controller.readyTimeoutSeconds` | Agent Ready time limit. Default `360`. |
| `KFACTORY_MAX_ATTEMPTS` | `controller.maxAttempts` | Sessions per turn. Default `3`. |
| `KFACTORY_RETRY_BACKOFF_SECONDS` | `controller.retryBackoffSeconds` | First retry delay; doubles per attempt. Default `60`. |
| `KFACTORY_AUTO_CLASSES` | `merge.autoClasses` | Comma-separated classes merged automatically: `low`, `security-patch`, `normal`, `sensitive`. Empty by default. |
| `KFACTORY_FEATURES_ENABLED` | `features.enabled` | `true` lets a repository that sets `features.parallel` run sub-issues on a feature branch. Only `true` and `false` are accepted. Default `false`. |
| `KFACTORY_HARNESS_NAME` | `existingHarness` | Harness for new Agents. Default `kfactory`. |
| `KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME` | `acceptanceTesterHarness` | Harness for the `acceptance-tester` reviewer only. Empty inherits. |
| `KFACTORY_ISSUE_WORKERS` | `controller.issueWorkers` | Concurrent issues per pass, 1 to 16. Default 1. |
| `KFACTORY_AGENT_TEMPLATES` | `controller.agentTemplates` | JSON object binding kinds to AgentTemplates. Default `{}`. |
| `KFACTORY_MODEL_CONFIG` | `model.existingModelConfig` | ModelConfig of inline roles with `model: default`. Default `kfactory-model`. |
| `KFACTORY_SECURITY_MODEL_CONFIG` | `securityModel.existingModelConfig` | ModelConfig of inline roles with `model: security`. Default `kfactory-security-model`. |
| `KFACTORY_STEP_MODELS` | `stepModels` | JSON object of step (`gate`, `author`, `router`, `reviewer`, `reviewer/<role>`) to `{"modelConfig": <name>, "harness": <name>}`, `harness` optional. Used for inline roles; a bound template wins. Default `{}`. |
| `KFACTORY_TOOLING_IMAGES` | `tooling.allowedImages` | Comma-separated image repository prefixes that a definition's `tooling.images` may use. Empty (default): tooling is ignored. |
| `KFACTORY_GATEWAY_URL` | `gateway.url` | Replaces `${KFACTORY_GATEWAY}` in role prompts. Empty by default: no replacement. |

`KFACTORY_REPOS`, `KFACTORY_REVIEW_BOT_LOGIN`, the author, reviewer and merger `KFACTORY_*_APP_ID` and
`KFACTORY_KAGENT_URL` are required; the controller refuses to start without them.

## `kfactory mcp-server`

| Variable | Helm value | Meaning |
| --- | --- | --- |
| `KFACTORY_NAMESPACE` | (the pod's namespace) | Namespace of the Agents and the definition ConfigMap. |
| `KFACTORY_REPOS` | `github.repositories` | The watched repositories; Agents of any other repository are not served. |
| `KFACTORY_JWT_ISSUER` | `substrate.issuer` | Expected issuer of session JWTs. |
| `KFACTORY_JWT_AUDIENCE` | `mcpServer.audience` | Expected audience. Default `kfactory-mcp`. |
| `KFACTORY_JWKS_URL` | `substrate.idp.*` | Where the issuer's keys are read. |
| `KFACTORY_JWKS_CA` | (Substrate CA bundle) | CA certificate for the JWKS endpoint. Default `/etc/kfactory/substrate-ca/ca.crt`. |
| `KFACTORY_KUBE_API` | `kubeApi` | Kubernetes API URL. Default `https://kubernetes.default.svc`. An `https` URL uses the pod's ServiceAccount token and CA, so the process must run in a pod. An `http` URL is called without credentials. |
| `KFACTORY_AGENT_RESYNC_SECONDS` | `mcpServer.agentResyncSeconds` | Agent list interval. Default `10`. |
| `KFACTORY_AUTHOR_BOT_LOGIN` | `github.apps.author.botLogin` | Only this bot's "Acceptance criteria" comment, or the gate App's, counts. Empty (default): none is found. |
| `KFACTORY_GATE_BOT_LOGIN` | `github.apps.gate.botLogin` | The gate App's bot. Empty (default): the install has no gate App. |
| `KFACTORY_REVIEW_BOT_LOGIN` | `github.apps.reviewer.botLogin` | Only this bot's reviews count. Empty (default): none is found. |
| `KFACTORY_GATEWAY_URL` | `gateway.url` | Written into the author's submit command. Empty (default): the command uses `$KFACTORY_GATEWAY` from the sandbox. |
| `GITHUB_API` | `github.apiUrl` | GitHub REST base URL. Default `https://api.github.com`. |
| `GITHUB_GRAPHQL` | `github.apiUrl` + `/graphql` | GitHub GraphQL URL. Default `https://api.github.com/graphql`. |
| `PORT` | (fixed `3000`) | The port the server listens on. Default `3000`. |

`KFACTORY_NAMESPACE`, `KFACTORY_REPOS`, `KFACTORY_JWT_ISSUER` and `KFACTORY_JWKS_URL` are
required; the server refuses to start without them.

## `kfactory web`

The dashboard reads Agents and run history from Kubernetes. It needs no GitHub credentials.
See [dashboard settings](../helm-values#read-only-dashboard).
