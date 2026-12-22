---
title: "Project status"
weight: 70
---

# Project status and limits

kfactory is an **experimental proof of concept**, before 1.0. These pages describe what the
code does; this page says what of it has been seen working.

## What has run on a cluster

Chart **0.2.0**, the first release of the Go binary, took **one issue** of the demo repository
from the trigger label to `kfactory/decision` on one local cluster: a definition without a gate
stage, three reviewers, class `low`, round 1, shadow merge.

On 15 December 2026 the unreleased main branch ran on one local kind cluster. The stack was kagent
built from its main branch with the workspace `depth` change, every step on the `kagent` Harness
through `stepModels`, and an OpenAI-compatible model the platform owned (`existingModelConfig`).
Issues of the demo repository went through:

- the gate (accept);
- author rounds with feedback from the reviewers, up to the round limit and the hand-off to a
  person;
- the acceptance tester, security and docs reviewers.

The last issue ran every step in a [tooling image](../configuration/tooling) with Python. The
controller created one `kfactory-tools-` Harness from `kfactory-kagent`, kagent accepted it, and
Substrate ran each sandbox in the image. The author ran the test suite before it submitted. The
acceptance tester ran the suite and its own HTTP probe at the head and at the merge base, and passed. After
a second round for the docs reviewer, every reviewer passed and the issue reached `kfactory/decision`
(class `low`, automatic, shadow merge). On
an earlier issue without the image it had requested changes in every round, since it could run
nothing.

On 21 December 2026 chart 0.7.0 ran on one local cluster in webhook mode with real GitHub
deliveries, and then over two repositories of one owner. Signed deliveries answered `202` and
started a pass, unsigned ones `401`, and a rotated secret took effect without a restart. Two
issues, one in each repository, were labelled in the same second; each got its gate, author and
pull request in its own repository. A listed repository the Apps could not reach was skipped and
retried while the others were served. Not run: a resync making up for a lost delivery, and
duplicate deliveries.

## Not yet run with the Go implementation

- **[kfactory Studio](../studio)**: nothing has been sent to GitHub with `kfactory blueprint`. The unit
  tests use a stand-in for `gh`;
- **[feature branches](../studio/plan-a-feature)**: no parent with sub-issues has run on a cluster or
  against GitHub, and the webhook events for them have not been received from GitHub;
- the gate with an issue spec, and an edited issue as a reply;
- the gate's questions (`needsInfo`) and a reply;
- a declined round, the conflict answer, the retry from the issue branch;
- any step on the `kfactory-codex` Harness, and tooling images for the `claude` and `codex`
  runtimes;
- the automatic merge and the security reviewers' patch verification;
- two issues at once.

The controller tests simulate GitHub, Kubernetes and kagent. A kwok-based end-to-end script
checks validation and the TUI's output. Neither replaces a live run.

## Live acceptance matrix

Each scenario below awaits a live run on a release candidate, with a disposable repository and
an isolated cluster:

| Scenario | Evidence required |
| --- | --- |
| Starter definition | Gate accepts clear criteria, author opens a draft, both reviewers pass, a person gets the proof and review request. |
| CI failure | The first head fails, the next round fixes it, and the proof reports the new head. |
| Reviewer requests changes | The author addresses feedback on the same branch; reviewers judge the new commit. |
| Author declines | One hand-off comment and a needs-human label stop further rounds. |
| Controller restart | One proof and one review request after an interrupted delivery, with no replayed approval or merge. |
| Concurrent issues | Separate branches, sessions, reviews and proof bundles. |
| Webhook | Signed events wake reconciliation, duplicates do not repeat work, resync recovers a lost delivery. |
| Security patch | Every security reviewer verifies an eligible dependency fix and cites evidence for the same advisory; a plain pass or missing evidence goes to a person. |
| Studio | A blueprint sent from a computer creates its issues once, links them and labels the parent last. |
| Feature branch | Sub-issues are built in dependency order and merged into the feature branch, and one final pull request with the highest class goes to a person. |
| Automatic merge | Branch protection, App approval and merge of the reviewed head; a moved head or refusal prevents it. |

Keep feature branches, webhook mode, security patch automation and automatic merges experimental until
they are verified.

## Limits

- The repositories of one installation share one owner and one set of tokens; each has its own
  definition, read from its default branch. Two repositories per installation ran on a cluster
  on 21 December 2026. There is no per-issue or per-branch definition.
- Only the first round's description becomes the pull request body. The router's reasons are
  logged, not posted.
- A Failed Agent sends the issue to a person; nothing restarts it.
- The write path does not support symlinks, submodules or file modes.
- Automatic security patch merges depend on reviewer verification of one dependency
  and evidence for the same advisory from each security reviewer.
- Network isolation is opt-in.
- No cross-version compatibility guarantee before 1.0.

## Releases

Releases are cut by release-please from Conventional Commit messages. Each release carries:

- `kfactory_<os>_<arch>.tar.gz` for macOS and Linux on amd64 and arm64;
- the packaged Helm chart, also at `oci://ghcr.io/<owner>/kfactory/charts/kfactory`;
- the image `ghcr.io/<owner>/kfactory/runtime:<version>` for two platforms, with provenance and an SBOM;
- `kfactory.spdx.json` and `SHA256SUMS`, with build attestations on public repositories.

See the [release notes](https://github.com/paurosello/kfactory/releases).
