# kfactory Helm chart

Installs kfactory into one namespace of a cluster that already runs kagent OSS, Agent Substrate
OSS and agentgateway OSS. After the install, an open issue in a watched repository that a person
labels `kfactory` is checked by a spec gate agent, implemented by an author agent on the branch
`kfactory/issue-<n>` as a draft pull request, routed, checked by CI, reviewed by
reviewer agents, and handed to a person with a proof bundle, or merged by the factory for the
classes you switch on. No agent holds a GitHub credential. Those stages,
the labels, the checks, the limits and the inline prompts come from the definition (see
[The definition](#the-definition)); with the starter definition that `kfactory init` writes the
reviewers are the acceptance tester and a security reviewer.

Written for the stack in the build contract: kagent OSS `main` at commit
`0295692721c1` or later, Agent Substrate OSS `v1.1.0`, agentgateway OSS, the `claude` harness, API group
`api.kagent.dev/v1alpha3`. The chart runs the Go binary `kfactory` from one image.

## What it installs

| Object | Purpose |
|---|---|
| Deployment `kfactory-controller` (1 replica) | Reads each repository's definition, polls the labelled issues of every repository in `github.repositories`, creates the Agents of each issue from the definition's role files (gate and author for the whole issue, router and reviewers per pull request head), moves each issue on by at most one step per poll, writes the proof bundle, sets `kfactory/decision` and runs the merge step. Mints the GitHub tokens into the token Secrets and publishes each repository's definition in the ConfigMap `kfactory-definition`, under the key `<owner>.<name>.json`. Runs `kfactory controller`. |
| Service `kfactory-controller-webhook` (only with `controller.webhook.enabled`) | Where GitHub's webhook deliveries reach the controller, so a change on GitHub starts a pass at once instead of at the next poll. ClusterIP; the chart does not expose it. See [Webhook instead of polling](#webhook-instead-of-polling). |
| CRD `kfactoryruns.kfactory.dev` | Cluster-wide API for namespaced [run history](#run-history). |
| Deployment `kfactory-web` (only with `web.enabled`) | Read-only dashboard with a dedicated ServiceAccount, Role, RoleBinding and NetworkPolicy. See [Dashboard](#dashboard). |
| Deployment `kfactory-mcp-server` (2 replicas) and Service | The agents' tools and the author's write path (`POST /author/change`, `GET /author/submit.sh`). It verifies each session's Actor JWT itself and finds the session's issue, pull request, role and kind on the Agent labelled with the session id; which tools a session may call follows the kind. It reads the definitions from `kfactory-definition` and serves only Agents of the listed repositories, each with its own repository's definition. Its ServiceAccount may list Agents and get that one ConfigMap, nothing else. Runs `kfactory mcp-server`; `submit.sh` is built into the binary. |
| Gateway `kfactory-gw` with its AgentgatewayParameters, HTTPRoutes `kfactory-author` and `kfactory-review` with their backends and policies | The only path from a session to the tools. Each route verifies the session's Actor JWT (audience `kfactory-mcp`) and adds its own token header: `/author/*` adds `x-github-author-token` from Secret `kfactory-author-token`, `/review/*` adds `x-github-review-token` from Secret `kfactory-review-token`. With `github.apps.gate`, `kfactory-gate` serves `/gate/*` and adds `x-github-gate-token` from Secret `kfactory-gate-token`. |
| RemoteMCPServers `kfactory-author`, `kfactory-review`, and `kfactory-gate` with `github.apps.gate` | The tool bindings, one per route. The chart creates no AgentTemplates. Use inline templates or bind existing ones below. |
| WorkerPool `kfactory-pool`, Harness `kfactory` (claude), ModelConfigs `kfactory-model` and `kfactory-security-model` | Where the agents run and which models they use. A role file with `model: security` uses `kfactory-security-model`, which is the same model unless `securityModel` says otherwise. `model.existingModelConfig` and `securityModel.existingModelConfig` name existing ModelConfigs to use instead; the chart then skips its own. |
| ModelConfig `kfactory-model-<step>` per `stepModels` entry, Harnesses `kfactory-codex` and `kfactory-kagent` when an entry asks for them | A model for one step. See [A model per step](#a-model-per-step). |
| ConfigMap `kfactory-substrate-ca` | Substrate's CA (`substrate.caBundle`, or copied from the ClusterTrustBundle `substrate.trustBundle` at install and upgrade; see [Substrate's CA without cluster access](#substrates-ca-without-cluster-access)), with which the gateway and the MCP server read the issuer's keys. |
| NetworkPolicies `kfactory-mcp-server` and `kfactory-worker` (only with `networkPolicy.enabled` and `networkPolicy.workerEgress.enabled`) | See [Network isolation](#network-isolation). |

Routes and paths:

| Gateway path | Goes to | Header added | Role kinds |
|---|---|---|---|
| `/author/mcp` | MCP backend, server path `/mcp` | `x-github-author-token` | gate, author |
| `/author/change`, `/author/submit.sh` | the Service, same path | `x-github-author-token` | author |
| `/review/mcp` | MCP backend, server path `/mcp` | `x-github-review-token` | router, reviewer |
| `/gate/mcp` (only with `github.apps.gate`) | MCP backend, server path `/mcp` | `x-github-gate-token` | gate |

The server serves MCP at `/mcp` only. The MCP routes reach it through an `AgentgatewayBackend`
of type `mcp` whose target path is `/mcp`; that is
the rewrite. Each MCP backend lists only its route's tools; the server also denies a tool the
caller's kind does not own.

**Secrets the chart does not create.** The token Secrets (`kfactory-git-read`,
`kfactory-author-token`, `kfactory-review-token`, and `kfactory-gate-token` with `github.apps.gate`) are created and then patched in place by the
controller (a merge patch, and a create when the patch finds none). They are not part of the release, so `helm upgrade` never resets them and `helm uninstall`
leaves them. Until the controller's first mint they do not exist, and the routes have no token to
add. The ConfigMap `kfactory-definition` is handled the same way: the controller creates and
patches it, and it is not part of the release. The App keys and the model key are Secrets you
create; their names are values, their contents never are.

**One image.** All kfactory workloads run the same image, `image.repository:image.tag` (the tag defaults
to the chart's appVersion): the controller with the argument `controller`, the MCP
server with `mcp-server` and the optional dashboard with `web`. The image holds one static binary, `kfactory`, with the code, the
starter definition that `kfactory init` writes and `submit.sh` built in, on a distroless base with CA certificates and no
shell. Nothing is installed when a pod starts, and the chart ships no code. These containers run
as user 10001 with a read-only root file system and no writable volume; the MCP server's
readiness probe is a TCP check on its port 3000. You build the image and push it to a registry
the cluster can pull from, or load it into a local cluster: see [Build the image](#build-the-image).

## A model per step

`stepModels` gives a step its own model, in place of `model` and `securityModel`. The keys are
the step selectors of `controller.agentTemplates`: `gate`, `author`, `router`, `reviewer`, and
`reviewer/<role>`, which wins over `reviewer`. Each entry becomes the ModelConfig
`kfactory-model-<key>` (`reviewer/security` becomes `kfactory-model-reviewer-security`). An
empty `provider` or `name` takes the value in `model`; `apiKeySecret` and `extra` do too, but
only when the entry's provider is `model`'s. An entry with another provider must name its own
`apiKeySecret`. A step without an entry keeps the model its role file names (`model: default` or
`model: security`). An entry with `existingModelConfig` uses that existing ModelConfig in the namespace
instead of creating one, and sets no `provider`, `name`, `apiKeySecret` or `extra`.

Each entry also says which kagent harness the step runs on, because a harness runs only some
providers:

| `harness` | Providers | Harness |
|---|---|---|
| `claude` (default) | Anthropic, Bedrock | `kfactory`, or `existingHarness` |
| `codex` | OpenAI, Bedrock. The ModelConfig needs `openAI: {apiFormat: responses}` in `extra`. | `kfactory-codex`, created by the chart |
| `kagent` | every provider kagent supports | `kfactory-kagent`, created by the chart. Its prompts must not contain `{name}`: kagent's runtime reads it as a session-state key ([Placeholders](../../site/content/docs/configuration/role-files.md#placeholders)) |

For example, one Anthropic model for the gate and the author, an OpenAI model for every
reviewer, and another OpenAI-provider model for the router:

```yaml
model:
  provider: Anthropic
  name: claude-opus-5-5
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

- Every role runs an agent loop with MCP tools (the router calls `get_pr` and `set_route`), so a
  step's model must support tool calls on its harness. The gate, author and reviewers also work
  in a git checkout at `/data/workspace` with a shell; the router needs only its tools.
- A definition with a `route` stage (the starter has one) runs the router on every head. It reads patches with `securityModel`
  by default. Use `stepModels.router` to select your strongest code reasoning model.
  The router can recognize dependency fixes in any language without a list of files.
  Security reviewers verify dependency fixes across ecosystems on the checked-out head.
- Create each extra key Secret in the namespace, as for `kfactory-model`.
- With `existingHarness`, only `harness: claude` is accepted: the chart creates no Harness then.
- A step bound to an AgentTemplate takes its model from the template, so the chart refuses an
  entry for a bound step, and an entry without `existingModelConfig` needs `createModels: true`.
- With `model.existingModelConfig`, an entry without `existingModelConfig` needs its own `name`.
- An entry with `harness: claude` (or none) changes only the model: the step keeps its Harness,
  so the acceptance tester keeps `acceptanceTesterHarness`. An entry with `codex` or `kagent` also replaces the
  Harness, `acceptanceTesterHarness` included, since that Harness runs the entry's model.
- The controller reads the steps from `KFACTORY_STEP_MODELS`; a change applies to Agents
  created after the upgrade.

## Platform-managed agents

For a fleet of repositories, see [platform registration](../kfactory-platform/README.md).
Set `existingHarness` to a local Harness name to skip provisioning the Harness, WorkerPool and
worker ServiceAccount. To run the inline roles on ModelConfigs the platform owns, name them with
`model.existingModelConfig`, `securityModel.existingModelConfig` (empty follows `model`) and
`stepModels.<step>.existingModelConfig`; the chart then creates no ModelConfig for them:

```yaml
model:
  existingModelConfig: platform-sonnet
stepModels:
  gate: {existingModelConfig: platform-haiku}
  reviewer: {existingModelConfig: platform-gpt, harness: codex}
```

They must exist in the release namespace before the agents start; onboarding checks them.
Set `createModels: false` to skip both ModelConfigs when binding all default kinds to templates. The platform then provides the models and credentials.
The router needs a model as well: bind `router`, or supply `stepModels.router.existingModelConfig` or
`securityModel.existingModelConfig`. The chart cannot see the definition, so it refuses the
values without one, even for a definition without a router.
Set `controller.issueWorkers` from 1 (default) to 16 to process issues concurrently within a pass.
Increase gradually while watching request rates and worker capacity.

A platform team can distribute versioned kagent AgentTemplates to each installation namespace
and reuse the same Helm values across repositories. For example, to cover every kind and give
the acceptance tester and security reviewer their own templates:

```yaml
controller:
  agentTemplates:
    gate: platform-triage-v1
    author: platform-author-v2
    router: platform-router-v1
    reviewer: platform-review-v1
    reviewer/acceptance-tester: platform-acceptance-tester-v1
    reviewer/security: platform-security-v3
```

The controller sets `spec.template.ref.name` on new Agents. It still supplies the issue and
PR metadata, workspace, selected Harness and turns. kagent resolves the reference locally.
By default the chart still installs its usual models, Harness and MCP bindings. It never creates or
updates your templates. Use versioned names and retain old templates while Agents reference them.

- A `reviewer/<role>` entry wins over `reviewer`. The other keys match by kind even when
  the repository renames a role. Omit a binding to keep that kind inline. The default is `{}`.
- The template supplies the prompt, description, model and tools. Bind `kfactory-author` for
  gate and author, and `kfactory-review` for router and reviewer. With a gate App, bind
  `kfactory-gate` for gate. Preserve the role's tool
  instructions and supply the actual sandbox gateway URL wherever the inline prompt uses
  `${KFACTORY_GATEWAY}`. The controller cannot substitute text inside an external template.
- A repository still needs `.kfactory/factory.yaml` and valid role files, including prompts.
  Their kind and security classification still apply. The repository cannot select arbitrary template names.
- Check the resources with `kubectl -n kfactory get agenttemplates.api.kagent.dev` before
  enabling the mapping. A missing referenced template leaves resolution to kagent and never
  falls back to inline. Inspect the Agent's conditions if it fails to become ready.

## Acceptance tester sandbox

The starter's acceptance tester uses its own per-head kagent sandbox. Provide a writable
`/data`, a shell, `mktemp`, Git with worktree support and the repository's test
runtimes and dependencies offline. To use a dedicated worker pool, set
`acceptanceTesterHarness` to an existing Harness in this namespace. Empty inherits the
installation Harness. Keep secrets, shared writable volumes and external network
access out of the sandbox. The sandbox isolates untrusted code. Detached worktrees
keep scratch tests separate from the checkout but share local Git metadata.

The acceptance tester reports independent test results in its PR review and requests
changes if it cannot run a check. A platform `reviewer` template replaces the
embedded prompt. Bind `reviewer/acceptance-tester` to a template with the verification
instructions if the generic template only reads code.

## Project tooling images

Start with the [Go, Python and Node recipes](../../tooling/README.md) to build locally
from your installation's runtime digest.

The agents run in kagent's runtime image (Claude Code, Codex or the kagent ADK), which has a
shell and Git but not the project's tools. A repository can add those: it builds an image from
the runtime image with its linters, compilers and test runtimes, and names it in
`.kfactory/factory.yaml` under `tooling.images`, one per runtime it uses. The install decides
which registries may supply such images:

```yaml
tooling:
  allowedImages:
    - ghcr.io/example-org     # admits ghcr.io/example-org/..., not ghcr.io/example-org-other/...
```

With an allowed image for the runtime a step's Harness runs, the controller creates a copy of that
Harness with the image as `workload.image` (`kfactory-tools-<hash>`, labelled
`kfactory.dev/tooling-base`) and runs the step on it. The copy keeps the Harness's worker pool,
snapshot policy and environment. Steps and repositories with the same Harness and image share one
copy. The controller never changes or deletes these Harnesses: a new image, or a change to the
base Harness, makes a new one, and you
can delete old ones once no Agent names them (`kubectl get harnesses -l kfactory.dev/tooling-base`).

- Empty `allowedImages` (the default): the definition's tooling is ignored and the controller gets
  no access to Harnesses. Set, it can `get` and `create` Harnesses in this namespace.
- An image outside the list is logged and the step keeps its usual Harness, as do a runtime the
  definition names no image for and a `byo` Harness.
- `acceptanceTesterHarness` is used as it is: an install that chose the acceptance tester's sandbox keeps it.
- A step bound to an AgentTemplate takes the copy too (the template does not name the Harness);
  with `existingHarness` the copy is made from it.
- Changes apply when an Agent is created. When you upgrade kagent, the repository rebuilds its
  images from the new runtime images.

See [Tooling images](../../site/content/docs/configuration/tooling.md) for the
Dockerfile and the format.

## The definition

Each repository owns its [definition](../../docs/CONTRACT.md#13-the-definition-in-the-repository).
Run `kfactory init` once and commit `.kfactory/`. The controller reads only the default branch.
Changes to `.kfactory/**` always require a person. Without `.kfactory/factory.yaml` the controller
starts no issues. Chart upgrades leave the repository files alone.

The repository chooses its roles, checks, labels, policy and limits. Operators control credentials,
model bindings, allowed tooling images, feature branches and automatic merge classes.

**Checking the files in CI.** The same image checks a repository's `.kfactory/` with the
controller's own loader, so a broken definition can fail a pull request before it merges:

```sh
docker run --rm -v "$PWD/.kfactory:/repo/.kfactory:ro" <image> validate /repo
```

It exits 0 when the files are valid, and 1 with one line naming the file and the key when they
are not or when there is no `.kfactory/factory.yaml`. As a CI step, run that command on every pull
request head, from the repository's checkout, with an image the CI can pull.

**Status on GitHub.** The controller sets the commit status `kfactory/definition` on the default
branch head: `success` when the definition there is valid, `failure` with the message when it is
not. With an invalid definition the controller keeps the last valid one for issues already in
flight and starts no new issue.

**While issues are in flight.** Labels, checks, limits and stages follow the current definition on
every pass. An Agent keeps its original inline prompt or template reference; per-head Agents of a role that is no
longer in the definition are deleted, and that role's reviews and status stop counting. Every Agent
carries the annotation `kfactory.dev/definition` (the commit the definition was read from), and
the proof bundle names it.

## Before you install

1. **The stack** from the contract: kagent OSS `main` at commit
   [`0295692721c1`](https://github.com/kagent-dev/kagent/commit/0295692721c1113c75239a2735af27bae4937872)
   or later, Agent Substrate OSS `v1.1.0`, agentgateway OSS with its `agentgateway` GatewayClass.
   That commit adds the workspace `depth` field. The CRDs, the kagent controller and the harness
   images (tooling images too) must all have it, or the reviewers miss the merge base. Releases up
   to `v1.1.1` do not. Install a kagent nightly (chart version `0.0.0-alpha.g<first 12 characters
   of the commit>`) of that commit or a later one, or build that commit.
2. **kagent ServiceAccount sign-in**: `config.server.auth.serviceAccount.authority: kubernetes` in
   the kagent Helm values. The controller signs in with a projected token of its ServiceAccount
   `kfactory-controller` (audience `kagent-invocation`).
3. **The kfactory namespace in Agent Substrate's credential policy** (a value of the Substrate
   release): add `{atespace: <namespace>, allowedNamespaces: [<namespace>]}` to its
   `credentialProvider.namespacePolicies`, so sessions may use the model key and the read token.
4. **A snapshot location** the Substrate install can write to.
5. **Three GitHub Apps**, and preferably the optional gate App, each installed on every repository in `github.repositories`
   (repository permissions, plus Metadata read). `kfactory setup --repo OWNER/REPO` creates them and
   their Secrets from a local page ([reference](../../docs/cli.md#setup)) once the namespace exists
   (`kubectl create namespace kfactory`). By hand:

   | App | Permissions | Used for |
   |---|---|---|
   | Author | Issues: write, Contents: write, Pull requests: write, Commit statuses: read, Checks: read, Actions: read. **No Workflows permission.** | The controller's own calls; Secret `kfactory-git-read` (contents read, checkouts); Secret `kfactory-author-token` (the `/author/*` route) |
   | Reviewer | Contents: read, Issues: read, Pull requests: write, Commit statuses: write | Secret `kfactory-review-token` (the `/review/*` route) |
   | Merger | Pull requests: write, Contents: write, Commit statuses: write | `kfactory/decision`, `kfactory/definition` on the default branch head, `kfactory/route` when the definition has no route stage, the approval and the merge, in the controller's memory only |
   | Gate (optional) | Issues: write | Secret `kfactory-gate-token` (the `/gate/*` route) |

   The reviewer App needs Issues: read so that `get_pr` can give the reviewers the issue and its
   acceptance criteria. Without it the default acceptance tester answers `changes` on every
   head.

   The author App needs Actions: read so that `get_feedback` can give the author the failed step
   and the end of the log of a failed GitHub Actions job, whose check run carries no output of its
   own. Without it the author still sees the failed check, with no reason; the controller logs that
   the permission is missing.

   With the gate App (`github.apps.gate`), the spec gate's questions, acceptance criteria and labels
   appear on issues under its own name. Without it they appear under the author App's. It can be
   added to a running install: issues in flight carry on, and gate Agents that already exist keep
   posting as the author App. A bound AgentTemplate for `gate` must name the RemoteMCPServer
   `kfactory-gate` to use it.
   Before you remove it, let the open issues finish: without it the comments it posted no longer count.

   Note each App's ID, the logins `<app-slug>[bot]` of the author, reviewer and gate Apps, and download a
   private key for each.
6. **Branch protection on the default branch** of the repository: every context in the
   definition's `checks.required` (default `ci`, `security-scan`) as a required status check, one
   approving review, and code owner review if the repository has a CODEOWNERS file for its
   protected paths. GitHub then refuses any merge that does not meet them, including the
   factory's. Adding each reviewer's context (`kfactory/<role>`, by default `kfactory/acceptance-tester`
   and `kfactory/security`) as a required check as well is consistent with the design but not
   named by the contract.
7. **The repository side**: the labels the definition names (by default `kfactory`,
   `kfactory:needs-info`, `kfactory:ready` and `kfactory:needs-human`); a CI workflow
   whose jobs report the contexts in the definition's `checks.required`; `.kfactory/`
   on the default branch with `factory.yaml`, optionally `policy.yaml`, and `roles/` (written by
   `kfactory init`; without `factory.yaml` the repository is not run).

**Security on OSS.** Use a dedicated test installation until you verify that a sandbox
cannot control other sessions. The kagent runtime can require the controller on TCP 8083.
See [Network isolation](#network-isolation) before using a shared cluster.

## Build the image

From the top of the kfactory repository (the `Dockerfile` there builds the root package (`main.go`) with Go
1.27 and copies the static binary onto `gcr.io/distroless/static-debian12:nonroot`):

```sh
docker build --build-arg VERSION=<version> -t <registry>/kfactory:<version> .
docker push <registry>/kfactory:<version>
```

Without buildx the binary is built for the architecture of the machine that builds it. For a
cluster of another architecture, or both, use `docker buildx build --platform linux/amd64,linux/arm64
--push ...`. For a local kind cluster, load the image instead of pushing it
(`kind load docker-image <registry>/kfactory:<version> --name <cluster>`) and keep
`image.pullPolicy: IfNotPresent`. `kfactory version` in the image prints the `VERSION` it was
built with.

## Install

If you used `kfactory setup`, the namespace and the App keys exist already. Create only the model key,
unless you use an existing ModelConfig.

```sh
kubectl create namespace kfactory

# the App keys
kubectl -n kfactory create secret generic kfactory-author-app-key --from-file=private-key.pem=<author .pem>
kubectl -n kfactory create secret generic kfactory-reviewer-app-key --from-file=private-key.pem=<reviewer .pem>
kubectl -n kfactory create secret generic kfactory-merger-app-key --from-file=private-key.pem=<merger .pem>
kubectl -n kfactory create secret generic kfactory-gate-app-key --from-file=private-key.pem=<gate .pem>   # only with a gate App

# the model provider's API key
kubectl -n kfactory create secret generic kfactory-model --from-file=api-key=<file with the key>
```

Copy [`values.example.yaml`](values.example.yaml) to a local `my-values.yaml` outside the chart
and replace the example repository, App IDs and logins, model, image repositories, worker
version and snapshot location. Keep the keys in Secrets. Leave `merge.autoClasses` empty.

From the repository root, run [the installer](../../scripts/install.sh) with Bash and Helm.
The first command only lints and renders the chart locally. The second also uses kubectl
and Helm's server dry run to check the cluster. Only the third runs `helm upgrade --install`.

```sh
scripts/install.sh -f my-values.yaml --offline
scripts/install.sh -f my-values.yaml
scripts/install.sh -f my-values.yaml --apply
```

The installer uses the current Kubernetes context and namespace `kfactory`. Set `--context NAME`
and `-n NAMESPACE` to change them. It checks the namespace, required API resources, GatewayClass,
Substrate CA lookup and Secret references for the Apps, webhook and chart-created models.
It checks Secret names only. Verify external Harnesses and ModelConfigs, GitHub App access,
credentials and network connectivity separately. Run the direct Helm commands elsewhere in
this guide from the repository's `chart/` directory.

The chart refuses to install, with a message that names the value, when a required value is
missing. Every value is described in [`values.yaml`](values.yaml).

### Substrate's CA without cluster access

The chart copies Substrate's CA from the ClusterTrustBundle `substrate.trustBundle` while Helm
talks to the cluster. Argo CD, `helm template` and `--dry-run=client` render without it, so there
the chart refuses to render until `substrate.caBundle` holds the PEM. Without the CA the MCP
server would deny every tool call while its pods look healthy. Read it with:

```sh
kubectl get clustertrustbundles.certificates.k8s.io \
  servicedns.podcert.ate.dev:identity:primary-bundle -o jsonpath='{.spec.trustBundle}'
```

kubectl picks the API version the cluster serves, as the chart does (`v1`, else `v1beta1`). The CA
is public, not a secret. The copy in your values must be updated when Substrate rotates its CA.
For Argo CD fleets see the [platform chart](../kfactory-platform/README.md#substrates-ca).

To preview an install, use `--dry-run=server`, which copies the CA. To check only the chart, set
`substrate.allowPlaceholderCA=true`, which puts a placeholder where the CA belongs:

```sh
helm template kfactory ./kfactory -n kfactory -f my-values.yaml \
  --set substrate.allowPlaceholderCA=true >/dev/null
```

Never apply that output, and do not keep the setting in your values file. `scripts/install.sh`
sets it only for its local render. An install that reaches the cluster ignores it.

### Several repositories in one install

List them in `github.repositories`; one controller watches them all:

```yaml
github:
  repositories: [example-org/orders, example-org/storefront]
```

Use one owner and install each factory App on every listed repository. At startup and each token
refresh, the controller checks access for the author, reviewer and merger Apps, and the gate App if there is one. It logs the
repository and App for any failed check and skips that repository while serving the others. The
controller rechecks partial access after five minutes or `controller.tokenRefreshSeconds`, whichever
comes first. If none pass it mints no tokens and retries on the next poll. See
[controller recovery](../../docs/CONTROLLER.md#watched-repositories).

The token Secrets cover the repositories that passed the check for every App. The gateway and
Substrate use them on the sessions' behalf. The MCP server acts only on the repository of the
caller's issue. Use separate installs when repositories must not share credentials or have
different owners.

Each repository needs its own branch protection and, in webhook mode, its own webhook (all of
them can use the same URL and secret). To add or remove a repository, change the list and
upgrade; the controller and the MCP server restart with it.

## Run history

With `runs.enabled: true` (the default), the controller records a namespaced `KFactoryRun`
per execution, even when the dashboard is disabled. See `kubectl -n kfactory get kfactoryruns -o wide`
for progress and outcomes. Only the controller can publish status under the chart's RBAC.
The records are observational and cannot authorize a merge. Existing cleaned-up runs are
not imported. Titles may disclose repository content to Kubernetes readers. They are
omitted by default (`runs.includeTitles: false`).

`runs.retentionDays` defaults to 30 and accepts 1 through 3650. The controller prunes
terminal records. Disabling tracking stops publication and pruning and removes run access
from both the controller and the dashboard. Records survive Helm uninstall in a retained
namespace. Deleting a namespace also deletes its history.

The chart ships the shared API under `crds/`. Helm installs missing CRDs on a fresh install,
even with tracking disabled. If the platform manages the API, use Helm's `--skip-crds`.
Helm does not upgrade or remove CRDs. Before upgrading an existing release, have a cluster
administrator review and apply the CRD from the target chart once per cluster, including
the first upgrade that introduces runs. From the matching checkout:

```sh
kubectl apply -f chart/kfactory/crds/kfactoryruns.yaml
kubectl wait --for=condition=Established crd/kfactoryruns.kfactory.dev
```

Deleting the CRD removes every namespace's run history.

## Dashboard

Set `web.enabled: true` to run a single read-only dashboard in the release namespace.
It is disabled by default. The dashboard lists and watches Agents, lists Deployments
and lists only the `kfactory-definition` ConfigMap. Its ServiceAccount cannot read Secrets.
To connect to the dashboard, substitute the release namespace and open
`http://127.0.0.1:8080` while the port forward runs.

```sh
kubectl -n kfactory port-forward deployment/kfactory-web 8080:8080
```

The dashboard has no login. It listens only on pod loopback. The chart creates no Service,
Ingress or gateway route for it. Restrict permission to port-forward to this pod and keep
the local listener on loopback. A dedicated NetworkPolicy denies ingress independently
of `networkPolicy.enabled`. That additional protection depends on a CNI that enforces
NetworkPolicy and on other policies selecting this pod granting no ingress.

Set `web.kagentUrl` to the browser-facing kagent UI base URL to add session links.
The dashboard reads only Kubernetes. It watches retained run summaries when tracking is
enabled and never needs GitHub credentials. Links open in the viewer's browser.

## Network isolation

See the [sandbox egress review by step](../../site/content/docs/operations/network-isolation.md#sandbox-egress-by-step).
All default roles use the model provider, runtime control plane and gateway. Only checkout
preparation needs GitHub access from the sandbox. The MCP server handles public security
lookups. The author also uses the gateway from the shell. These runtime grants are separate
from the following worker and MCP pod policies.

Both policies are off by default. Use a cluster network plugin that enforces
[Kubernetes NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/).
Rules from all applicable policies add together. Another policy can grant more access.
Restrict who can create or relabel pods in this namespace.

1. Before labelling any issues, inspect `kubectl -n kfactory get pods --show-labels`.
   Confirm the actual gateway and worker pods. The labels in the example file are placeholders.
2. Set `networkPolicy.enabled: true` and set `networkPolicy.gatewayPodLabels` to a nonempty
   map matching only this gateway's pods. The MCP ingress policy allows those pods in the
   release namespace to reach TCP 3000. Keep the gateway internal. It carries session traffic
   over plain HTTP. Authentication and tool checks remain in effect.
3. For worker isolation, also set `networkPolicy.workerEgress.enabled: true` and
   `networkPolicy.workerEgress.podLabels` to a nonempty map matching only this pool's pods.
   These pods can reach the selected gateway on TCP `gateway.port`. Add the necessary
   Kubernetes egress rules under `networkPolicy.workerEgress.extraRules` for DNS, Substrate
   services, snapshot storage, model and repository access as applicable. The example only
   adds DNS. Prefer a restricted egress proxy for external services. Avoid broad allows
   such as `{}`. Check the runtime origin before filtering port 8083. The worker process
   shares these restrictions.
4. Apply with `helm upgrade kfactory ./kfactory -n kfactory -f my-values.yaml`. Inspect
   `kubectl -n kfactory describe networkpolicy`. On an isolated test installation verify
   that a sandbox can use the gateway, cannot reach the MCP server directly or control
   other sessions, and can complete a turn. Verify this again after upgrading the gateway or workers.

The worker policy only covers traffic the network plugin attributes to the selected pods.
If sandbox traffic exits through a different network path, enforce restrictions there.
The chart leaves controller networking, webhook ingress and MCP egress to the operator.
Helm tests check rendering. A successful install alone cannot confirm enforcement.

## The automatic route

Off by default: `merge.autoClasses: []`. Every pull request then goes to a person, and
`kfactory/decision` records `automatic (shadow)` where the factory would have merged, so you can compare. To switch a
class on, list it and upgrade:

```sh
helm upgrade kfactory ./kfactory -n kfactory -f my-values.yaml --set 'merge.autoClasses={security-patch}'
# every class:  --set 'merge.autoClasses={low,security-patch,normal,sensitive}'
```

Any of `low`, `security-patch`, `normal` and `sensitive` can be listed, each on its own: listing one
does not switch on the others. Listing `normal` or `sensitive` lets the factory merge features, and
changes to permissions, secrets or dependencies, into the default branch with no person looking at
them. `protected_paths` and `sensitive_paths` only make a change `sensitive`, so with `sensitive`
listed they no longer bring in a person. A person still merges every change to `.kfactory/`, and
every change with incomplete patches (a binary file, a very large diff), whatever is listed.

Even when a class is listed, the controller merges only when every reviewer of the definition's
`review` stage answered `pass`, at least one of them is a security reviewer (`security: true` in
its role file) and none of those left a finding, every required context is success on the current
head, the branch is not behind, the round limit was not passed, and for `security-patch` the reviewers agree
on the advisory and provide evidence. With no security reviewer in the definition the route is always a person.
`merge.autoClasses` stays in the install: a repository cannot switch the automatic route on.

For an otherwise eligible automatic merge, the controller updates a stale branch and sends
conflicts to the author within the round limit. Upgrade the chart and server together so
the author route exposes `resolve_base`. Existing repositories own their author prompts.
Allow `resolve_base` and follow the [conflict protocol](../../docs/CONTRACT.md#base-conflict-resolution)
in those prompts. New repositories get the instructions from `kfactory init`.

For `security-patch`, each security reviewer must send `verified_patch` with its pass.
Update custom prompts and platform templates to use the [review protocol](../../docs/CONTRACT.md).
Security reviewers can call `read_security_source` even in shadow mode. Allow HTTPS
egress from the MCP server to the public APIs you use (`api.github.com`,
`cveawg.mitre.org`, `api.osv.dev`). The controller trusts reviewer evidence and
requires no advisory service. A plain pass leaves the merge to a person.

Use distinct job names for required checks. A failed or pending result still blocks a pass
when another run or status of the same name succeeds. A skipped check never counts as passed: the
issue goes to a person, so required jobs must run unconditionally, on draft pull requests too. Reserve factory contexts for the Apps
that write them. The controller checks their bot logins and requires exactly one matching
review on the current head for each passing reviewer status. If `kfactory/decision` is missing, check
the controller log for conflicting producers or reviews and verify the configured reviewer
bot login against the installed App.

## Feature branches

Off by default: `features.enabled: false`. A person can plan a feature as one GitHub issue with
sub-issues. With the switch on, labelling the parent starts all of them: the controller creates the
branch `kfactory/issue-<parent>`, each sub-issue gets its own author, checks and reviews, and its
pull request targets that branch. One final pull request brings the whole feature to the default
branch.

Two switches are needed. The operator sets `features.enabled: true` here, and the repository sets
`features: {parallel: 1}` (1 to 5) in `.kfactory/factory.yaml`. Without both, a labelled issue runs on
its own as before, sub-issues or not.

```sh
helm upgrade kfactory ./kfactory -n kfactory -f my-values.yaml --set features.enabled=true
```

What the switch lets the controller do by itself, even with `merge.autoClasses: []`:

- It merges a sub-issue's pull request into the feature branch whatever its class, `sensitive`
  included, once the checks are green, every reviewer passed, at least one of them is a security
  reviewer and none of those left a finding, and the branch is up to date.
- It closes the sub-issue after the merge.
- It opens the final pull request to the default branch. That one is routed, checked and reviewed on
  the whole diff, and its class is never lower than the highest class among the sub-issues. A person
  merges it unless the class is in `merge.autoClasses`.

The Apps need no permission beyond [those they have](#before-you-install): sub-issues and
dependencies are read and written with Issues, branches and merges with Contents. Branch protection that matches
every branch may refuse the merges into the feature branch, and CI that runs only for pull requests
to the default branch does not report on a sub-issue's pull request, so its required checks never
arrive.

`controller.issueWorkers` bounds how many issues a pass handles at once in the whole install;
`features.parallel` bounds how many sub-issues of one feature are in progress.

## Webhook instead of polling

The controller polls every `controller.pollSeconds` (15 by default). For faster response on
quiet repositories, enable signed webhooks. Each delivery wakes a pass over all watched
repositories. Keep the periodic resync to recover lost deliveries.

1. Generate a shared secret and store it under key `secret` in the `kfactory-webhook` Secret.
   Keep the same value for GitHub. The chart never creates it.
2. Set `controller.webhook.enabled: true` and upgrade the release. By default the controller
   listens on port 8090 and resyncs every 300 seconds. A missing Secret prevents startup.
3. Expose only `POST /webhook` via HTTPS to `kfactory-controller-webhook:8090`. Preserve
   the body and `Content-Length`. Keep the internal `kfactory-gw` private.
4. In each repository, add the HTTPS URL and shared secret under Settings → Webhooks.
   Use JSON and SSL verification. Select Issues, Issue comments, Pull requests, Pull request
   reviews, Pushes, Statuses and Check runs. For features add Sub issues and Issue dependencies.
5. Check for HTTP 202 on the ping and a full pass in the controller logs. For HTTP 401 check
   the secret and body. For 411 check that the proxy sends a content length.

Rotate the Secret and the GitHub value together. The controller reloads the mounted file.
To return to polling, disable the mode, upgrade and remove the GitHub webhooks.
See the [webhook guide](../../site/content/docs/operations/controller.md#webhook-mode)
for routing examples, delivery troubleshooting and resync behavior.

## Check that it works

```sh
kubectl -n kfactory rollout status deploy/kfactory-controller --timeout=180s
kubectl -n kfactory rollout status deploy/kfactory-mcp-server --timeout=180s
kubectl -n kfactory wait --for=condition=Programmed gateway/kfactory-gw --timeout=180s
kubectl -n kfactory get pods,gateway,httproute
kubectl -n kfactory logs deploy/kfactory-controller --tail=50
kubectl -n kfactory get agents -l app.kubernetes.io/name=kfactory \
  -o custom-columns='NAME:.metadata.name,ROLE:.metadata.labels.kfactory\.dev/role,KIND:.metadata.labels.kfactory\.dev/kind,ISSUE:.metadata.annotations.kfactory\.dev/issue-ref,PHASE:.metadata.annotations.kfactory\.dev/phase,ERROR:.metadata.annotations.kfactory\.dev/last-error'
# the definition in use, as the controller published it
kubectl -n kfactory get configmap kfactory-definition -o jsonpath='{.data.<owner>\.<name>\.json}'   # one key per repository
```

On GitHub, the commit status `kfactory/definition` on the default branch head says whether the
repository's definition was accepted.

## Upgrade and uninstall

An upgrade restarts a workload only when its image or its settings changed. Push a new build
under a new tag and set `image.tag`; a rebuilt image under the same tag is not picked up by an
upgrade (`rollout restart` both Deployments, with `image.pullPolicy: Always` if the tag is pulled
from a registry). The token Secrets and `kfactory-definition` are not part of the release. If
Substrate rotates its CA, run `helm upgrade` again (with the new PEM in `substrate.caBundle` if you
set it), then `kubectl -n kfactory rollout restart deploy/kfactory-mcp-server`.

To remove kfactory: scale the controller to 0, delete each Agent's kagent session (ids in the
label `kfactory.dev/session-id`) as the controller's ServiceAccount, delete the Agents
(`-l app.kubernetes.io/name=kfactory`), then `helm uninstall` and delete the namespace (with the
token Secrets, `kfactory-definition`, the `kfactory-tools-` Harnesses and the Secrets you
created). To keep the namespace, also delete those Harnesses:
`kubectl -n kfactory delete harnesses -l kfactory.dev/tooling-base`.

## Limits

- The repositories of one install share one owner and one set of tokens (see
  [Several repositories in one install](#several-repositories-in-one-install)). Polling by default; a webhook can replace it (see
  [Webhook instead of polling](#webhook-instead-of-polling)). The controller then still reads
  GitHub after its own steps, when a turn ends and at a time limit, because it keeps no state
  and never reads a delivery's payload; and the chart does not expose the webhook's Service.
- Only the first round's description becomes the pull request body; later descriptions are not
  posted. The router's reasons are logged but not posted.
- A Failed Agent sends the issue to a person (the definition's `needsHuman` label). To retry
  the step, delete the Agent, then remove the label.
- A retried author session in round 1 starts again from the default branch head; in round 2 and
  later it starts from the head of the issue branch `kfactory/issue-<n>`.
- One definition per repository, read from its default branch; there is no per-issue or
  per-branch definition.
- [Network isolation](#network-isolation) is opt-in. The chart cannot establish whether the
  network plugin enforces sandbox traffic policies.
