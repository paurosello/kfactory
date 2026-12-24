# Operate kfactory with a coding agent

Use the requested section between the initial checks and verification below.
For local repository changes only, follow [ONBOARD.md](ONBOARD.md).

## Before any live change

1. Inspect authorized configuration read-only. Identify the Kubernetes context, namespace,
   release or Argo CD Application, repository names and deployment source of truth.
   Ask for missing or ambiguous targets. Pass context and namespace explicitly to commands.
   Never assume the current context is the intended cluster.
2. Use [published releases](https://github.com/paurosello/kfactory/releases). Read the
   chart guide, defaults and examples at the actual target revision. For raw access replace
   `main` and the path in `https://raw.githubusercontent.com/paurosello/kfactory/main/chart/kfactory/README.md`.
   If sources or artifacts are unavailable, report the gap. Never substitute a development build.
3. Keep private values outside the checkout. Use Secret references. Never print keys,
   raw Secrets, sensitive Helm output or credentials. Inspect existing labelled issues
   before enabling a watch since the controller can start work immediately.
4. Prepare the requested change below. Show a redacted diff, affected repos, restarts,
   any GitHub changes and recovery steps. Wait for approval before live writes. Apply only
   the reviewed scope through its owner. For GitOps, prepare the inventory change and
   follow the operator's review and sync process. Never patch a managed child directly.

## Install

- Confirm the first disposable repo and select the latest stable release unless pinned.
  Check for an existing installation first. Read [prerequisites](chart/kfactory/README.md#before-you-install)
  and [security guidance](SECURITY.md). Check kagent workspace depth, Agent Substrate,
  agentgateway, namespace policy, sandbox isolation, model access, App installations,
  Secret references, labels, branch protection and offline acceptance tester tooling.
  Report missing dependencies and their owners. Keep untrusted work off the cluster until isolated.
- Start from [example values](chart/kfactory/values.example.yaml). Set the repository,
  App metadata, models and matching image. Keep `merge.autoClasses: []`
  and `features.enabled: false`.
  For a published install use the [OCI commands](README.md#install-on-kubernetes)
  with the exact chart version and matching image tag. Render and server-dry-run that
  chart with the intended values before installing. Use explicit Helm `--kube-context`.
  For a source checkout, [the installer](scripts/install.sh) checks its local chart
  offline, then against the cluster. Only use `--apply` after approval.
- For an Argo CD fleet use the [platform guide](chart/kfactory-platform/README.md)
  and the dedicated namespace procedure below. Argo CD needs
  [Substrate's CA](chart/kfactory-platform/README.md#substrates-ca) in the values.

- If App keys are missing, offer the person `kfactory setup --repo OWNER/REPO --context NAME
  --namespace NAMESPACE`. It opens a page where they create the Apps. The namespace must exist, and the
  command must run on the computer with their browser, with `gh` and `kubectl` signed in. In the
  Helm values it shows, replace the words in capitals. Never read the key Secrets.

## Add a repository

- Confirm the full owner/name, the definition on the default branch (a repository without
  `.kfactory/factory.yaml` is not run; its owner writes one with `kfactory init`), required checks, labels,
  branch protection and access for author, reviewer and merger Apps, and the gate App if there is one. Check the
  per-repo webhook if enabled; with [feature branches](chart/kfactory/README.md#feature-branches)
  it also needs the events Sub issues and Issue dependencies, else changes wait for the resync. Report any missing repo setup separately.
- **Shared Helm release.** Confirm the same owner and permission to share credentials.
  Otherwise propose an isolated install. Append once to `github.repositories` in the
  existing values. Preserve every other entry and setting. Render and dry-run the [same chart version](chart/kfactory/README.md#several-repositories-in-one-install)
  with the complete updated values. Both workloads restart on a list change.
- **Argo CD platform.** Follow the [inventory format](chart/kfactory-platform/README.md).
  Use a fresh namespace with its own prerequisites and an existing approved profile.
  Render the platform chart and check only the intended Application changes. Review its
  diff before manual sync. Keep the existing source revision and image.
- If already registered, diagnose readiness without reapplying. If the installed version
  lacks the requested capability, report it and propose a separate upgrade.

## Upgrade

- Record installed chart, image digest, revision and overrides. Resolve the newest
  published stable release, excluding drafts and prereleases. Verify chart and image
  availability. Stop if already current, ahead or unable to establish a safe version path.
- Check [run history](chart/kfactory/README.md#run-history) before upgrading. Include the
  shared KFactoryRun CRD in the upgrade plan. Helm skips CRD upgrades. Coordinate ownership
  across releases and preserve existing run data.
- Review intervening release notes, [upgrade steps](chart/kfactory/README.md#upgrade-and-uninstall)
  and [upgrade policy](docs/RELEASE-READINESS.md#upgrading-before-10). Finish active work,
  preserve previous artifacts and values securely, and validate every watched definition
  with the candidate CLI. Flag obsolete values, incompatible Agents and external sessions.
  A release without definition presets runs only repositories that have their own
  `.kfactory/factory.yaml` with no `extends`: before upgrading, run `kfactory init` in
  every watched repository that has none, convert any `extends` file to the explicit
  files, and merge them to the default branch.
  Never delete sessions or Agents as routine cleanup.
- Render and dry-run the new values. Rendering without cluster access needs `substrate.caBundle`
  ([why and how](chart/kfactory/README.md#substrates-ca-without-cluster-access)). Preserve repository coverage and merge policy.
  Rehearse upgrade and rollback on a disposable install before production. Explain that
  Helm rollback cannot reverse GitHub writes or restore sessions. After approval upgrade
  the pinned chart and image together, or change the GitOps revision and image together.

## Verify and report

Run the [workload and gateway checks](chart/kfactory/README.md#check-that-it-works).
Confirm running versions, App access and the published definition for every affected
repo, including previous registrations. Check `kfactory/definition` on each default
branch head. With authorized access, from a checkout of the watched repository, run
`kfactory doctor --github --cluster --repo OWNER/REPO --namespace NAMESPACE`
using a kubeconfig scoped to the confirmed context. Report changed, verified and
blocked items separately. If a sync is pending, say so. For an end-to-end check use
an approved disposable issue and a human-reviewed PR. Never trigger work just to test access.
