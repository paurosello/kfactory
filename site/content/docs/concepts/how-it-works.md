---
title: "How it works"
weight: 10
---

# How it works

kfactory has two moving parts in the cluster, the **controller** and the **MCP server**, and
uses GitHub and kagent Agents to decide what to do next. The controller also publishes
a read-only summary per execution as a KFactoryRun. The optional dashboard and TUI can
show retained runs after Agent cleanup. There is no separate database.

```mermaid
flowchart TD
  GH[GitHub: issue, pull request, .kfactory/ on the default branch]
  subgraph Cluster
    C[Controller] -->|creates Agents, sends turns| K[kagent]
    K --> S[Sandboxes]
    S -->|MCP, JWT| G[agentgateway]
    G -->|+ token header| M[MCP server]
    C -->|publishes| CM[(ConfigMap kfactory-definition)]
    CM --> M
  end
  GH <-->|reads, statuses, merge| C
  M -->|comments, commits, reviews| GH
  linkStyle 7 stroke:#f59e42,stroke-width:1.5px,stroke-dasharray:6 4
```

## The controller

On every pass (every `controller.pollSeconds`, or when a [webhook](../../operations/controller#webhook-mode)
delivery arrives) the controller:

1. Loads the [definition](../../configuration/definition) from `.kfactory/` at the head of the
   default branch and publishes it to the ConfigMap `kfactory-definition`, one key per watched
   repository.
2. Lists the open issues carrying the trigger label.
3. For each issue, reads the issue, its pull request, the statuses of the pull request head and
   its own Agents, and takes **at most one step**.

The step is decided by one pure function of that view, so a restarted controller picks up
exactly where the last one stopped.

## The stages

Each issue moves through the definition's stages, in this fixed order:

| Stage | Required | What happens |
| --- | --- | --- |
| `gate` | no | A gate agent reads the issue. It either asks questions (`kfactory:needs-info`) or posts the acceptance criteria (`kfactory:ready`). |
| `author` | yes | An author agent implements the criteria and submits one commit per round to `kfactory/issue-<n>`, opening a draft pull request in round 1. |
| `route` | no | The default router reads the patches, classifies the change and decides whether to request a preview. Without it, the controller sets the route from the policy alone. |
| `checks` | yes | The controller waits for the required checks. |
| `review` | no | 0 to 6 reviewer agents run together on the pull request head; each posts a verdict. When the route asks for a preview, it deploys once the security reviewers passed. |
| `decide` | yes | The controller takes the merge decision, posts the proof bundle and hands over to a person or merges. |

## The issue flow, step by step

1. **Gate.** With a `gate` stage, the issue labelled with the trigger and not yet `ready` gets a
   gate turn, once per issue and once per newer comment by a person.
2. **Author, round 1.** Once `ready` (or right away without a gate) the author gets its first
   turn.
3. **Route.** A new pull request head without `kfactory/route` gets a router Agent, or the
   controller sets the route from the policy.
4. **Checks.** The controller waits for `checks.required`. A failed check requests another
   author round. A required check that never appears by `limits.checksTimeoutSeconds` hands
   the issue to a person. So does a skipped one, once the other required checks have their
   results and none failed.
5. **Review.** With checks green, one Agent per reviewer starts on that head.
6. **Preview.** If the route asks for a preview, the controller adds the `preview` label once
   every security reviewer passed the head, and waits for `checks.preview` before deciding.
   Agent code never reaches the preview cluster before its security review: a new head loses
   the label until its own security review passed.
7. **Another round.** Any `changes` verdict, or a preview that still fails at the deadline,
   starts the next author round, until `limits.rounds`. In round 2 or later the author may
   **decline** instead of committing.
8. **Decide.** Every reviewer at `pass`, the limit reached, or a decline: the controller runs
   the [merge decision](../merging), writes the proof bundle, takes the pull request out of
   draft and publishes `kfactory/decision`. Then it either requests a review from the person who
   applied the label or, on the automatic route, merges.
9. **Cleanup.** When the pull request is merged or closed, or the issue is closed, every Agent
   of the issue is deleted, sessions first.

A push creates a new head with no statuses: nothing carries over, and the head is routed,
checked and reviewed again.

## Rounds and hand-offs

A **round** is one author turn and the commit it produces. Every commit the server makes
carries the trailer `Kfactory-Round: <n>`. The issue goes to a person, with the
`needsHuman` label and a **kfactory: with a person** comment, when:

| Reason | What resumes the work |
| --- | --- |
| Round limit reached | A new commit and removing the `needsHuman` label: the new head is checked and reviewed, with no further author round. |
| The author declined a round | The new head comes back to a person. |
| An Agent failed (attempts used up, or not Ready in time) | Nothing automatic. A person takes over or closes the issue. |
| A required check never appeared before the checks timeout | Fix CI triggers or context names, push, and remove the label. |
| A required check was skipped | Make its job unconditional or require another check, push, and remove the label. |

## Agents and sessions

| Kind | Agent name | Lifetime |
| --- | --- | --- |
| `gate` | `<role>-<repo>-<issue>` | One per issue; each turn on the same session |
| `author` | `<role>-<repo>-<issue>` | One per issue, recreated for the next revision after resolving a base conflict |
| `router` | `<role>-<repo>-<pr>-<sha7>` | One per pull request head |
| `reviewer` | `<role>-<repo>-<pr>-<sha7>` | One per pull request head and reviewer role |

Names are cut to 63 characters by shortening the repository part. A turn that does not finish
within `controller.turnTimeoutSeconds` is retried on a new session, up to
`controller.maxAttempts`. See [Agents](../../reference/agents) for labels, annotations and phases.

## Definition changes while issues are in flight

Labels, checks, limits and stages follow the current definition on every pass. An Agent keeps
the prompt or template reference it was created with. Per-head Agents of a reviewer role that
is no longer in the definition are deleted and their reviews stop counting. A head with a final
`kfactory/decision` is finished: a new definition judges only the next head.
