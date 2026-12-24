---
title: "Public repositories"
weight: 55
---

# Public repositories

On a public repository anyone can open issues and pull requests. This setup lets them, while your code
owners decide what the factory works on and what reaches the default branch.

## Name the code owners

GitHub uses `CODEOWNERS` for pull requests only. kfactory also reads it to decide who may start the factory.
Name users, because kfactory does not count teams:

```
# .github/CODEOWNERS
*  @olga
```

Every user in the file can start the factory, whichever path they own.

## Let code owners start the factory

In `.kfactory/factory.yaml`:

```yaml
startApproval: codeowners
```

And in `.kfactory/policy.yaml`, so that a person reviews every change to the list:

```yaml
protected_paths: [".github/**", "CODEOWNERS", "docs/CODEOWNERS"]
```

Then:

1. Anyone opens an issue. Nothing runs.
2. A code owner reads it and applies the `kfactory` label. The factory starts.
3. If anyone else edits the issue afterwards, it pauses. A code owner reads it again, removes the label and
   applies it again.

A label that came with an issue template does not count, unless a code owner opened the issue. A turn that is
already running when someone edits the issue ends first, and may have read the new text.

The author of the issue can answer the gate's questions. The agents read every comment on the issue, so check the
acceptance criteria when strangers have commented.

## Protect the default branch

Require a pull request with an approving review, a code owner review, and the status checks in
`checks.required`. Without that rule, `CODEOWNERS` only suggests reviewers.

- Code owners cannot approve their own pull requests. If you are the only one, allow yourself to bypass
  the rule.
- The rule also holds for the factory's Apps, and an App cannot be a code owner. With an owner for `*`, a code
  owner approves every pull request, and [automatic merges](../../concepts/merging#the-automatic-route) are refused. To
  keep them, give owners only to the paths a person must review.

## Pull requests from strangers

The factory works only on its own `kfactory/issue-<n>` branches in the repository. It does not review or merge
pull requests from forks. GitHub Actions does run on them:

- Require approval for workflow runs from all external contributors, in the repository's Actions settings.
- Do not attach a self-hosted runner. A pull request can run its own code on it.
- Do not check out a pull request's code in a `pull_request_target` workflow, which has your secrets.
