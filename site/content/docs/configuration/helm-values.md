---
title: "Helm values"
weight: 40
---

# Helm values

The `kfactory` chart installs one factory for one or more repositories of one owner into one namespace. This page
lists every value. The chart's
[`values.yaml`](https://github.com/paurosello/kfactory/blob/main/chart/kfactory/values.yaml)
holds the same list with comments, and
[`values.example.yaml`](https://github.com/paurosello/kfactory/blob/main/chart/kfactory/values.example.yaml)
is a starting point for your own file.

> [!NOTE]
> **What is not a value.** Labels, required checks, the round limit and the checks
> timeout are part of the [repository definition](../definition), read from
> `.kfactory/factory.yaml` on the default branch. What the factory *does* lives in the
> repository; what it *may do* (tokens, merge rules, timeouts, models) lives here.

## Required values

The chart refuses to install, with a message naming the value, until these are set:

- `image.repository`
- `github.repositories`
- `github.apps.author.appId`, `github.apps.reviewer.appId`, `github.apps.merger.appId`
- `github.apps.author.botLogin`, `github.apps.reviewer.botLogin`
- `model.name`, or `model.existingModelConfig` (neither with `createModels: false`)
- `substrate.workerPool.image` and `substrate.snapshotLocation`, unless `existingHarness` is set
- `substrate.caBundle`, when the chart is rendered without cluster access, as Argo CD and
  `helm template` do

You also create the Secrets the values name: the GitHub App private keys and the model
provider's API key. The chart never creates a Secret.

An App ID may be written with or without quotes. The chart refuses one that is not a positive
whole number in plain digits.

## GitHub

| Key | Default | Description |
| --- | --- | --- |
| `github.repositories` | `[]` | The repositories this install works on, each `owner/name`, all of one owner. Every GitHub App is installed on each, and the token Secrets cover every one of them. |
| `github.apiUrl` | `https://api.github.com` | GitHub REST base URL. GraphQL is `<apiUrl>/graphql`. |
| `github.apps.author.appId` | `""` | ID of the author App. |
| `github.apps.author.botLogin` | `""` | The author App's login as it appears on comments, `<app-slug>[bot]`. Only its "Acceptance criteria" comment, or the gate App's, counts; empty means criteria are never found. |
| `github.apps.author.keySecret` | `{name: kfactory-author-app-key, key: private-key.pem}` | Existing Secret holding the App's private key (PEM). |
| `github.apps.reviewer.appId` | `""` | ID of the reviewer App. |
| `github.apps.reviewer.botLogin` | `""` | The reviewer App's login, `<app-slug>[bot]`. Only its reviews are counted. |
| `github.apps.reviewer.keySecret` | `{name: kfactory-reviewer-app-key, key: private-key.pem}` | Existing Secret holding the App's private key. |
| `github.apps.merger.appId` | `""` | ID of the merger App. Its token stays in the controller's memory; no gateway route carries it. |
| `github.apps.merger.keySecret` | `{name: kfactory-merger-app-key, key: private-key.pem}` | Existing Secret holding the App's private key. |
| `github.apps.gate.appId` | `""` | ID of the optional gate App, under whose name the spec gate comments on issues. Empty: it comments as the author App. |
| `github.apps.gate.botLogin` | `""` | The gate App's login, `<app-slug>[bot]`. Required with `github.apps.gate.appId`. |
| `github.apps.gate.keySecret` | `{name: kfactory-gate-app-key, key: private-key.pem}` | Existing Secret holding the App's private key. |

The permissions each App needs are listed under
[Install: GitHub Apps](../../getting-started/install#github-apps).

## kagent and Kubernetes

| Key | Default | Description |
| --- | --- | --- |
| `kagent.url` | `http://kagent-controller.kagent.svc.cluster.local:8083` | The kagent controller as reached from this namespace. The controller signs in with a projected ServiceAccount token (audience `kagent-invocation`), so kagent must run with `config.server.auth.serviceAccount.authority` set. |
| `kubeApi` | `https://kubernetes.default.svc` | The Kubernetes API as the controller and MCP server reach it. |

## Models

Each role says `model: default` or `model: security`. The chart turns these two values
into the ModelConfigs `kfactory-model` and `kfactory-security-model`, or uses existing
ModelConfigs that the platform team owns.

| Key | Default | Description |
| --- | --- | --- |
| `model.existingModelConfig` | `""` | An existing ModelConfig in this namespace for `model: default`. The chart then creates no `kfactory-model`; the other `model` fields only serve as the fallbacks of `securityModel` and `stepModels`. |
| `model.provider` | `Anthropic` | Model provider. |
| `model.name` | `""` | Model name. |
| `model.apiKeySecret` | `{name: kfactory-model, key: api-key}` | Existing Secret with the provider's API key. |
| `model.extra` | `{}` | Anything else for the ModelConfig spec, for example `anthropic: {baseUrl: http://...}`. |
| `securityModel.existingModelConfig` | `""` | An existing ModelConfig in this namespace for `model: security`. The chart then creates no `kfactory-security-model`. |
| `securityModel.provider` | `""` | Provider for roles with `model: security`. |
| `securityModel.name` | `""` | Model for roles with `model: security`. |
| `securityModel.apiKeySecret` | `{name: "", key: ""}` | API key Secret for the security model. |
| `securityModel.extra` | `{}` | Extra ModelConfig spec for the security model. |

Every empty `securityModel` field takes the value of the same field in `model`, so by default
both ModelConfigs point at the same model. With every field empty and `model.existingModelConfig` set, the
security roles use that same existing ModelConfig.

### A model per step

`stepModels` gives one step its own model, in place of `model` and `securityModel`, and
optionally its own harness. Use it, for example, to let OpenAI models review while Anthropic
models write.

| Key | Default | Description |
| --- | --- | --- |
| `stepModels` | `{}` | Map of step to model. Keys: `gate`, `author`, `router`, `reviewer`, and `reviewer/<role>`, which wins over `reviewer`. |
| `stepModels.<step>.existingModelConfig` | `""` | An existing ModelConfig in this namespace. The chart creates none for the step; set no `provider`, `name`, `apiKeySecret` or `extra` with it. |
| `stepModels.<step>.provider` | `model.provider` | Model provider. |
| `stepModels.<step>.name` | `model.name` | Model name. |
| `stepModels.<step>.apiKeySecret` | `model.apiKeySecret`, same provider only | Existing Secret with the key. Required when the provider differs from `model`'s. |
| `stepModels.<step>.extra` | `model.extra`, same provider only | Extra ModelConfig spec. |
| `stepModels.<step>.harness` | `claude` | The kagent harness the step runs on: `claude`, `codex` or `kagent`. |

Each entry without `existingModelConfig` becomes the ModelConfig `kfactory-model-<key>`, with `/`
turned into `-` (`reviewer/security` becomes `kfactory-model-reviewer-security`). A step without an entry keeps
the model its role names.

The harness decides which providers a step can use:

| `harness` | Providers | Harness used |
| --- | --- | --- |
| `claude` (default) | Anthropic, Bedrock | The step keeps its Harness: `kfactory`, `existingHarness`, or `acceptanceTesterHarness` for the acceptance tester. |
| `codex` | OpenAI, Bedrock. Needs `openAI: {apiFormat: responses}` in `extra`. | `kfactory-codex`, created by the chart. |
| `kagent` | every provider kagent supports | `kfactory-kagent`, created by the chart. Its prompts must not contain `{name}`: see [Placeholders](../role-files#placeholders). |

For example, an Anthropic model for the gate and author, an OpenAI model for every reviewer,
and another OpenAI model for the router:

```yaml
model:
  provider: Anthropic
  name: <model name>
stepModels:
  reviewer:
    provider: OpenAI
    name: <review model>
    apiKeySecret: {name: kfactory-openai, key: api-key}
    extra: {openAI: {apiFormat: responses}}
    harness: codex
  router:
    provider: OpenAI
    name: <routing model>
    apiKeySecret: {name: kfactory-router-model, key: api-key}
    harness: kagent
```

- Every role runs an agent loop with MCP tools, so each step's model must support tool calls on
  its harness. The gate, author and reviewers also work in a Git checkout with a shell; the
  router needs only its tools.
- The starter's router uses the security model. Use `stepModels.router`
  for your strongest code reasoning model, or bind a router template.
- Create each extra key Secret in the namespace, as for `kfactory-model`.
- With `existingHarness`, only `harness: claude` is accepted: the chart creates no Harness then.
- A step bound to an AgentTemplate takes its model from the template, so the chart refuses an
  entry for a bound step, and an entry without `existingModelConfig` needs `createModels: true`.
- With `model.existingModelConfig`, an entry without `existingModelConfig` needs its own `name`.
- `codex` or `kagent` replaces the step's Harness, `acceptanceTesterHarness` included.
- Changes apply to Agents created after the upgrade.

> [!WARNING]
> Treat the Codex Harness as experimental. Verify each step in a disposable repository.
> Step models, the kagent harness and tooling images for the `kagent` runtime have run on one
> local cluster.

## Agent Substrate

| Key | Default | Description |
| --- | --- | --- |
| `substrate.issuer` | `https://idp.ate-system.svc` | Issuer of the sessions' Actor JWTs. |
| `substrate.idp.host` | `idp.ate-system.svc` | Host the gateway and MCP server read the issuer's keys from. |
| `substrate.idp.port` | `443` | Port of the issuer. |
| `substrate.idp.jwksPath` | `/openid/v1/jwks` | Path of the issuer's JWKS. |
| `substrate.trustBundle` | `servicedns.podcert.ate.dev:identity:primary-bundle` | ClusterTrustBundle with the CA that signs the issuer's certificate. Copied into a ConfigMap at install and upgrade. |
| `substrate.caBundle` | `""` | PEM CA bundle. When set, the ClusterTrustBundle lookup is skipped. Required when the chart is rendered without cluster access (Argo CD, `helm template`, `--dry-run=client`); [read it from the cluster](../../operations/platform#substrates-ca) and update it when the CA rotates. Public, not a secret. |
| `substrate.allowPlaceholderCA` | `false` | Only for checking the chart offline: without `caBundle`, render a placeholder instead of failing. Never apply that output, since the MCP server would deny every tool call. An install that reaches the cluster still copies the CA. |
| `substrate.workerPool.replicas` | `3` | Sandboxes at once. A busy issue holds the author plus one per reviewer (three with the starter definition). |
| `substrate.workerPool.image` | `""` | Worker image of your Substrate version, for example `ghcr.io/kagent-dev/substrate/ateworker-gvisor:<version>`. |
| `substrate.workerPool.sandboxClass` | `gvisor` | Sandbox class of the worker pool. |
| `substrate.workerPool.sandboxConfig` | `gvisor-default` | Sandbox configuration of the worker pool. |
| `substrate.snapshotLocation` | `""` | Where session snapshots are written, for example `s3://<bucket>/kfactory`. |

## Gateway

| Key | Default | Description |
| --- | --- | --- |
| `gateway.className` | `agentgateway` | GatewayClass of the `kfactory-gw` Gateway. |
| `gateway.port` | `8080` | Listener port. |
| `gateway.serviceType` | `ClusterIP` | Service type. The gateway carries plain HTTP for in-cluster sessions, so keep it internal. `NodePort` and `LoadBalancer` are accepted. |
| `gateway.url` | `""` | The gateway URL as a sandbox reaches it. Written into the author's submit command and in place of `${KFACTORY_GATEWAY}` in role prompts. Empty means `http://kfactory-gw.<namespace>.svc.cluster.local:<port>`. |

## Harness and platform integration

| Key | Default | Description |
| --- | --- | --- |
| `existingHarness` | `""` | Use a platform-owned Harness in this namespace. Skips the chart's Harness, WorkerPool and worker ServiceAccount. |
| `acceptanceTesterHarness` | `""` | An existing Harness for the `acceptance-tester` reviewer only, for example one with offline test tools. Empty inherits the installation Harness. See [Acceptance tester sandbox](../../operations/acceptance-tester-sandbox). |
| `tooling.allowedImages` | `[]` | Registry and repository prefixes a repository's [tooling images](../tooling) may come from, such as `ghcr.io/example-org` (path boundaries count: it does not admit `ghcr.io/example-org-other`). Set, the controller may `get` and `create` Harnesses, and runs steps on a copy of their Harness with the image. Empty: tooling is ignored. |
| `createModels` | `true` | Set `false` to skip both ModelConfigs. Only valid when gate, author and reviewer are bound to platform AgentTemplates, the router has a model (a `router` binding, `stepModels.router.existingModelConfig` or `securityModel.existingModelConfig`, asked even of a definition without a router), and only with `stepModels` entries that name an `existingModelConfig`. To use platform ModelConfigs with the inline roles, keep it `true` and set `existingModelConfig` instead. |

## Controller

| Key | Default | Description |
| --- | --- | --- |
| `controller.issueWorkers` | `1` | Issues processed concurrently within one pass, 1 to 16. Raise it gradually while watching GitHub rate limits and worker capacity. |
| `controller.agentTemplates` | `{}` | Bind kinds to existing AgentTemplates in this namespace. Keys: `gate`, `author`, `router`, `reviewer`, `reviewer/<role>`. See [Platform-managed agents](../../operations/platform#shared-agenttemplates). |
| `controller.pollSeconds` | `15` | How often the controller reads the labelled issues. In webhook mode, how often it looks at unfinished Agents and the wait before a follow-up pass. |
| `controller.webhook.enabled` | `false` | Let GitHub deliveries start a pass instead of polling. See [Webhook mode](../../operations/controller#webhook-mode). |
| `controller.webhook.port` | `8090` | Port the controller listens on (`POST /webhook`) and port of the `kfactory-controller-webhook` Service. Above 1023. |
| `controller.webhook.secret` | `{name: kfactory-webhook, key: secret}` | Existing Secret with the webhook's shared secret. |
| `controller.webhook.resyncSeconds` | `300` | In webhook mode, the controller still reads GitHub at least this often. `0` disables the resync. |
| `controller.tokenRefreshSeconds` | `1800` | How often installation tokens are minted again. Tokens live one hour. |
| `controller.turnTimeoutSeconds` | `1800` | A turn not finished after this is treated as failed and retried on a new session. |
| `controller.readyTimeoutSeconds` | `360` | An Agent not Ready after this is marked Failed. |
| `controller.maxAttempts` | `3` | Sessions per turn before the Agent is Failed and the issue goes to a person. |
| `controller.retryBackoffSeconds` | `60` | Wait before a retry. Doubles with every attempt. |

## Merge

| Key | Default | Description |
| --- | --- | --- |
| `merge.autoClasses` | `[]` | Classes the controller merges by itself: any of `low`, `security-patch`, `normal` and `sensitive`. A change to `.kfactory/`, or one with incomplete patches, is always merged by a person. Empty means a person merges everything and `kfactory/decision` records `automatic (shadow)` where the factory would have merged. This is the only switch for automatic merges into the default branch. See [Automatic merging](../../concepts/merging#the-automatic-route). |

## Feature branches

| Key | Default | Description |
| --- | --- | --- |
| `features.enabled` | `false` | Run the sub-issues of a labelled issue on a feature branch, in repositories whose `factory.yaml` sets `features.parallel`. The controller then merges each sub-issue's pull request into that branch by itself, whatever its class. The final pull request to the default branch follows `merge.autoClasses`. See [Plan a feature](../../studio/plan-a-feature). |

## MCP server

| Key | Default | Description |
| --- | --- | --- |
| `mcpServer.replicas` | `2` | The server keeps no state, so it can run several replicas. |
| `mcpServer.agentResyncSeconds` | `10` | How often the server lists the kfactory Agents. An unknown session triggers an immediate list, so this only bounds staleness. |
| `mcpServer.audience` | `kfactory-mcp` | Audience of the Actor JWT a session presents. The gateway and the server both check it. |

## Image

| Key | Default | Description |
| --- | --- | --- |
| `image.repository` | `""` | The kfactory image, for example `ghcr.io/<owner>/kfactory/runtime`. Every workload runs it, the optional dashboard included. |
| `image.tag` | `""` | Empty means the chart's `appVersion`. |
| `image.pullPolicy` | `IfNotPresent` | Image pull policy. |

## Network policy

Both policies are off by default and need a CNI that enforces Kubernetes NetworkPolicy. Read
[Network isolation](../../operations/network-isolation) before enabling them.

| Key | Default | Description |
| --- | --- | --- |
| `networkPolicy.enabled` | `false` | Restrict ingress to the MCP server (TCP 3000) to the gateway pods. |
| `networkPolicy.gatewayPodLabels` | `{}` | Labels selecting this gateway's pods. Must be non-empty when enabled. |
| `networkPolicy.workerEgress.enabled` | `false` | Add an egress allowlist for the worker pods. Requires `networkPolicy.enabled`. |
| `networkPolicy.workerEgress.podLabels` | `{}` | Labels selecting this pool's worker pods. Must be non-empty when enabled. |
| `networkPolicy.workerEgress.extraRules` | `[]` | Extra egress rules besides the local gateway: DNS, Substrate services, snapshot storage, model and repository access. |

## Example

A minimal values file for a single repository, with every identifier invented (list more
repositories of the same owner to watch them from the same controller):

```yaml
image:
  repository: ghcr.io/example-org/kfactory
github:
  repositories: [example-org/orders]
  apps:
    author:   {appId: "100001", botLogin: "orders-author[bot]"}
    reviewer: {appId: "100002", botLogin: "orders-reviewer[bot]"}
    merger:   {appId: "100003"}
model:
  name: <model name>
substrate:
  workerPool:
    image: ghcr.io/kagent-dev/substrate/ateworker-gvisor:<substrate version>
  snapshotLocation: s3://example-snapshots/kfactory
merge:
  autoClasses: []   # keep empty for your first runs
```

## Run history

| Value | Default | Purpose |
| --- | --- | --- |
| `runs.enabled` | `true` | Publish namespaced `KFactoryRun` summaries independently of the dashboard. Disabling stops pruning and removes run access for both workloads. |
| `runs.retentionDays` | `30` | Keep terminal records for this many days (1–3650). Active records do not expire. |
| `runs.includeTitles` | `false` | Include issue titles, which may contain private content visible to Kubernetes readers. |

Helm installs the shared CRD on fresh installs even when tracking is disabled.
See the [upgrade procedure](../../operations/upgrade) to manage the CRD across releases.

## Read-only dashboard

| Value | Default | Purpose |
| --- | --- | --- |
| `web.enabled` | `false` | Run the embedded dashboard in its own pod with a read-only ServiceAccount. |
| `web.kagentUrl` | empty | Browser-accessible kagent UI base URL for Agent and session links. |

The dashboard has no login. It listens on the pod's loopback interface and the chart creates
no dashboard Service, Ingress or gateway route. Limit pod port-forward permissions to trusted
viewers. With the chart installed in namespace `kfactory`, run

```sh
kubectl -n kfactory port-forward deployment/kfactory-web 8080:8080
```

Open [the dashboard](http://127.0.0.1:8080/) and keep the port forward running.
See [the CLI reference](../../reference/cli#web) for history and session access.
