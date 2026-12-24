---
title: "Merge decision and proof bundle"
weight: 40
---

# Merge decision and proof bundle

When every reviewer has passed (or the round limit was reached, or the author declined), the
controller decides who merges, writes the **proof bundle**, and publishes the commit status
`kfactory/decision`.

## The decision

The decision has a **route** (`human`, `automatic` or `automatic (shadow)`), a **ready** flag
and a list of reasons.

**Ready** means every required context is `success` on the current head and every reviewer of
the `review` stage answered `pass`. A head that goes to a person, for example after a decline or at the
round limit, is never ready.

The route is **automatic** only when *all* of these hold:

- the head is ready;
- the definition has at least one reviewer with `security: true`, and no security finding was
  left;
- the branch is not behind its base;
- the round limit was not exceeded;
- for `security-patch`, the [security patch check](../routing#the-security-patch-check) holds;
- it does not change `.kfactory/`;
- GitHub showed the whole change: all its files (it lists at most 3000) and
  [complete patches](../routing#how-a-diff-is-classified), at most 64 KiB together;
- the class is listed in the install's `merge.autoClasses`.

If everything but the last holds, the route is **automatic (shadow)**: a person merges, and the
decision records that the factory would have merged. Shadow mode lets you compare before trusting it.

## The automatic route

Off by default: `merge.autoClasses: []`. To switch a class on, list it and upgrade:

```sh
helm upgrade kfactory chart/kfactory -n kfactory -f ../my-values.yaml \
  --set 'merge.autoClasses={security-patch}'
# every class:  --set 'merge.autoClasses={low,security-patch,normal,sensitive}'
```

For an install from a release, add the same `--set` to the
[release upgrade command](../../operations/upgrade#upgrade). To keep the setting on later upgrades, put it in
your values file.

Any [class](../routing#classes) can be listed, each on its own: listing one does not switch on the
others. A person still merges every change to `.kfactory/`, and every change with incomplete patches, into
the default branch, whatever is listed. A repository cannot
switch the automatic route on: it lives in the install only.

> [!WARNING]
> Listing `normal` or `sensitive` lets the factory merge features, and changes to permissions, secrets or
> dependencies, into the default branch with no person looking at them. `protected_paths` and
> `sensitive_paths` only make a change `sensitive`, so with `sensitive` listed they no longer bring in a
> person.

On the automatic route the merger App approves the pull request and merges it, passing the
head SHA so GitHub refuses if the head moved. The merge is a squash, titled with the pull
request's title and number. A refusal is never retried. If the branch is
behind, the controller updates it from the base. Clean updates cost no round. Conflicts use
the next author round. The author can resolve overlapping text edits or decline for a person
to take over. Each new head starts again at the route step. Branch protection still applies to the factory's merge.

> [!NOTE]
> Use distinct job names for required checks. A failed or pending result still blocks the decision
> when another run of the same name succeeds. A skipped check never counts as passed. Reserve factory contexts for the Apps that write
> them: the controller checks the creator of every factory status against the App bot logins.

## Feature branches

They are off by default ([planning a feature](../../studio/plan-a-feature)).

### Sub-issues

The pull request of a sub-issue goes into a [feature branch](../how-it-works#feature-branches), not the
default branch. There the factory merges **every class** without a person, whatever `merge.autoClasses`
says. The other conditions stay: every required check and reviewer passed, there is at least one
security reviewer and no security finding, the round limit holds and the branch is up to date. If one
does not hold, a person decides. The security patch check is left to the feature's own pull request. So is a change to
`.kfactory/`: it merges into the feature branch, and a person merges the feature.

### A changed base branch

The factory never merges a pull request whose base branch was changed, by you or by GitHub. It goes to a
person, and so does every later commit or pull request from the same branch: its checks and reviews may have
looked at the difference to the other branch only. This holds for every issue, with or without sub-issues.

### The feature's own pull request

A person merges it if a sub-issue is still open, if you opened it by hand, or if the marker the factory left
in its text is gone.

It takes the decision above, with two differences:

- Its class is never lower than the highest class merged into it, also when a sub-issue was
  unlinked or reopened since. A merged pull request without a readable `kfactory/route` counts as
  `normal`. The proof bundle says when the class was raised.
- When it conflicts with the default branch, the author gets a conflict round even if a person will merge.

## `kfactory/decision`

The status description is `ready: <class>, <human|automatic|automatic (shadow)>`, or
the first thing missing. When GitHub refuses the automatic merge, or it was interrupted, the description
says so and that a person merges. When GitHub rejects the review request, it starts with
`review request rejected (422)`. While the controller is still finishing, the description carries a
temporary prefix, `[review #<PR>]`, `[handoff #<PR>]` or `[merge #<PR>]`, cleared when done.
A final `kfactory/decision` ends work on that head.

On a hand-off or review request, the controller asks the person who applied the trigger label
for a review, unless they already have a pending request or reviewed this head.

## The proof bundle

The proof bundle is a comment on the pull request, written by the author App:

| Section | Content |
| --- | --- |
| Header | The issue, the head SHA, and the definition it was judged by (`.kfactory/` at a commit) |
| What was done, per round | Each commit title and short SHA, grouped by its `Kfactory-Round` trailer |
| Verdicts | Each reviewer's verdict, the head it reviewed and a link to the review |
| Statuses on this head | Every commit status context, its state and description |
| Route | Class and the route status |
| Merge decision | Route, ready, and the reasons |
| The author declined round N | Only after a decline: the author's reason, quoted |

Only comments by the author App's bot that start with the bundle's hidden marker for that head are counted, so a
person cannot forge one.
