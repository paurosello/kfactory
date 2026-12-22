# Onboarding a repository

Use a local checkout of the default branch. Each command reads the checkout's
definition, including uncommitted changes. The controller reads the default branch
on GitHub. Put flags before positional arguments. The repository root defaults to
the current directory.

## Agent workflow

Start with `kfactory llm tasks onboard`. Use `kfactory onboard --json` for a combined local
report before and after the edit. The [CLI reference](cli.md#read-only-agent-report)
covers source lookup, optional PR evidence and expected routing outcomes.
The individual commands below are available for deeper investigation.

## Preview a local setup

```sh
kfactory onboard --local
kfactory validate --hints
kfactory doctor --local
kfactory plan --files docs/greeting.md
kfactory plan --diff main...HEAD
```

Onboard detects project files and pull request workflow jobs, previews the starter
definition for a new repository, and prints readiness findings and
next steps. An existing definition supplies the checks and labels. Use
`--local` for a fully offline preview.

A repository without `.kfactory/factory.yaml` is not run: the controller sets
`kfactory/definition` to failure and starts no issue, and `validate`, `config resolve`, `doctor`,
`plan` and `explain` exit 1 naming the missing file. Write the definition with `kfactory init`.

```sh
kfactory init
kfactory config resolve
kfactory validate --hints
```

Init and onboard use the same proposal. Init writes the whole starter definition
(`factory.yaml`, `policy.yaml`, `issue-spec.md` and a complete file for every role its stages name) and
requires a new .kfactory directory. From then on the repository owns those files: edit them
directly, and no newer kfactory release changes them. The proposal excludes filtered, conditional, matrix,
dynamic, dependent, reusable and ambiguous jobs. Review the detected job names against actual reported contexts, especially matrix jobs, reusable
workflows, conditional jobs and external providers. When no jobs are detected or their count
exceeds the required-check limit, the starter's required checks stay. The router inspects the diff.
Leave path and manifest lists unset unless the project requires an unconditional rule. See
[the definition files](CONTRACT.md#13-the-definition-in-the-repository).

On a terminal, init then asks if it should add a line to `AGENTS.md` that points agents at
`.kfactory/issue-spec.md`, and if it should install the [kfactory Studio](../plugins/kfactory-studio/README.md)
skills for the project or for your user. Answer ahead with `--agents-md=yes|no` and
`--studio=project|user|no`. In a script without these flags init does neither and prints how. See
the [CLI reference](cli.md#init).

If the definition sets `features`, sub-issues open pull requests into a feature branch
`kfactory/issue-<n>`. Every required check must run there too: `validate --hints` warns about
workflow branch filters that leave these branches out, and `doctor --github` about rulesets and
branch protection rules that cover them.

Plan uses the policy classifier to estimate the minimum class.
A router can escalate it, and merge decisions require live
evidence and install settings. Use comma-separated relative paths for a
one-added-line-per-file estimate. Repeat `--files` to compare independent changes
in a single invocation. For a revision range, Git supplies actual line
counts. Renames count as delete plus add and binary diffs with unknown counts
are refused. No agents run.

## Check the installation

GitHub operations need an authenticated gh CLI. Set --repo OWNER/REPO to override
the checkout's target. Cluster checks need kubectl and use its current context.
The optional root argument comes last. Each external command has a 30 second limit.

```sh
kfactory doctor --local --github --cluster --namespace kfactory --json
kfactory onboard --repo example/shop
kfactory onboard --repo example/shop --cluster --namespace kfactory
kfactory onboard --repo example/shop --apply
```

Doctor defaults to local hints. Select one or more modes explicitly for additional
checks. GitHub checks inspect labels, default branch protection, checks on a
recent PR and, with `features` set, branch rules that cover feature branches. Cluster checks inspect available controller and MCP replicas, platform
resource references, App IDs, definition ConfigMap, gateway and MCP bindings.
Resource presence cannot verify GitHub App permissions, model access or network
connectivity. JSON output is an array of level and message pairs. Errors return
1, warnings alone return 0.

Onboard previews the setup with GitHub readiness checks. Include `--cluster` to
check an installation. The preview prints readiness findings even when remote
checks are unavailable. An invalid local definition or failed label creation
returns exit code 1. `--apply` creates the missing labels from the checkout's
current definition, so run `kfactory init` first in a new repository. You can rerun it after partial
failure. Repository registration, App installation, branch protection, deployment
and enabling automatic merges are separate operator actions. See the [installation
guide](../chart/kfactory/README.md).

## Inspect an issue

```sh
kfactory plan --issue 42
kfactory explain 42
```

Plan uses files from the open PR for kfactory/issue-42. Explain estimates the
current stage from issue labels and GitHub checks, including issues without an
open PR. Check [`kfactory web`](cli.md#web) for actual Agent phases. The estimate can lag a new
commit and does not verify the identity of check producers.
