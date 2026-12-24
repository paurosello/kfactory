---
title: "Agents"
weight: 40
---

# Agents

The controller creates kagent Agents (`api.kagent.dev/v1alpha3`) in the installation namespace
and keeps each issue's state on them.

## Names

| Kind | Name |
| --- | --- |
| `gate`, `author` | `<role>-<repo>-<issue>` |
| `router`, `reviewer` | `<role>-<repo>-<pr>-<head[:7]>` |

`<repo>` is the repository name without the owner. Names are cut to 63 characters by shortening
that part; a repository name that had to be shortened or changed (uppercase, `_`, `.`) gets a
short hash of `owner/name`.

## Workspace

| Kind | Checkout |
| --- | --- |
| `gate` | Default branch head when the Agent is made, depth 1 |
| `author` | Round 1: default branch head, depth 1. A new session in round 2 or later: the head of `kfactory/issue-<n>`, depth 1 |
| `gate`, `author` of a sub-issue | As above, with the head of the [feature branch](../../concepts/how-it-works#feature-branches) instead of the default branch's, once it exists |
| `router` | None |
| `reviewer` | The pull request head, deep enough for the merge base |

## Labels

| Label | Value |
| --- | --- |
| `app.kubernetes.io/name` | `kfactory` |
| `kfactory.dev/role` | The role name |
| `kfactory.dev/kind` | `gate`, `author`, `router` or `reviewer`. Without it the controller ignores the Agent and the server denies every tool. |
| `kfactory.dev/repo-key` | The repository key: the first 12 hex digits of the SHA-256 of `owner/name` |
| `kfactory.dev/issue` | Issue number |
| `kfactory.dev/pr-number` | Pull request number, when there is one |
| `kfactory.dev/head` | 40-hex head SHA (router and reviewer) |
| `kfactory.dev/session-id` | The current session; the MCP server serves only this session |

## Annotations

| Annotation | Meaning |
| --- | --- |
| `kfactory.dev/issue-ref` | `owner/name#n` |
| `kfactory.dev/pull-request` | `owner/name#n` |
| `kfactory.dev/branch` | The issue branch |
| `kfactory.dev/merge-base` | Reviewers: the merge base |
| `kfactory.dev/phase` | See [phases](#phases) |
| `kfactory.dev/phase-since` | When the phase began |
| `kfactory.dev/attempt` | Current attempt (session) number |
| `kfactory.dev/task-id` | The current kagent task |
| `kfactory.dev/retry-after` | When a retry may start |
| `kfactory.dev/last-error` | The last error; `waiting: ...` while a step is tried again without a new attempt, after a refused send or a [temporary error](../../operations/controller#outages) |
| `kfactory.dev/round` | Author: the round of its current or last turn |
| `kfactory.dev/turn-for` | Gate and author: what the current turn answers (`issue`, a comment id, `edit-<hash>` for an edited issue, `round-<n>`, or `resolve-<n>-<head>-<base>` for a conflict round) |
| `kfactory.dev/turn-queued` | When that turn was recorded |
| `kfactory.dev/issue-hash` | Gate: a hash of the issue's title and body as they were for that turn. A different one while the issue waits for a reply starts a new turn. |
| `kfactory.dev/base` | Every Agent of a sub-issue: the feature branch its pull request goes into, `kfactory/issue-<parent>` |
| `kfactory.dev/feature` | `true` on every Agent of a parent built from its sub-issues |
| `kfactory.dev/definition` | The default branch SHA of the definition the Agent was made from |

## Phases

`Pending` → `Ready` → `SessionOpen` → `TurnSent`, then:

- `Idle` for gate and author, waiting for their next turn;
- `Done` for router and reviewer;
- or `Failed`, when attempts are used up or the Agent was not Ready in time. A Failed Agent
  hands the issue to a person, who can delete it to
  [retry the step](../../operations/troubleshooting#common-problems).

The controller never sends a turn to a session in `TurnSent`. Per-head Agents of a head the
pull request moved away from are deleted. When the pull request is merged or closed, or the
issue is closed, every Agent of the issue is deleted, sessions first.
