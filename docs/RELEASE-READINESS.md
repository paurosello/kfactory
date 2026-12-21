# Release evidence and upgrades

The [chart test history](../chart/kfactory/README.md#test-status) records a Go 0.2.0
run on one local cluster with no gate stage, three reviewers and a first-round shadow
decision, and a later run of the unreleased main branch on the `kfactory-kagent` Harness
with the gate, reviewer feedback up to the round limit, a hand-off and a tooling image.
The controller tests simulate external services. The kwok test checks
validation and dashboard output. Neither establishes live acceptance of a new release.

## Live acceptance matrix

Use a disposable repository and isolated cluster. Record the candidate commit, chart
version, image digest, Kubernetes and Helm versions, kagent revision and CRDs,
Substrate and gateway versions, model name and definition commit with each run.
Keep any evidence private and record only sanitized outcomes here. Every row below
awaits a live candidate run.

| Scenario | Evidence required |
|---|---|
| Starter definition | Gate accepts clear criteria, author opens a draft, both reviewers pass, a person gets the proof and review request. |
| CI failure | First head fails, the next round fixes it and the proof reports the new head. |
| Reviewer requests changes | Author addresses feedback on the same branch and reviewers judge the new commit. |
| Author declines | One hand-off comment and a needs-human label stop further rounds. |
| Controller restart | Interrupt delivery after `kfactory/decision` publication. Confirm one proof and one review request, with no replay of approval or merge. |
| Concurrent issues | Two labelled issues keep separate branches, sessions, reviews and proof bundles. |
| Preview | Preview status names the correct head and resources are removed after closure. |
| Webhook | Signed events wake reconciliation, duplicate events do not repeat work and resync recovers a missed delivery. |
| Security patch | An eligible dependency fix passes the advisory check. Missing evidence sends the change to a person. |
| Automatic merge | In a dedicated opt-in run, verify branch protection, App approval and merge of the reviewed head. A changed head or refusal must prevent that merge. |

Keep previews, webhook mode, security patch automation and automatic merges experimental
until verified independently. Keep automatic merging disabled in the default install.

## Upgrading before 1.0

No cross-version compatibility guarantee is established. Review the release notes and
[chart upgrade steps](../chart/kfactory/README.md#upgrade-and-uninstall).
Finish active work, retain the previous chart, image digest and values securely, and
validate the repository definition with the candidate binary. Rehearse the upgrade and
rollback on a disposable install. Check both workloads, the published definition and
a human-reviewed PR after the change. Rolling back Helm does not undo GitHub writes
or restore external sessions.

Before 1.0, publish the supported version combinations and tested upgrade and rollback
paths.
