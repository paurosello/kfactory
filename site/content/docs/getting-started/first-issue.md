---
title: "Your first issue"
weight: 30
---

# Run your first issue

Use a disposable repository whose CI reports checks named `ci` and `security-scan` (the
defaults), with kfactory [installed](../install) and `kfactory/definition` green.

## 1. Open an issue with a small, verifiable request

> Create `docs/greeting.md` containing only `Hello, world!` followed by a newline.
> Leave all other files unchanged.

Before labelling it, you can preview how the change will be routed:

```sh
kfactory plan --files docs/greeting.md
```

The plan shows only the policy floor: a single Markdown file matches `low.paths`, so the floor
is `low`. The router makes the final call from the patches on the pull request.

## 2. Apply the `kfactory` label

The spec gate reads the issue. If it is unclear, the gate asks questions in a comment and
adds `kfactory:needs-info`; answer on the issue, or edit it, and the gate looks again. It waits until your
newest comment is a minute old (`limits.replyWaitSeconds`), so you can answer in several
comments. When the request is clear, the gate posts an **Acceptance criteria** comment and adds `kfactory:ready`.

## 3. Follow the draft pull request

The author agent works on the branch `kfactory/issue-<number>` and opens a draft pull request
whose body ends with `Closes #<number>`. Watch the agents live:

```sh
kfactory web            # open http://127.0.0.1:8080/
kfactory plan --issue <number>
```

For direct session links, supply your kagent UI base URL to
[`kfactory web --kagent-url`](../../reference/cli#web). If the conversation belongs to the
controller and kagent shows `Session not found`, try the Agent link instead.
Select **Runs** in the dashboard, or run `kubectl -n kfactory get kfactoryruns -o wide`, to see
status after Agent cleanup.
Both read Kubernetes only. The controller records new runs when
[run tracking](../../configuration/helm-values#run-history) is enabled.

Then:

- The router reads the patches and proposes a class. The server applies policy and records `kfactory/route` (for example, `class=low`).
- CI runs. A failure sends the author into the next round with the failed check's output.
- The acceptance tester writes and runs its own tests in a separate sandbox; the security reviewer reads
  the diff. Each posts a review and the status `kfactory/<role>`.
- If a reviewer asks for changes, the author gets another round, up to three by default.

## 4. Review the result

When every reviewer passes, the controller:

- posts the **proof bundle** comment on the pull request,
- takes the pull request out of draft,
- sets `kfactory/decision` (for example `ready: low, automatic (shadow)`),
- requests a review from the person who applied the `kfactory` label.

Inspect the diff, the proof bundle and the required checks on the latest commit, then merge.
`automatic (shadow)` means the factory *would* have merged this class if the operator had
switched it on. See [Merge decision](../../concepts/merging).

## When it goes to a person

The issue gets `kfactory:needs-human`, and a comment starting **kfactory: with a person** appears on the
pull request, or on the issue when there is none yet, when:

- the round limit is reached,
- the author declines to change anything in round 2 or later,
- an Agent fails (its attempts are used up),
- a required check never appeared before the checks timeout,
- a required check was skipped.

The comment says what resumes the work. See [Troubleshooting](../../operations/troubleshooting).
