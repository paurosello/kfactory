---
title: "Project status"
weight: 70
---

# Project status and limits

kfactory is preview software. Start with a disposable repository and an isolated cluster.
Keep human merging enabled while evaluating Studio, feature branches, webhooks and merge automation.
Use the [release checklist](https://github.com/paurosello/kfactory/blob/main/docs/RELEASE-READINESS.md)
to verify the workflows you depend on before upgrading.

## Limits

- No kagent release has the workspace `depth` field yet. Use kagent `main` at `0295692721c1` or later: see
  [The stack](../getting-started/install#the-stack).
- The repositories of one installation share one owner and one set of tokens; each has its own
  definition, read from its default branch. There is no per-issue or per-branch definition.
- Only the first round's description becomes the pull request body. The router's reasons are
  logged, not posted.
- A Failed Agent sends the issue to a person. The step is not retried until that person
  [deletes the Agent](../operations/troubleshooting#common-problems).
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
