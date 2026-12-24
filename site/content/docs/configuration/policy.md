---
title: "Route policy"
weight: 35
---

# Route policy

The route policy classifies each pull request head. It lives in
`.kfactory/policy.yaml`, which `kfactory init` writes with the starter definition and the
repository owns from then on. The file is optional and every key in it is optional: a key left
out takes the default shown below. See [Routing and classes](../../concepts/routing) for what
the classes mean.

Use path lists only when every change there needs the `sensitive` class. For example, set
`sensitive_paths: ["payments/**"]` when even comments there need a person. That holds while the
install does not list `sensitive` in `merge.autoClasses`.
The starter's router recognizes dependency changes without a manifest list.

## Keys and defaults

```yaml
protected_paths: []
sensitive_paths: []
dependency_manifests: []

# What may take the low class.
low:
  max_files: 5
  max_lines: 80                # additions plus deletions
  paths: ["docs/**", "**/*.md", "tests/**"]
  bugfix_needs_test: true      # require evidence for bug fixes
  test_paths: ["tests/**"]     # where the tests live
```

| Key | Effect |
| --- | --- |
| `protected_paths` | Any change here makes the class `sensitive`, as for `sensitive_paths`. `.kfactory/**` is always added, and only a person merges a change there into the default branch. These are also the paths the author is told are protected. |
| `sensitive_paths` | Any change here makes the class `sensitive`. A person merges it unless the operator lists `sensitive` in [`merge.autoClasses`](../../concepts/merging#the-automatic-route). |
| `dependency_manifests` | One of these modified alone makes a `security-patch` candidate; with anything else, `sensitive`. A `go.mod` and the `go.sum` next to it, both listed and both modified, count as one. The [security patch check](../../concepts/routing#the-security-patch-check) works across ecosystems without this list. |
| `low.max_files` | Most files a `low` diff may touch. |
| `low.max_lines` | Most lines (additions plus deletions) a `low` diff may change. |
| `low.paths` | Without a router, matching every path qualifies a small diff for `low`. |
| `low.bugfix_needs_test` | The router looks for a relevant regression test before assigning a bug fix to `low`. Without a router, require a test path outside `low.paths` when true. |
| `low.test_paths` | Test globs for rules-only routing. |

Whatever the `low` keys say, a diff that adds a line silencing a linter or scanner finding
(`nosec`, `nolint`, `eslint-disable` and the like) is never `low`. See
[how a diff is classified](../../concepts/routing#how-a-diff-is-classified).

> [!WARNING]
> **A list you give replaces the default list.** Preserve any mandatory review rules.

## Globs

- Anchored at the repository root and case-sensitive.
- `*` and `?` stay inside one path segment; `[...]` is a character class.
- A segment that is exactly `**` matches any number of whole segments: `dir/**` is everything
  below `dir` (not `dir` itself), and `**/*.md` is any Markdown file at any depth, including the
  root.
- `kfactory validate` refuses a pattern that cannot work, such as the range `[z-a]`. The controller
  treats it as an invalid definition.
- A bare name such as `Dockerfile` matches at the root only.

## Try it

```sh
kfactory plan --files app/auth/login.py
kfactory plan --diff main...HEAD
```

`plan` prints the floor class and the reasons.
