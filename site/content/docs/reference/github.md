---
title: "State on GitHub"
weight: 20
---

# State on GitHub

Everything kfactory knows about an issue's progress is on GitHub or on its Agents. This page
lists what it writes and reads. Label and check names are the definition's; defaults are shown.

## Labels

| Label | Key | On | Set by |
| --- | --- | --- | --- |
| `kfactory` | `trigger` | issue (of a feature, the parent only) | a person; with [`startApproval`](../../configuration/definition#startapproval), a code owner |
| `kfactory:needs-info` | `needsInfo` | issue | the gate (removed by the controller when [someone whose answer counts](../../concepts/how-it-works#the-issue-flow-step-by-step) replies, or the issue is edited) |
| `kfactory:ready` | `ready` | issue | the gate |
| `kfactory:needs-human` | `needsHuman` | issue | the controller, on a hand-off |

Without a `gate` stage, `needsInfo` and `ready` are not used. An issue with `needsHuman` waits
until a person removes it.

## Branch and pull request

- Branch: `kfactory/issue-<n>`.
- Pull request: draft until the decision, body ending with `Closes #<n>`. Each round's description
  replaces the one before. Once a person edits the body, kfactory leaves it alone. It
  recognizes its own text by the marker `<!-- kfactory:description <hash> -->`.
- Of a sub-issue on a [feature branch](../../concepts/how-it-works#feature-branches): the base is
  `kfactory/issue-<parent>`, and the controller closes the issue after the merge.
- Of the feature branch itself: opened by the controller with the parent's title, a list of the sub-issues
  and the marker `<!-- kfactory:feature-head <sha> -->`. Rounds count from the commits after that one.
- Every commit the server makes carries the trailer `Kfactory-Round: <n>`.

## Commit statuses

On the pull request head, except `kfactory/definition`:

| Context | Set by | Description |
| --- | --- | --- |
| `kfactory/route` | the router through `set_route`, or the controller without a route stage | `class=<low\|security-patch\|normal\|sensitive>` |
| `kfactory/<role>` (default `kfactory/acceptance-tester`, `kfactory/security`) | each reviewer through `post_review` | `pass` (success) or `changes` (failure) |
| `kfactory/decision` | the controller (merger App) | `ready: <class>, <human\|automatic\|automatic (shadow)>`, or the first thing missing. After a refused merge or review request, [what failed](../../concepts/merging#kfactorydecision) |
| `kfactory/definition` | the controller, on the default branch head | `valid: repository`, or the error (failure), also when `.kfactory/factory.yaml` is missing |
| `checks.required` (default `ci`, `security-scan`) | your CI | |

A push makes a new head with no statuses; nothing carries over.

For each required name, the controller reads every page of check runs and statuses, takes the
newest status per context, and combines every run and status sharing the name. Failure
beats pending, which beats success, which beats skipped. A `neutral` check run counts as success.
A skipped one never ran and does not pass: the issue goes to a person. For factory contexts it checks that the creator is the
installed App's bot; a check run cannot supply a factory status. A passing reviewer status also
needs exactly one matching review on the head by the reviewer bot.

## Comments

| Comment | Where | By |
| --- | --- | --- |
| Questions from the gate | issue | gate App, or the author App without one |
| **Acceptance criteria** | issue | gate App, or the author App without one; the controller, as the author App, without a gate stage |
| **kfactory author: no change in round N** and the reason | pull request | author App, on `decline` |
| **kfactory: with a person** and the reason | pull request, or the issue when there is none | author App, once per hand-off |
| **kfactory: built from its sub-issues** | parent issue | author App, once, before the feature branch is made |
| **kfactory: a sub-issue is with a person** and what waits for it | parent issue | author App, once per hand-off |
| **kfactory proof bundle** | pull request | author App |

Reviews start with `**kfactory <role> review: pass|changes**`, written by the server as the
reviewer App. Only comments by the configured bots with the right heading count.
