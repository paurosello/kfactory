# kfactory

> [!WARNING]
> **Preview software.** kfactory is a preview and is not meant to be used as is yet.
> Expect breaking changes, and run it only against disposable repositories on a dedicated cluster.
> It also needs upstream kagent `main` at [`0295692721c1`](https://github.com/kagent-dev/kagent/commit/0295692721c1113c75239a2735af27bae4937872)
> or later: no kagent release has the workspace `depth` field yet.

Label a GitHub issue `kfactory`. An agent opens a draft PR, an independent acceptance tester
tests the change, and a security reviewer examines the diff. You get a **proof bundle**
with the commits, checks, reviews and merge decision. A person merges by default.

[Explore the workflow](https://paurosello.github.io/kfactory/) · [Read the documentation](https://paurosello.github.io/kfactory/docs/)

![Review sends PR #57 back to the author once. The revised PR passes CI and review. Policy allows auto-merge for this low-risk change, so kfactory merges the PR and issue #42 closes.](site/static/images/kfactory.gif)

The router reads the diff to classify risk and recognize security updates across
languages. Security reviewers verify an isolated dependency fix on the exact head.
For automatic patch merges, every security reviewer must cite sources and explain
why the base is vulnerable and how the change fixes the same advisory.
Only add path rules when every edit there requires review. They bring in a person only while the
operator leaves `sensitive` out of `merge.autoClasses`. A change to `.kfactory/**` always needs one. See
[the definition files](docs/CONTRACT.md#13-the-definition-in-the-repository) for the routing and
merge checks.

## Draw it at home, build it in the factory

The factory builds what the issue says. **kfactory Studio** helps you say it: a plugin for Claude Code
and Codex, on your own computer, that turns "make this button green" into a clear issue, or a large
idea into a parent issue with sub-issues. It asks a few questions, shows you the exact issues with
`kfactory blueprint show`, and creates them on GitHub with your own `gh` login when you approve. It is optional and
needs no access to the cluster. [Install the Studio](site/content/docs/studio/install.md).

**Feature branches** let the factory build those sub-issues in order on one branch and open a single
pull request at the end. They are off by default: the operator sets `features.enabled` and the
repository sets `features.parallel`. [Plan a feature](site/content/docs/studio/plan-a-feature.md)
says what then merges by itself.

Try Studio and feature branches on a disposable repository first.

## Start with your AI agent

Paste one prompt into a coding agent. Open the target repo for onboarding.
For cluster tasks, give the agent access to your deployment configuration.
It will check the target and show a plan before making live changes.

### Install the CLI locally

Check [GitHub Releases](https://github.com/paurosello/kfactory/releases) for prebuilt binaries.

```text
Install the prebuilt kfactory CLI locally from paurosello/kfactory GitHub Releases.
Match my controller version if known, otherwise use the latest stable release.
Detect my OS and CPU. Verify the archive against SHA256SUMS from the same release
before extracting it. Install in ~/.local/bin, check PATH, and run kfactory version.
Stop if assets are missing or verification fails. Do not build from source or change
my cluster.
```

[Download and verify the binary yourself](docs/install-cli.md) on macOS or Linux.
The archives and container image include the project license and third-party notices.

### Prepare this repo for kfactory

```text
Onboard this repository to kfactory using https://raw.githubusercontent.com/paurosello/kfactory/main/ONBOARD.md
Prepare a local change, validate it, and tell me what still needs an operator. Leave GitHub and the cluster unchanged.
```

### Install kfactory on a cluster

```text
Install kfactory on my Kubernetes cluster for a first repository. Follow “Install” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Check prerequisites and confirm the context and repo with me.
Wait for my approval of the plan, then install and verify.
```

### Add a repo to an existing installation

```text
Register this GitHub repo with my existing kfactory installation. Follow “Add a repository” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Confirm the repo and cluster. Preserve existing repos and versions.
Wait for my approval of the diff, then apply and verify all watched repos.
```

### Update kfactory to the latest stable release

```text
Upgrade my kfactory installation to the latest stable release. Follow “Upgrade” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Show current and target versions, breaking changes and rollback steps.
Wait for my approval, then upgrade and verify.
```

### Ask a question

```text
Use https://raw.githubusercontent.com/paurosello/kfactory/main/llms.txt to find the relevant kfactory docs.
Answer my question in plain language, cite the source and flag version differences. Make no changes.
My question is [your question].
```

If your agent cannot fetch URLs, give it a kfactory checkout and point it to the named file.
To pin the instructions, replace `main` with a reviewed commit SHA.

![A labelled issue becomes a draft PR. Failed checks or review feedback send it back to the author. A person reviews the proof bundle before merging.](docs/images/issue-flow.svg)

**Where agents run.** kfactory runs on Kubernetes. **kagent OSS** manages agent sessions,
and **Agent Substrate** gives each session its own sandbox. The author and acceptance tester work
in separate sandboxes. Agents use role-specific tools to interact with GitHub without
holding GitHub tokens. Every role can send data to its model provider.
See [sandbox egress by step](site/content/docs/operations/network-isolation.md#sandbox-egress-by-step).

**Experimental.** Start with a disposable repository. The chart's network policies are off
by default. [Restrict sandbox traffic](chart/kfactory/README.md#network-isolation) before
running untrusted tasks.

| I want to… | Start here |
| --- | --- |
| Use an existing installation | [Set up a repository](#set-up-a-repository) and [run your first issue](#run-your-first-issue) |
| Operate the platform | [Install on Kubernetes](#install-on-kubernetes) |
| See it work on real issues | [Examples](https://paurosello.github.io/kfactory/docs/examples/) |

## Set up a repository

From the target checkout, start with a read-only preview. [Install the CLI](docs/install-cli.md), then run

```sh
kfactory onboard --local
```

A repository needs its own definition: without `.kfactory/factory.yaml` kfactory does not run
it. With no `.kfactory/` yet, run `kfactory init`. It writes the starter definition, which the
repository owns from then on: `factory.yaml` with the stages and required checks, `policy.yaml`,
and one complete file under `.kfactory/roles/` per role. For a repository whose CI reports
`test` and `security`, the parts of `factory.yaml` you edit most look like this (the file also
sets labels and limits).

```yaml
version: 1
checks:
  required: [test, security]
stages:
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
```

Review detected job names against a real PR, check protected paths, then run

```sh
kfactory validate --hints
kfactory plan --files docs/greeting.md --files main.go,main_test.go
kfactory onboard
```

Each `--files` group is a separate estimate. Substitute actual paths from your checkout.
The last command checks GitHub through `gh`. Only `onboard --apply` creates missing
labels. See [onboarding](docs/ONBOARDING.md) for details.
The controller reads the default branch, so merge reviewed configuration there.

Confirm the operator has registered the repository, installed the Apps and provided offline
tools for the acceptance tester through a [tooling image](chart/kfactory/README.md#project-tooling-images)
([Go, Python and Node recipes](tooling/README.md))
or [acceptance tester sandbox](chart/kfactory/README.md#acceptance-tester-sandbox). If the platform is running,
[verify the installation](#verify-the-installation).

## Install on Kubernetes

Follow the [installation prerequisites](chart/kfactory/README.md#before-you-install)
to prepare kagent, Agent Substrate, agentgateway,
the namespace, GitHub Apps, Secrets, labels and branch protection.
Once the namespace exists, `kfactory setup --repo OWNER/REPO` opens a local page that creates the
GitHub Apps and stores their keys as Secrets. See the [CLI reference](docs/cli.md#setup).

**Isolate sandbox traffic before running untrusted tasks.** Review the
[security guidance](SECURITY.md) and keep `merge.autoClasses: []` and `features.enabled: false` for your first run.

<details>
<summary>Install a published Helm chart and matching image</summary>

From a kfactory checkout matching the release, set `OWNER` to the lowercase
registry owner and `VERSION` to the published version without the leading `v`.

```sh
cp chart/kfactory/values.example.yaml ../my-values.yaml
```

Edit `../my-values.yaml` for your environment. Keep it outside the repository.
Then install and verify both deployments.

```sh
helm install kfactory "oci://ghcr.io/${OWNER:?set OWNER}/kfactory/charts/kfactory" \
  --version "${VERSION:?set VERSION}" -n kfactory -f ../my-values.yaml \
  --set-string image.repository="ghcr.io/$OWNER/kfactory/runtime" \
  --set-string image.tag="$VERSION" --wait
kubectl -n kfactory rollout status deployment/kfactory-controller
kubectl -n kfactory rollout status deployment/kfactory-mcp-server
```

</details>

For a source build, follow the [local chart and image instructions](chart/kfactory/README.md#build-the-image).
Run `scripts/install.sh -f ../my-values.yaml --offline` to check the local chart.
Omit `--offline` for read-only cluster checks. Add `--apply` to install or upgrade.

### Verify the installation

From a checkout of the watched repository, with GitHub CLI and kubectl configured, substitute your
repository and namespace below.

```sh
kfactory doctor --github --cluster --repo example-org/orders --namespace kfactory
kfactory onboard --repo example-org/orders
```

`onboard` reports readiness and missing labels. Add `--apply` to the same command to create them.
[Check the installation](chart/kfactory/README.md#check-that-it-works) and confirm
that `kfactory/definition` succeeds on the default branch.

## Run your first issue

In a disposable repository with checks named `ci` and `security-scan`, open an
issue with a small, verifiable request.

> Create `docs/greeting.md` containing only `Hello, world!` followed by a newline.
> Leave all other files unchanged.

1. **Apply the `kfactory` label.** If the agent asks for clarification, reply on the issue;
   it reads the reply once your newest comment is a minute old (`limits.replyWaitSeconds`).
2. **Follow the draft PR** on `kfactory/issue-<number>`. Run [`kfactory web`](docs/cli.md#web) and
   open `http://127.0.0.1:8080/` to follow the agents live. Add `--kagent-url` with your
   kagent UI base URL for session links. Open **Runs** for retained history, including
   merged PRs. The dashboard reads Kubernetes only.
   Use `kubectl -n kfactory get kfactoryruns` for a summary. See
   [run tracking and upgrades](chart/kfactory/README.md#run-history).
3. **Review the result.** Inspect the diff, proof bundle and required checks on
   the latest commit before merging.

If CI fails, a reviewer requests changes, or a security reviewer leaves inline findings, the author can revise the PR.
When an otherwise eligible automatic merge falls behind its base, kfactory updates the branch
and asks the author to resolve text conflicts. The new head goes through checks and reviews again.
The default configuration allows three rounds. If the author declines a revision
or reaches the limit, kfactory hands the work to a person.

## Documentation

The [documentation site](site/) covers concepts, configuration and operations in one place.
Preview it with `cd site && hugo server` (needs Hugo extended).

| Task | Guides |
| --- | --- |
| Configure a repository | [Onboarding and issue inspection](docs/ONBOARDING.md) · [Definition files](docs/CONTRACT.md#13-the-definition-in-the-repository) · [Setup skills](skills/README.md) |
| Operate the controller | [Scheduling and recovery](docs/CONTROLLER.md) · [Web dashboard](internal/web/README.md) |
| Manage multiple repositories | [Platform chart](chart/kfactory-platform/README.md) · [Shared AgentTemplates](chart/kfactory/README.md#platform-managed-agents) |
| Review permissions and merge rules | [Security](SECURITY.md) · [Automatic merging](chart/kfactory/README.md#the-automatic-route) · [Configuration contract](docs/CONTRACT.md) |
| Plan an upgrade | [Live test matrix and upgrade policy](docs/RELEASE-READINESS.md) · [Helm upgrades](chart/kfactory/README.md#upgrade-and-uninstall) |
| Contribute | [Contribution guide](CONTRIBUTING.md) · [Repository layout](AGENTS.md) |

For offline agent guidance, run `kfactory llm tasks onboard` and inspect the checkout with `kfactory onboard --json`. Use `kfactory llm schema onboard` for the report format. See the [CLI reference](docs/cli.md).
