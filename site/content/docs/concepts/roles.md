---
title: "Roles and agents"
weight: 20
---

# Roles and agents

A **role** is a named prompt with a **kind**. The kind decides which tools the agent gets and
which GitHub token stands behind them; the role name decides its status context and review
marker.

| Kind | Stage | Tools | Token behind the route |
| --- | --- | --- | --- |
| `gate` | `gate` | `get_issue`, `ask`, `accept` | gate App, or author without one |
| `author` | `author` | `get_task`, `get_feedback`, `resolve_base`, `decline`, plus the write path | author |
| `router` | `route` | `get_pr`, `set_route` | reviewer |
| `reviewer` | `review` | `get_pr`, `post_review`, and `read_security_source` for a reviewer with `security: true` | reviewer |

The MCP server checks the kind on every call, whatever route the call came in on. See
[MCP tools](../../reference/mcp-tools).

## The starter roles

`kfactory init` writes these five roles into `.kfactory/roles/`, and the starter's stages use
all five. From then on they are the repository's files: edit their prompts, drop a role from the
stages, or [add your own](../../configuration/role-files#adding-a-reviewer).

| Role | Kind | Model | What it does |
| --- | --- | --- | --- |
| `spec-gate` | gate | default | Decides whether one issue is clear enough to build and follows the [issue spec](../../configuration/definition#the-issue-spec), and asks or accepts. |
| `author` | author | default | Implements one accepted issue, round by round, submitting each round as one commit. |
| `acceptance-tester` | reviewer | default | Writes and runs independent tests of one pull request head and reports reproducible evidence. |
| `security` | reviewer | security | Reviews one pull request head for security problems. `security: true`: its inline comments count as security findings and trigger a revision even on a passing review, up to the round limit. It also [verifies dependency fixes](../routing#the-security-patch-check). |
| `router` | router | security | Reads patches and proposes the class for each head within the policy limits. |

## The spec gate

The gate reads the issue, the code and the repository's issue spec. When the issue breaks the spec or
could mean two things, it asks and names the requirement behind each question. Otherwise it posts
the acceptance criteria, which the author, the acceptance tester and you all work from. It decides
again when a person replies or edits the issue. The issue spec is the only text it takes rules from; the issue and its comments are data it judges.

For a sub-issue it judges that part with the parent as context. For a parent it judges the overall
result, not the size of the work.

## The author

The author builds what the acceptance criteria say. Where the issue's text differs, the criteria win,
and implementation ideas in the issue are hints. It never calls GitHub. It works in a checkout at `/data/workspace`, commits with
`git`, and runs a helper served by the MCP server:

```sh
wget -qO /data/submit.sh --header "Authorization: Bearer kagent-credential-injected" \
  "$KFACTORY_GATEWAY/author/submit.sh" && sh /data/submit.sh "<title>" /data/description.md
```

`submit.sh` sends the files changed since the last accepted submission. The server checks each
changed file against the branch head and, if someone else changed it, answers with a conflict
that includes that file's current content so the author can merge and submit again. The server
then makes **one commit** through GitHub's `createCommitOnBranch` API and opens the draft pull
request in round 1.

The write path refuses paths with `..`, absolute paths, `.git/**` and `.github/workflows/**`,
symlinks, submodules and file modes. It also caps the number and total size of files.

When the controller asks for a base conflict resolution, the author uses `resolve_base`
instead of the helper. The server creates a merge commit and checks and reviews run again.

In round 2 or later the author may call `decline(reason)` instead of committing, for example
when it disagrees with a reviewer. That hands the issue to a person: a disagreement between
author and reviewer is a person's call.

## The acceptance tester

The acceptance tester runs after CI in its own per-head sandbox. It checks that the checkout matches the
head, creates a detached scratch worktree, writes and runs its own tests there and, when
feasible, repeats a bug probe at the merge base. It reports commands, inputs, expected and
actual outcomes, and limits. If it cannot verify independently, its prompt requires a
`changes` verdict.

Its execution evidence is agent-reported. It has no write path. Give it an environment with
the project's test tools offline: a [tooling image](../../configuration/tooling) the repository
names for every step, or an [acceptance tester sandbox](../../operations/acceptance-tester-sandbox) the install sets.

## Models

Each role names `model: default` or `model: security`, mapped to the install's ModelConfigs
`kfactory-model` and `kfactory-security-model`. Both point at the same model unless
`securityModel` in the Helm values says otherwise. Either can instead be an existing ModelConfig that the
platform team owns (`existingModelConfig`).

The operator can also give a step its own model, and run it on another kagent harness, with
[`stepModels`](../../configuration/helm-values#a-model-per-step): for example OpenAI models for
the reviewers and an Anthropic model for the author. A step's entry wins over the role's
`model`.

## Inline prompts or platform templates

By default the controller creates each Agent with an **inline template**: the role's prompt,
its ModelConfig and the RemoteMCPServer of its kind. An operator can instead bind kinds to
existing kagent AgentTemplates with `controller.agentTemplates`. See
[Managing many repositories](../../operations/platform#shared-agenttemplates).
