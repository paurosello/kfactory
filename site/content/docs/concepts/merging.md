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
the `review` stage answered `pass`.

The route is **automatic** only when *all* of these hold:

- the class is `low` or `security-patch`;
- the head is ready;
- the definition has at least one reviewer with `security: true`, and no security finding was
  left;
- the branch is not behind its base;
- the round limit was not exceeded;
- for `security-patch`, the [security patch check](../routing#the-security-patch-check) holds;
- the class is listed in the install's `merge.autoClasses`.

If everything but the last holds, the route is **automatic (shadow)**: a person merges, and the
decision records that the factory would have merged. Shadow mode lets you compare before trusting it.

## The automatic route

Off by default: `merge.autoClasses: []`. To switch a class on, list it and upgrade:

```sh
helm upgrade kfactory chart/kfactory -n kfactory -f ../my-values.yaml \
  --set 'merge.autoClasses={security-patch}'
# later, both:  --set 'merge.autoClasses={security-patch,low}'
```

The chart refuses any other class. A repository cannot switch the automatic route on: it lives
in the install only.

On the automatic route the merger App approves the pull request and merges it, passing the
head SHA so GitHub refuses if the head moved. A refusal is never retried. If the branch is
behind, the controller updates it from the base. Clean updates cost no round. Conflicts use
the next author round. The author can resolve overlapping text edits or decline for a person
to take over. Each new head starts again at the route step. Branch protection still applies to the factory's merge.

> [!NOTE]
> Use distinct job names for required checks. A failed or pending result still blocks the decision
> when another run of the same name succeeds. A skipped check never counts as passed. Reserve factory contexts for the Apps that write
> them: the controller checks the creator of every factory status against the App bot logins.

## `kfactory/decision`

The status description is `ready: <class>, <human|automatic|automatic (shadow)>`, or
the first thing missing. While the controller is still finishing, the description carries a
temporary prefix, `[review #<PR>]`, `[handoff #<PR>]` or `[merge #<PR>]`, cleared when done.
A final `kfactory/decision` ends work on that head.

On a hand-off or review request, the controller asks the person who applied the trigger label
for a review, unless they already have a pending request or reviewed this head.

## The proof bundle

The proof bundle is a comment on the pull request, written by the author App:

| Section | Content |
| --- | --- |
| Header | The issue, the head SHA, and the definition it was judged by (a commit or `default`) |
| What was done, per round | Each commit title and short SHA, grouped by its `Kfactory-Round` trailer |
| Verdicts | Each reviewer's verdict, the head it reviewed and a link to the review |
| Statuses on this head | Every commit status context, its state and description |
| Route | Class, preview and the route status, plus the preview URL if `checks.previewUrl` is set |
| Merge decision | Route, ready, and the reasons |
| The author declined round N | Only after a decline: the author's reason, quoted |

Only comments by the author App's bot that start with the bundle's own heading are counted, so a
person cannot forge one.
