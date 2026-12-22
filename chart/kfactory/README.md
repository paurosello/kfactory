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

Written for the stack in the build contract: kagent OSS `main` with the workspace `depth` change,
Agent Substrate OSS `v1.1.0-alpha2`, agentgateway OSS, the `claude` harness, API group
`api.kagent.dev/v1alpha3`. The chart runs the Go binary `kfactory` from one image; that binary and
image took one issue end to end on one local cluster. See [Test status](#test-status).

## What it installs

| Object | Purpose |
|---|---|
| Deployment `kfactory-controller` (1 replica) | Reads each repository's definition, polls the labelled issues of every repository in `github.repositories`, creates the Agents of each issue from the definition's role files (gate and author for the whole issue, router and reviewers per pull request head), moves each issue on by at most one step per poll, writes the proof bundle, sets `kfactory/decision` and runs the merge step. Mints the GitHub tokens into the three token Secrets and publishes each repository's definition in the ConfigMap `kfactory-definition`, under the key `<owner>.<name>.json`. Runs `kfactory controller`. |
| Service `kfactory-controller-webhook` (only with `controller.webhook.enabled`) | Where GitHub's webhook deliveries reach the controller, so a change on GitHub starts a pass at once instead of at the next poll. ClusterIP; the chart does not expose it. See [Webhook instead of polling](#webhook-instead-of-polling). |
| CRD `kfactoryruns.kfactory.dev` | Cluster-wide API for namespaced [run history](#run-history). |
| Deployment `kfactory-web` (only with `web.enabled`) | Read-only dashboard with a dedicated ServiceAccount, Role, RoleBinding and NetworkPolicy. See [Dashboard](#dashboard). |
| Deployment `kfactory-mcp-server` (2 replicas) and Service | The agents' tools and the author's write path (`POST /author/change`, `GET /author/submit.sh`). It verifies each session's Actor JWT itself and finds the session's issue, pull request, role and kind on the Agent labelled with the session id; which tools a session may call follows the kind. It reads the definitions from `kfactory-definition` and serves only Agents of the listed repositories, each with its own repository's definition. Its ServiceAccount may list Agents and get that one ConfigMap, nothing else. Runs `kfactory mcp-server`; `submit.sh` is built into the binary. |
| Gateway `kfactory-gw`, HTTPRoutes `kfactory-author` and `kfactory-review` with their backends and policies | The only path from a session to the tools. Each route verifies the session's Actor JWT (audience `kfactory-mcp`) and adds its own token header: `/author/*` adds `x-github-author-token` from Secret `kfactory-author-token`, `/review/*` adds `x-github-review-token` from Secret `kfactory-review-token`. |
| RemoteMCPServers `kfactory-author`, `kfactory-review` | The tool bindings, one per route. The chart creates no AgentTemplates. Use inline templates or bind existing ones below. |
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

The server serves MCP at `/mcp` only. Both MCP routes reach it through an `AgentgatewayBackend`
of type `mcp` whose target path is `/mcp`; that is
the rewrite. Each MCP backend lists only its route's tools; the server also denies a tool the
caller's kind does not own.

**Secrets the chart does not create.** The three token Secrets (`kfactory-git-read`,
`kfactory-author-token`, `kfactory-review-token`) are created and then patched in place by the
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
- The kagent Harness has run every step on a local cluster; the codex Harness is rendered and
  unit-tested only (see [Test status](#test-status)).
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
  gate and author, and `kfactory-review` for router and reviewer. Preserve the role's tool
  instructions and supply the actual sandbox gateway URL wherever the inline prompt uses
  `${KFACTORY_GATEWAY}`. The controller cannot substitute text inside an external template.
- A repository can use the embedded definition without any files. Version 1 definitions still
  require valid role files, including prompts. Their kind and security classification still
  apply. The repository cannot select arbitrary template names.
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

What the factory does is read from the watched repository; what it may do stays in this install.

| In the repository (`.kfactory/` on the default branch) | In the install (values and code) |
|---|---|
| `factory.yaml`: the labels (trigger, needs-info, ready, needs-human), the required CI contexts, the round limit and the checks timeout, the stages (`gate`, `author`, `route`, `checks`, `review`, `decide`; `author`, `checks` and `decide` are required, `review` lists 0 to 6 reviewers), the optional tooling images, how many sub-issues of a feature run at once (`features.parallel`) | Which token each kind of role gets (the gateway routes and the RemoteMCPServers); which image repositories may supply tooling images (`tooling.allowedImages`) |
| `policy.yaml`: the route policy (protected and sensitive paths, dependency manifests, the `low` class limits) | The write path's checks and the merge step |
| `roles/<name>.yaml`: one file per role named in the stages: its kind (`gate`, `author`, `router` or `reviewer`), description, model (`default` or `security`), whether its findings count as security findings, and its prompt | `merge.autoClasses`, `features.enabled`, attempts, turn and ready timeouts, the poll interval, polling or webhook, the models and the model of each step (`stepModels`) |

The format and its limits are in section 13 of the build contract. `.kfactory/**` is always a
protected path, whatever `policy.yaml` says, so a change to the definition always goes to a person.

**Read from the default branch only.** The controller reads `.kfactory/` at the head of the default
branch once per pass (cached by that commit), never from a pull request's head: an author could
otherwise rewrite its own reviewers. A change to the definition takes effect once it is merged.

**Every repository has its own definition.** A repository without `.kfactory/factory.yaml` is
not run: the controller sets `kfactory/definition` to `failure` with a message pointing to
`kfactory init`, and starts no issue. There is no definition built into the binary to fall back
to. `kfactory init` writes the starter once: `factory.yaml` (the spec gate, author, router,
acceptance tester and security stages, the labels `kfactory`, `kfactory:needs-info`,
`kfactory:ready` and `kfactory:needs-human`, required checks `ci` and
`security-scan` or the detected job names, three rounds and a checks
timeout of 1800 seconds), `policy.yaml` and one complete file under `roles/` for every
role the stages name. From then on the repository owns those files; upgrading kfactory never
changes them.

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
carries the annotation `kfactory.dev/definition` (the commit it was made from, or `default`), and
the proof bundle names it.

## Before you install

1. **The stack** from the contract: kagent OSS `main` built with the workspace `depth` change (the
   CRDs, the kagent controller and the harness image must all have it; on stock CRDs the field is
   pruned and the reviewers miss the merge base), Agent Substrate OSS `v1.1.0-alpha2`, agentgateway
   OSS with its `agentgateway` GatewayClass.
2. **kagent ServiceAccount sign-in**: `config.server.auth.serviceAccount.authority: kubernetes` in
   the kagent Helm values. The controller signs in with a projected token of its ServiceAccount
   `kfactory-controller` (audience `kagent-invocation`).
3. **The kfactory namespace in Agent Substrate's credential policy** (a value of the Substrate
   release): add `{atespace: <namespace>, allowedNamespaces: [<namespace>]}` to its
   `credentialProvider.namespacePolicies`, so sessions may use the model key and the read token.
4. **A snapshot location** the Substrate install can write to.
5. **Three GitHub Apps**, each installed on every repository in `github.repositories`
   (repository permissions, plus Metadata read):

   | App | Permissions | Used for |
   |---|---|---|
   | Author | Issues: write, Contents: write, Pull requests: write, Commit statuses: read, Checks: read, Actions: read. **No Workflows permission.** | The controller's own calls; Secret `kfactory-git-read` (contents read, checkouts); Secret `kfactory-author-token` (the `/author/*` route) |
   | Reviewer | Contents: read, Issues: read, Pull requests: write, Commit statuses: write | Secret `kfactory-review-token` (the `/review/*` route) |
   | Merger | Pull requests: write, Contents: write, Commit statuses: write | `kfactory/decision`, `kfactory/definition` on the default branch head, `kfactory/route` when the definition has no route stage, the approval and the merge, in the controller's memory only |

   The reviewer App needs Issues: read so that `get_pr` can give the reviewers the issue and its
   acceptance criteria. Without it the default acceptance tester answers `changes` on every
   head.

   The author App needs Actions: read so that `get_feedback` can give the author the failed step
   and the end of the log of a failed GitHub Actions job, whose check run carries no output of its
   own. Without it the author still sees the failed check, with no reason; the controller logs that
   the permission is missing.

   Note each App's ID, the logins `<app-slug>[bot]` of the author and reviewer Apps, and download a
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

```sh
kubectl create namespace kfactory

# the three App keys
kubectl -n kfactory create secret generic kfactory-author-app-key --from-file=private-key.pem=<author .pem>
kubectl -n kfactory create secret generic kfactory-reviewer-app-key --from-file=private-key.pem=<reviewer .pem>
kubectl -n kfactory create secret generic kfactory-merger-app-key --from-file=private-key.pem=<merger .pem>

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
refresh, the controller checks access for the author, reviewer and merger Apps. It logs the
repository and App for any failed check and skips that repository while serving the others. The
controller rechecks partial access after five minutes or `controller.tokenRefreshSeconds`, whichever
comes first. If none pass it mints no tokens and retries on the next poll. See
[controller recovery](../../docs/CONTROLLER.md#watched-repositories).

The three token Secrets cover the repositories that passed all three checks. The gateway and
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
# later, both:  --set 'merge.autoClasses={security-patch,low}'
```

Only `low` and `security-patch` can merge automatically; the chart refuses anything else. Even
when a class is listed, the controller merges only when every reviewer of the definition's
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
dependencies are read and written with Issues, branches and merges with Contents. This is read from
GitHub's published API description and was not tested on GitHub. Branch protection that matches
every branch may refuse the merges into the feature branch, and CI that runs only for pull requests
to the default branch does not report on a sub-issue's pull request, so its required checks never
arrive.

`controller.issueWorkers` bounds how many issues a pass handles at once in the whole install;
`features.parallel` bounds how many sub-issues of one feature are in progress.

## Webhook instead of polling

By default the controller asks GitHub every `controller.pollSeconds` (15) whether anything
changed. With `controller.webhook.enabled: true` GitHub tells it: a webhook delivery starts a pass
within seconds, and the controller reads GitHub only when it has a reason to.

When the controller reads GitHub in webhook mode (a full pass over the labelled issues):

| Reason | Why a delivery does not cover it |
|---|---|
| A delivery arrived, and once more `controller.pollSeconds` later | GitHub's lists can be a moment behind the delivery |
| The last pass took a step or met an error | Many steps only create or change an Agent in the cluster, so no delivery follows |
| An Agent ended its turn, failed or was deleted | A failed Agent leaves nothing on GitHub; the next step has to be found |
| The checks timeout of a pull request passed while no Agent was running | Nothing happens on GitHub when a check never reports |
| `controller.webhook.resyncSeconds` (300) passed since the last full pass | A delivery was lost. Set `0` to switch this off |

Between those, while an Agent is starting, in a turn or waiting for a retry, the controller looks
at its Agents every `controller.pollSeconds`, on Kubernetes and kagent only. A turn that runs for
half an hour costs no GitHub request until it ends. With no Agent unfinished and no reason above,
the controller waits for a delivery.

The controller also checks App access when refreshing installation tokens and checks for a
turn's effect before the turn is sent or retried and when it ends. A repository skipped during token refresh
schedules a [retry](#several-repositories-in-one-install) even when resync is disabled.

What changes and what does not:

- A delivery only says "look now". The controller checks its signature and never reads its
  payload; the pass that follows reads GitHub exactly as a poll does. State still lives on GitHub
  and on the Agents only.
- The webhook is the repository's, so other people's pushes, pull requests and CI runs send
  deliveries too, and the controller cannot tell them apart without reading them. Each starts a
  pass over the labelled issues; passes started this way begin at least 5 seconds apart, and one
  more follows after `controller.pollSeconds`. On a repository with constant activity that can
  be more full passes than polling makes, not fewer. The lists a pass reads are conditional
  requests, which GitHub does not count against the rate limit while they are unchanged.
- GitHub does not send a failed delivery again by itself, and the controller is one pod that
  restarts on an upgrade (it makes a full pass when it starts). The resync is what picks up a
  delivery lost at any other time. With `resyncSeconds: 0` there is none: a change whose delivery
  was lost is seen at the next full pass for any other reason, which on a quiet repository means
  the next delivery. Use `0` only if you watch the webhook's Recent Deliveries for failures.

Polling needs no way in from GitHub. The webhook does: GitHub must be able to reach the cluster
over HTTPS. If it cannot, stay with polling.

### Set it up

1. **Make a shared secret** and store it in the namespace. The chart never creates it.

   ```sh
   openssl rand -hex 32 > webhook-secret.txt
   kubectl -n kfactory create secret generic kfactory-webhook --from-file=secret=webhook-secret.txt
   ```

   Keep the file until step 4, then delete it. The controller ignores the newline at its end.

2. **Switch the mode on** in your values and upgrade:

   ```yaml
   controller:
     webhook:
       enabled: true
       # defaults, change them only if you need to:
       # port: 8090
       # secret: {name: kfactory-webhook, key: secret}
       # resyncSeconds: 300    # 0: never read GitHub without a reason
   ```

   ```sh
   helm upgrade kfactory ./kfactory -n kfactory -f my-values.yaml
   ```

   The controller restarts, listens on `POST /webhook`, and the chart adds the ClusterIP Service
   `kfactory-controller-webhook` (port 8090). Without the Secret the pod does not start (its
   volume cannot be mounted); with an empty one the controller stops at once and its log says so.

3. **Give GitHub a way in.** Publish `https://<your host>/webhook` and send it to the Service
   `kfactory-controller-webhook`, port 8090, path `/webhook`, with whatever serves HTTPS for your
   cluster. Whatever sits in front must pass the request body on unchanged, or the signature no
   longer matches. With the Gateway API and an internet-facing Gateway of your own that accepts
   routes from this namespace:

   ```yaml
   apiVersion: gateway.networking.k8s.io/v1
   kind: HTTPRoute
   metadata:
     name: kfactory-webhook
     namespace: kfactory
   spec:
     parentRefs:
       - {name: <your public gateway>, namespace: <its namespace>, sectionName: <its HTTPS listener>}
     hostnames: [<your host>]
     rules:
       - matches: [{path: {type: Exact, value: /webhook}, method: POST}]
         backendRefs: [{name: kfactory-controller-webhook, port: 8090}]
   ```

   The request must reach the controller with a `Content-Length` header; a chunked body that
   arrives as such is refused with `411`. A test tunnel made with `kubectl port-forward svc/...`
   follows one pod and stops when the controller restarts (every upgrade), so start it again after
   one.

   Do not use the chart's own gateway `kfactory-gw` for this: it serves plain HTTP for the
   sessions inside the cluster and is not meant to be reachable from outside. Publish only
   `/webhook`. GitHub lists the addresses its deliveries come from under `hooks` in
   `https://api.github.com/meta`, if you want to allow only those.

4. **Add the webhook on GitHub**, in each watched repository under Settings, Webhooks, Add
   webhook:

   | Field | Value |
   |---|---|
   | Payload URL | `https://<your host>/webhook` |
   | Content type | `application/json` |
   | Secret | the content of `webhook-secret.txt` |
   | SSL verification | enabled |
   | Which events | "Let me select individual events", then the nine below |
   | Active | checked |

   | Event | What it tells the controller |
   |---|---|
   | Issues | An issue got or lost a label (the trigger, ready, needs-info, needs-human), or was closed |
   | Issue comments | A person answered the gate's questions; the author declined a round (a comment on the pull request) |
   | Sub issues | With [feature branches](#feature-branches): a sub-issue was added to or removed from its parent |
   | Issue dependencies | With feature branches: a "blocked by" relation was added or removed |
   | Pull requests | The author opened the pull request or pushed a new head; a label changed; it was merged or closed |
   | Pull request reviews | A reviewer agent posted its review |
   | Pushes | The default branch moved, so the definition is read again |
   | Statuses | `kfactory/route`, the reviewers' `kfactory/<role>`, any required check that reports as a commit status |
   | Check runs | The required checks that GitHub Actions jobs report |

   An event you leave out is not lost, only late: the next full pass, at the latest the resync,
   sees the change anyway. Without a resync, leave none out. A webhook that was set up before
   feature branches existed lacks Sub issues and Issue dependencies: add them if you use feature
   branches, or rely on the resync.

5. **Check it.** GitHub sends a `ping` delivery when the webhook is saved. Under the webhook's
   Recent Deliveries it should show the response `202`, and the controller's log shows it:

   ```sh
   kubectl -n kfactory logs deploy/kfactory-controller | grep -E 'started|webhook'
   # ... watching OWNER/REPO on webhook deliveries (POST /webhook, port 8090), a resync every 300s; Agents are tended every 15s; ...
   # ... webhook: delivery ping
   # ... full pass (delivery) done in 1.8s
   ```

   Then label an issue: `webhook: delivery issues` is logged, then `full pass (delivery)`, and the
   first step follows. In webhook mode every full pass is logged with what started it (`start`,
   `delivery`, `follow-up`, `resync or time limit`) and how long it took. A pass reads each open
   labelled issue in turn, so the step can take a few seconds more per open issue.

   | Response in Recent Deliveries | Meaning |
   |---|---|
   | `202` | Accepted; a pass was started |
   | `401` | The signature is missing or does not match: the secret on GitHub and the one in the Secret differ, or something in front changed the body |
   | `503` | The controller has no secret: the Secret's key is empty |
   | `404`, `405`, `501` | Not `POST /webhook` |
   | `411` | No `Content-Length`: something in front passed the body on chunked |
   | no response, or a timeout | GitHub does not reach the controller: check step 3, and that the controller pod is running |

To change the secret, update the Secret and the webhook on GitHub; the controller reads the new
value once the kubelet has refreshed the mounted file (usually within a minute or two), without
a restart (deliveries in between answer `401` and are made
up for by the next pass). To go back to polling, set `controller.webhook.enabled: false`, upgrade,
and delete the webhook on GitHub.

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

## Test status

**Feature branches have not run on a cluster or against GitHub.** Unit tests with stand-ins for
GitHub, Kubernetes and kagent cover them, and the chart tests check the rendered switch.

**The Go binary first ran on a cluster as 0.2.0.** With the Go binary and its image, one issue of the demo repository went from the trigger label to `kfactory/decision` on one local cluster (14 December 2026): a definition without a gate stage, three reviewers, class low, round 1, shadow merge. Not run in that run: the gate stage and its tools, a second round (feedback, decline, the conflict answer, the retry from the issue branch), webhook mode, the automatic merge and the security patch check; the gate stage and later rounds ran with the Go binary on 15 December 2026 (below).

Not run on a cluster yet: a declined round and its hand-off comment, a
retry from the issue branch, a definition without a router or without reviewers, a role renamed
while its issue is in flight, the automatic merge itself and two issues at
once. Any step on the `kfactory-codex`
Harness has not run on a cluster: the chart test renders it and the controller tests check the
Agents it produces. Webhook mode and an install with more than one repository ran on 21 December
2026 (below); not run there: a resync that makes up for a lost delivery, duplicate deliveries, and
two repositories whose issues share a number (the controller test runs one controller over two
fake repositories that both have issue #1).
On 15 December 2026 the unreleased main branch ran on one local kind cluster, with kagent built
from its main branch with the workspace `depth` change. Every step ran on the `kfactory-kagent`
Harness through `stepModels`, with a platform-owned OpenAI-compatible ModelConfig
(`existingModelConfig`). Demo issues went through the gate (accept), author rounds with reviewer
feedback up to the round limit and the hand-off, and the acceptance tester, security and docs reviewers.
The last issue ran with `tooling.allowedImages` set and a `kagent` tooling image with Python. The
controller created one `kfactory-tools-` Harness from `kfactory-kagent`. kagent accepted it
(Agents Ready and Compatible), and Substrate ran every sandbox in the image. The author ran the
test suite, and the acceptance tester ran the suite and its own probe at the head and the merge base, then
passed. After a second round for the docs reviewer the issue reached `kfactory/decision` (class low,
automatic, shadow merge). Not run: tooling images for the `claude` and `codex` runtimes, and a copy made from
`existingHarness`.

On 21 December 2026 chart 0.7.0 (main at 4953876) ran on one local cluster with
`controller.webhook.enabled` and real GitHub deliveries, through a cloudflared quick tunnel in
front of the Service. The `ping` and `issues` deliveries answered `202` within a second; unsigned
and wrongly signed requests `401`; a chunked request through the tunnel `202` (the tunnel adds
`Content-Length`). A rotated Secret was picked up in about 46 seconds without a restart: a
redelivery under the old secret answered `401`, and `202` once the webhook on GitHub had the new
one. One issue went from the trigger label through the gate, the author and the router to the
hand-off (its CI never ran). The next step followed a delivery by 21 to 27 seconds, most of it the
pass reading each open labelled issue in turn. The same install then watched two repositories of
one owner, each with its own webhook: two issues labelled in the same second each got their gate
within about 25 seconds and their pull request in their own repository, with every Agent and
KFactoryRun on its own repository's key and both MCP server replicas serving both. A third listed
repository that the Apps were not installed on was skipped with one log line per App, retried
after five minutes, and the others were served throughout. When the cluster lost DNS for ten
minutes, the controller kept the definition in force and recovered by itself.

What is checked locally:

- `internal/charttest` (`go test ./internal/charttest/...`, skipped without `helm`) renders the
  chart with `helm template` and fake values (`internal/charttest/testdata/values.yaml`), runs
  `helm lint`, and checks: both Deployments run `image.repository` with the appVersion as the
  default tag (and `image.tag` and `image.pullPolicy` when set), with the arguments `controller`
  and `mcp-server` and no `command`; a missing `image.repository` is refused with a message;
  each Deployment sets exactly the environment variables its command reads (the list is in the
  test); the only ConfigMap rendered is `kfactory-substrate-ca`; both containers are non-root with a read-only root file system; the MCP server's probe is TCP on
  3000 and the controller has none; no AgentTemplate is rendered and the two RemoteMCPServers
  carry the contract's names and audience; each route lists the tools the contract gives its
  kinds; the RBAC rule by rule; neither `kfactory-definition` nor any Secret is rendered, and no
  key or token value; the automatic classes default to empty; polling is the default, and
  webhook mode adds the port, the secret mount and the Service, with no Secret and no RBAC change;
  `github.repositories` is joined into `KFACTORY_REPOS`, and a list with two owners, a repeated
  repository or a name without an owner is refused with a message; rendering without the cluster
  needs `substrate.caBundle` or `substrate.allowPlaceholderCA`, and against a faked API server the
  CA comes from the ClusterTrustBundle even with `allowPlaceholderCA`.
  It also renders the step models (`testdata/step-models.yaml`), existing ModelConfigs
  (`testdata/existing-models.yaml`), AgentTemplate bindings, `acceptanceTesterHarness`,
  `tooling.allowedImages` and the network policies with [`values.example.yaml`](values.example.yaml),
  runs `scripts/install.sh` against faked `helm` and `kubectl`, and renders the
  [platform chart](../kfactory-platform/README.md) with its example values and without a CA.
  It does not check the environment variables against the Go code itself.
- Each Go package keeps its unit tests next to its code; `go test ./...` from the top of the
  repository runs them all. This README vouches only for `internal/charttest`.
- `kfactory validate` is what a repository's CI runs to check its `.kfactory/` files. The chart test
  does not build or run the image, and the demo repository's CI step that
  runs it has not run on GitHub.
- `helm lint` and `helm template` pass.

Unverified points (from the code's comments, this chart and the runs above):

- That both workloads start and run as user 10001 from a read-only root file system with no
  writable volume, and that the controller reads the App keys (mode 0440) through `fsGroup`.
- Whether an approval by the merger App counts toward the required one (not run).
- That the repository's Actions jobs report under the names in the definition's
  `checks.required`; the run above saw `ci` and `security-scan` succeed on the head.
- The GitHub App permissions above: GitHub's REST pages do not list them per call. The reviewer
  App needs Issues: read (see the prerequisites). Reading a GitHub Actions job and its log with
  the author App's Actions: read is tested against the in-memory GitHub only.
- Branch protection on a private repository needs a paid plan or an organization.
- Bare policy patterns such as `Dockerfile` and `CODEOWNERS` match at the repository root only.
- Recovery after `kfactory/decision` publication has been tested with fake services only. The controller
  resumes a pending review request. An interrupted automatic merge on a still-open pull
  request goes to a person. A stop after kagent accepted a turn and before the Agent says
  `TurnSent` can still send that turn again.

## Limits

- The repositories of one install share one owner and one set of tokens (see
  [Several repositories in one install](#several-repositories-in-one-install)). Polling by default; a webhook can replace it (see
  [Webhook instead of polling](#webhook-instead-of-polling)). The controller then still reads
  GitHub after its own steps, when a turn ends and at a time limit, because it keeps no state
  and never reads a delivery's payload; and the chart does not expose the webhook's Service.
- Only the first round's description becomes the pull request body; later descriptions are not
  posted. The router's reasons are logged but not posted.
- A Failed Agent sends the issue to a person (the definition's `needsHuman` label); nothing
  restarts it.
- A retried author session in round 1 starts again from the default branch head; in round 2 and
  later it starts from the head of the issue branch `kfactory/issue-<n>`. The round 2 retry path
  has not run on a cluster.
- One definition per repository, read from its default branch; there is no per-issue or
  per-branch definition.
- [Network isolation](#network-isolation) is opt-in. The chart cannot establish whether the
  network plugin enforces sandbox traffic policies.
