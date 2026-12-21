---
title: "Acceptance tester sandbox"
weight: 40
---

# Acceptance tester sandbox

The starter's `acceptance-tester` writes and runs its own tests of each pull request head in a separate
per-head kagent sandbox. It can only do that if the sandbox has what your project's tests need.

## Requirements

Provide, offline:

- a writable `/data`, a shell and `mktemp`;
- Git with worktree support;
- the repository's test runtimes and dependencies.

Keep secrets, shared writable volumes and external network access out of the sandbox. The
sandbox isolates untrusted code; detached worktrees keep scratch tests apart from the checkout
but share local Git metadata.

If the acceptance tester cannot run a check, it reports that and asks for changes, so a missing tool
shows up as `changes` verdicts on every head.

## A dedicated Harness

To give the acceptance tester its own worker image, set `acceptanceTesterHarness` to an existing Harness in the
installation namespace:

```yaml
acceptanceTesterHarness: platform-acceptance-tester-go
```

It overrides the installation Harness only for Agents of kind `reviewer` with role `acceptance-tester`.
Empty inherits the usual Harness. The name must be a DNS subdomain. A
[`stepModels`](../../configuration/helm-values#a-model-per-step) entry for `reviewer/acceptance-tester`
(or `reviewer`) with `harness: codex` or `kagent` takes precedence over it.

A repository can instead bring its own test tools as a [tooling image](../../configuration/tooling)
for every step. The acceptance tester takes it only when `acceptanceTesterHarness` is empty: a Harness the install
chose for the acceptance tester is used as it is.

## With platform templates

A platform `reviewer` AgentTemplate replaces the prompt in the role file. If the generic template only
reads code, bind `reviewer/acceptance-tester` to a template that carries the verification instructions:

```yaml
controller:
  agentTemplates:
    reviewer: platform-review-v1
    reviewer/acceptance-tester: platform-acceptance-tester-v1
```
