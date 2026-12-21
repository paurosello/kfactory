---
title: "Routing and classes"
weight: 30
---

# Routing and classes

Every pull request head gets a **route**: a **class** that says how careful the path to merge
must be, and whether it needs a **preview** deployment. The route is published as the commit
status `kfactory/route` with a description like `class=low preview=no`.

## Classes

| Class | Rank | Meaning | Preview |
| --- | --- | --- | --- |
| `low` | 0 | Harmless edits or narrow, well-tested fixes | optional |
| `security-patch` | 0 | One existing dependency updated to address a published vulnerability | optional |
| `normal` | 1 | Features, interfaces and other behavior changes | yes |
| `sensitive` | 2 | Changes to trust, permissions, secrets, build integrity or other dependencies | yes |

Only `low` and `security-patch` can [merge automatically](../merging), and only when
the operator enables them. A match in `preview_paths` always requires a preview.

## How a diff is classified

The [policy](../../configuration/policy) sets the **floor**, the least strict permitted class.

1. `.kfactory/**` and any explicit protected or sensitive path force **sensitive**.
2. Optional manifest rules reserve an isolated modification for **security-patch** review.
   Other changes involving listed manifests are **sensitive**. A listed, modified
   `go.mod` and its listed, modified `go.sum` count as one.
3. Otherwise the router starts at **low** within both size limits. Larger or empty diffs
   start at **normal**. Missing or incomplete patches require at least **normal**, and so does
   an added line that silences a linter or scanner finding (`nosec`, `nolint`, `nosemgrep`,
   `NOSONAR`, `noqa`, `eslint-disable`, `@SuppressWarnings`, `tfsec:ignore`, `trivy:ignore`,
   `kics:ignore`, `checkov:skip`, `gitleaks:allow`, `pragma: allowlist secret`).

## The router

The starter definition runs a router for each head. It reads the actual patches, issue and
acceptance criteria. With the starter's policy:

| Change | Expected class | Why |
| --- | --- | --- |
| Correct a typo in a login comment | low | No executable effect |
| Change session lifetime in that file | sensitive | Changes who retains access |
| Add a display preference and tests | normal | Introduces behavior |
| Update one existing library and its matching lock entry for a documented CVE | security-patch | Isolated fix, regardless of language |
| Include a new package or unrelated code in that update | sensitive | Changes more than the vulnerable version |

The router can select **security-patch** from a low floor when all files are modified.
It can always raise risk or request a preview. The server enforces the floor and required
preview. No onboarding inventory of security code or dependency files is needed.

Without a `route` stage, the controller uses the rules alone. A small change also needs
all paths in `low.paths`, a match in `low.test_paths`, or `bugfix_needs_test: false` to
qualify for low. Otherwise it is normal.

## The security patch check

The same check applies across languages. For example, an update to a Ruby dependency
and its lock entry can qualify without any configured file list.

1. The issue names a published advisory. The router identifies an isolated fix.
2. Each security reviewer inspects the full change on this head, including lock data
   and checksums. Only one existing dependency may change. The reviewer checks that
   the new version is a stable release at or above the fix for the affected line.
3. Reviewers choose authoritative sources such as upstream release notes, advisory
   records or a backport commit. They explain why the base is vulnerable and how the
   new resolution fixes it. If the evidence is inconclusive, they omit verification.
4. Every security reviewer must pass without findings and submit
   [verification details](../../reference/mcp-tools#patch-verification) for the same
   advisory. Each can cite different sources. The controller trusts this judgment.

A plain pass, missing evidence or conflicting advisory identifiers sends the merge
to a person. The [other merge requirements](../merging) still apply.

## Preview it locally

`kfactory plan` runs the same classifier without any agent:

```sh
kfactory plan --files docs/greeting.md,tests/test_greeting.py
kfactory plan --diff main...HEAD
kfactory plan --issue 42
```

`--files` estimates one added line per file; `--diff` uses real line counts from Git. No mode
reads the patch text, so `plan` does not see an added suppression or an incomplete patch. A
router can still escalate either answer.
