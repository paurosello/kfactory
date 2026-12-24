---
title: "Plan a feature"
weight: 30
---

# Plan a feature

An idea that is too big for one coding session becomes a parent issue with sub-issues. With
**feature branches** switched on, the factory builds the sub-issues in the right order, merges each
into one branch, and opens a single pull request to your default branch at the end.

> [!WARNING]
> Feature branches are experimental and off by default. Start with a disposable repository.

## Switch it on

Two switches are needed, one for the operator and one for the repository:

1. The operator allows it for the installation:

   ```yaml
   # Helm values
   features:
     enabled: true
   ```

2. The repository asks for it in `.kfactory/factory.yaml` on the default branch:

   ```yaml
   features:
     parallel: 1      # sub-issues in progress at once, 1 to 5
   ```

Without both, the factory builds a labelled parent as one ordinary issue and leaves its sub-issues
alone.

Keep `parallel` at 1 to begin with. Every merge puts the other sub-issues behind the branch, and
catching up repeats their checks and reviews.

Then make sure that **CI runs on the feature branch**. A workflow with
`pull_request: branches: [main]` does not run on a pull request that targets another branch, so its
required checks never report, unless a push to `kfactory/issue-<n>` runs them too, and every
sub-issue ends up with a person. `kfactory validate --hints`
warns about it. Branch rules that match every branch may also refuse the merges.

## Draw it

Ask for a blueprint as you do [for a small change](../first-blueprint). The assistant splits the work so
that each part can be tested before the later ones exist, says what it provides and what it relies
on, and fits in one coding session. `kfactory blueprint show FILE` lists the parts and what each waits for.

In the blueprint file, a feature has a parent and each part names what it waits for:

```yaml
version: 1
repository: example-org/shop
feature:
  title: Let customers export their orders
  body: |
    ...
issues:
  - id: store
    title: Store export jobs
    body: |
      ...
  - id: csv
    title: Build the CSV file for an export
    waitsFor: [store]
    body: |
      ...
```

Sending creates the parent and the sub-issues, links them, sets the dependencies ("blocked by" on
GitHub), and puts the trigger label on the parent only. You can also create the same thing by hand on
GitHub.

## What the factory does

1. A person labels the parent, or the Studio does it for them when they send. The open sub-issues
   need no label of their own.
2. The gate checks the parent and all sub-issues straight away, so its questions come at the start.
3. The controller creates the feature branch, `kfactory/issue-<parent>`, from the default branch.
4. A sub-issue starts when it and the parent are `kfactory:ready` and everything it waits for has
   merged. Its pull request targets the feature branch.
5. The sub-issue goes through the usual route, checks and reviews, **merges into the feature branch by
   itself**, and is closed.
6. When every sub-issue is done, the controller opens the final pull request to the default branch.
   It is routed, checked and reviewed again on the whole diff, against the parent's acceptance
   criteria. If a reviewer asks for changes, the author works on the feature branch, within the
   usual round limit.

To pause everything, remove the trigger label from the parent.

To follow it, open **Runs** in the [web dashboard](../../operations/dashboard): the sub-issues are
listed under their parent, each with what it waits for.

## What merges by itself, and what does not

| Pull request | Who merges |
| --- | --- |
| A sub-issue, into the feature branch | The factory, whatever the class, `sensitive` included |
| The final one, into the default branch | A person, unless its class is in the operator's [`merge.autoClasses`](../../concepts/merging#the-automatic-route) and it does not change `.kfactory/` |

A sub-issue merges only when the required checks are green, every reviewer passed, one of them is a
security reviewer, no security finding is open and its branch is up to date with the feature branch.

**The class of the final pull request is never lower than the highest class among its sub-issues.** The router
reads the whole diff again and may raise the class, but not lower it. A feature with one `sensitive`
sub-issue is `sensitive` as a whole, and goes to a person unless the operator lists `sensitive`. Most features are at
least `normal`: `low` means at most 5 files and 80 lines unless your
[`policy.yaml`](../../configuration/policy) says otherwise.

## When something does not go to plan

| Case | What happens |
| --- | --- |
| A sub-issue goes to a person | Only what waits for it stops. The parent gets one comment naming it. |
| You merge a sub-issue's pull request yourself | It counts as done. |
| You close a sub-issue as not planned | It leaves the plan. If others wait for it, a person decides. |
| You add a sub-issue later | It joins, until the final pull request is open. |
| Two sub-issues conflict | The author resolves it in its next round, against the feature branch. |
| The default branch moves | It is brought in once the final pull request is open, before its review. |

**Not supported:** sub-issues that wait for each other in a circle, a sub-issue that has sub-issues
of its own, and issues from another repository. The parent then goes to a person with the reason.
