---
title: "Install on Kubernetes"
weight: 20
---

# Install on Kubernetes

One installation of kfactory runs in **one namespace** and watches **one or more GitHub
repositories** of one owner, listed in `github.repositories`. The token Secrets, which the
gateway and Substrate use on the sessions' behalf, cover every listed repository, so list
together only repositories that may share that reach. Otherwise install once per repository,
or let the [platform chart](../../operations/platform) do that for you.

> [!WARNING]
> Isolate sandbox traffic before running untrusted tasks. Read [Security](../../security) and
> keep `merge.autoClasses: []` for your first runs.

## Check an existing platform

From a kfactory checkout, prepare your values file using the prerequisites below.
Use the local chart helper to check the file, then the target namespace, Kubernetes
APIs, gateway class and Secret references.

```sh
scripts/install.sh -f ../my-values.yaml --offline
scripts/install.sh -f ../my-values.yaml --context my-cluster -n kfactory
```

Append `--apply` to the second command to install or upgrade the local chart after
the checks pass. Confirm the image in your values matches this checkout. The checks
cannot verify Secret contents, model access, network isolation or GitHub permissions.

## Overview

You need `kubectl`, Helm, the GitHub CLI signed in (`gh auth login`), a checkout of kfactory at the
release you install, and the [`kfactory` CLI](../install-cli) of the same release.

1. Prepare the stack: kagent, Agent Substrate and agentgateway.
2. Create the GitHub Apps and install them on the repository.
3. Protect the default branch and create the labels.
4. Create the Secrets and a values file.
5. Install the Helm chart and check it.

## The stack

kfactory is written for this stack:

| Component | Version |
| --- | --- |
| kagent OSS | `main` at [`0295692721c1`](https://github.com/kagent-dev/kagent/commit/0295692721c1113c75239a2735af27bae4937872) or later |
| Agent Substrate OSS | `v1.1.0`, the version that kagent commit pins |
| agentgateway OSS | with its `agentgateway` GatewayClass |
| kagent API group | `api.kagent.dev/v1alpha3` |
| Harness | `claude` |

That kagent commit adds the workspace `depth` field, which gives reviewers the merge base. No
kagent release has it yet: `v1.1.1` and earlier drop the field. Use one of these:

- **A kagent nightly** of that commit or a later one. The charts are
  `oci://ghcr.io/kagent-dev/kagent/helm/kagent-crds` and `oci://ghcr.io/kagent-dev/kagent/helm/kagent`,
  version `0.0.0-alpha.g<first 12 characters of the commit>`. Nightlies run once a day, so not
  every commit has one.
- **Your own build** of that commit, with `make build` in a kagent checkout.

Take the CRDs, controller and harness images from the same build. A
[tooling image](../../configuration/tooling) must also be built from that build's runtime image.

Configure the stack as follows:

- **kagent ServiceAccount sign-in.** Set `config.server.auth.serviceAccount.authority: kubernetes`
  in the kagent Helm values. The kfactory controller signs in with a projected token of its
  ServiceAccount `kfactory-controller` (audience `kagent-invocation`).
- **Substrate credential policy.** Add the kfactory namespace to the Substrate release's
  `credentialProvider.namespacePolicies`:
  `{atespace: <namespace>, allowedNamespaces: [<namespace>]}`, so sessions may use the model key
  and the read token.
- **Snapshot location.** A bucket or path the Substrate install can write session snapshots to.

> [!CAUTION]
> Use a dedicated cluster until you verify that sandbox access to the kagent runtime cannot
> control other sessions. See [Network isolation](../../operations/network-isolation).

## GitHub Apps

The quickest way is `kfactory setup`, once the namespace exists:

```sh
kubectl create namespace kfactory
kfactory setup --repo example-org/orders
```

It opens a page on your computer that creates the four Apps below with the right permissions, stores
their keys as Secrets in the cluster and shows what is left to do. See the
[CLI reference](../../reference/cli#setup). To do it by hand instead, follow the rest of this section.

- The page opens the next step, starting with the gate App. **Show how** opens a later one.
- It covers one repository. Install the Apps on your other repositories on GitHub.
- Its model step accepts the Secret `kfactory-model` or a ModelConfig of your own in the namespace. With
  the key in another Secret it stays open: carry on with the later steps.
- It shows the required Helm values. Replace the words in capitals.

Create three GitHub Apps, and preferably the fourth for the gate, and install each on every watched
repository. Each needs Metadata: read plus
the repository permissions below.

| App | Permissions | Used for |
| --- | --- | --- |
| **Author** | Issues: write, Contents: write, Pull requests: write, Commit statuses: read, Checks: read, Actions: read. **No Workflows permission.** | The controller's own calls; the Secret `kfactory-git-read` (checkouts); the Secret `kfactory-author-token` (the `/author/*` route) |
| **Reviewer** | Contents: read, Issues: read, Pull requests: write, Commit statuses: write | The Secret `kfactory-review-token` (the `/review/*` route) |
| **Merger** | Pull requests: write, Contents: write, Commit statuses: write | `kfactory/decision`, `kfactory/definition`, `kfactory/route` when there is no router, the approval and the merge. Kept in the controller's memory only. |
| **Gate** (optional) | Issues: write | The Secret `kfactory-gate-token` (the `/gate/*` route): the spec gate's comments and labels |

The reviewer App needs Issues: read so that reviewers can see the issue and its acceptance
criteria. Without it the default acceptance tester answers `changes` on every head.

The author App needs Actions: read so that the author sees why a GitHub Actions job failed (the
failed step and the end of its log). Without it the author sees the failed check with no reason.

The gate App is optional and recommended. With it, GitHub shows the spec gate's questions and
acceptance criteria under the gate's own name. Without it they appear under the author App's.

Note each App's ID and the logins of the author, reviewer and gate Apps (`<app-slug>[bot]`), and
download a private key for each. See [Credentials](../../concepts/credentials) for
why they are separate.

## The repository

- **Branch protection** on the default branch: every context in the definition's
  `checks.required` (default `ci` and `security-scan`) as a required status check, one
  approving review, and code owner review if the repository has a `CODEOWNERS` file for its
  protected paths. GitHub then refuses any merge that does not meet them, including the
  factory's. You may also require the reviewer contexts (`kfactory/acceptance-tester`,
  `kfactory/security`).
- **Labels** the definition names. By default: `kfactory`, `kfactory:needs-info`,
  `kfactory:ready` and `kfactory:needs-human`. `kfactory onboard --apply` creates them.
- **A CI workflow** whose jobs report the contexts in `checks.required`. They must run on every
  pull request, drafts included: a skipped required check does not count as passed.
- **The definition**, `.kfactory/` on the default branch: a
  [version 1 definition](../../configuration/definition) that the repository owns.
  `kfactory init` writes the starter once; without `.kfactory/factory.yaml` the factory does not
  run in the repository.

Prepare and check the configuration from a local checkout:

```sh
kfactory init                        # skip if .kfactory/ already exists
kfactory validate --hints
kfactory doctor --local
kfactory plan --files docs/greeting.md
```

Compare the required checks with your actual CI job names, confirm any mandatory review rules, and
merge the configuration into the default branch.

## Secrets

If you used `kfactory setup`, the namespace and the App keys exist already. Create only the model key,
unless you use an existing ModelConfig.

```sh
kubectl create namespace kfactory

kubectl -n kfactory create secret generic kfactory-author-app-key \
  --from-file=private-key.pem=<author .pem>
kubectl -n kfactory create secret generic kfactory-reviewer-app-key \
  --from-file=private-key.pem=<reviewer .pem>
kubectl -n kfactory create secret generic kfactory-merger-app-key \
  --from-file=private-key.pem=<merger .pem>
# only with a gate App
kubectl -n kfactory create secret generic kfactory-gate-app-key \
  --from-file=private-key.pem=<gate .pem>

kubectl -n kfactory create secret generic kfactory-model \
  --from-file=api-key=<file with the key>
```

The chart never creates a Secret; it only names them. Keep keys out of values files.

## Values

Copy the example values from a kfactory checkout that matches the release, to a place outside
any repository. The Helm commands in these docs run from the root of that checkout and read
`../my-values.yaml`:

```sh
cp chart/kfactory/values.example.yaml ../my-values.yaml
```

Set the repository, App IDs and bot logins, the model, the image, the Substrate worker image
and the snapshot location. If you created the gate App, uncomment `github.apps.gate` and fill in both
fields. Leave `merge.autoClasses` empty. Every value is described in
[Helm values](../../configuration/helm-values).

## Install the chart

### From a release

Set `OWNER` to the lowercase registry owner and `VERSION` to the published version without
the leading `v`.

```sh
helm install kfactory "oci://ghcr.io/${OWNER:?set OWNER}/kfactory/charts/kfactory" \
  --version "${VERSION:?set VERSION}" -n kfactory -f ../my-values.yaml \
  --set-string image.repository="ghcr.io/$OWNER/kfactory/runtime" \
  --set-string image.tag="$VERSION" --wait
```

### From source

Build the image from the root of the kfactory repository and push it to a registry the
cluster can pull from:

```sh
docker build --build-arg VERSION=<version> -t <registry>/kfactory:<version> .
docker push <registry>/kfactory:<version>
```

The `Dockerfile` builds one static binary onto `gcr.io/distroless/static-debian12:nonroot`.
Without buildx the image is built for the build machine's architecture; use
`docker buildx build --platform linux/amd64,linux/arm64 --push ...` for other clusters. For a
local kind cluster, `kind load docker-image <registry>/kfactory:<version> --name <cluster>`
instead of pushing.

Then, from the root of the checkout:

```sh
helm lint chart/kfactory -f ../my-values.yaml
helm install kfactory chart/kfactory -n kfactory -f ../my-values.yaml
```

The chart refuses to install, naming the value, when a required value is missing.

Helm copies Substrate's CA from the cluster. Rendering without cluster access (Argo CD, `helm
template`, `--dry-run=client`) cannot, so it needs
[`substrate.caBundle`](../../operations/platform#substrates-ca). Preview an install with
`--dry-run=server` instead. To check only the chart, add `--set substrate.allowPlaceholderCA=true`
to `helm template`, and never apply its output.

## What gets installed

| Object | Purpose |
| --- | --- |
| Deployment `kfactory-controller` (1 replica) | Runs `kfactory controller`: reads the definition, drives each issue, mints tokens into Secrets, publishes the ConfigMap `kfactory-definition`. |
| Service `kfactory-controller-webhook` | Only with `controller.webhook.enabled`. ClusterIP. |
| Deployment `kfactory-mcp-server` (2 replicas) and Service | Runs `kfactory mcp-server`: the agents' tools and the author's write path. |
| Gateway `kfactory-gw`, HTTPRoutes `kfactory-author`, `kfactory-review`, and `kfactory-gate` with a gate App | The only path from a session to the tools. Each route verifies the session's JWT and adds its own token header. |
| RemoteMCPServers `kfactory-author`, `kfactory-review`, and `kfactory-gate` with a gate App | The tool bindings, one per route. |
| WorkerPool `kfactory-pool`, Harness `kfactory`, ModelConfigs `kfactory-model` and `kfactory-security-model` | Where agents run and which models they use. |
| ModelConfig `kfactory-model-<step>` per `stepModels` entry; Harness `kfactory-codex` or `kfactory-kagent` when an entry asks for it | A model for one step. See [A model per step](../../configuration/helm-values#a-model-per-step). |
| CRD `kfactoryruns.kfactory.dev` | Cluster-wide API for [run history](../../configuration/helm-values#run-history). Installing it needs cluster-level permission. |
| ConfigMap `kfactory-substrate-ca` | Substrate's CA, with which the gateway and the MCP server read the issuer's keys. |
| Deployment `kfactory-web` | Only with `web.enabled`: the [dashboard](../../operations/dashboard). |
| NetworkPolicies | Only with `networkPolicy.enabled` and `networkPolicy.workerEgress.enabled`. See [Network isolation](../../operations/network-isolation). |

The controller creates and patches the token Secrets (`kfactory-git-read`,
`kfactory-author-token`, `kfactory-review-token`, and `kfactory-gate-token` with a gate App) and the ConfigMap `kfactory-definition`.
They are not part of the Helm release, so `helm upgrade` never resets them and
`helm uninstall` leaves them behind. The same holds for the `kfactory-tools-<hash>` Harnesses it
creates for [tooling images](../../configuration/tooling) when `tooling.allowedImages` is set.

Every workload runs the same image as user 10001 with a read-only root file system.

## Check the installation

```sh
kubectl -n kfactory rollout status deploy/kfactory-controller --timeout=180s
kubectl -n kfactory rollout status deploy/kfactory-mcp-server --timeout=180s
kubectl -n kfactory wait --for=condition=Programmed gateway/kfactory-gw --timeout=180s
kubectl -n kfactory logs deploy/kfactory-controller --tail=50
kubectl -n kfactory get configmap kfactory-definition -o jsonpath='{.data.<owner>\.<name>\.json}'   # one key per repository
```

From a checkout of the watched repository with its merged `.kfactory/`, and with the GitHub CLI and
kubectl configured (`--cluster` uses the current context):

```sh
kfactory doctor --github --cluster --repo example-org/orders --namespace kfactory
kfactory onboard --repo example-org/orders           # preview missing labels
kfactory onboard --repo example-org/orders --apply   # create them
```

On GitHub, the commit status `kfactory/definition` on the default branch head should be
`success`. You are ready to [run your first issue](../first-issue).
