---
title: "Introduction"
weight: 1
---

# kfactory

kfactory is a proof-of-concept software factory that runs on
[kagent](https://github.com/kagent-dev/kagent) OSS. A person labels a GitHub issue; agents
clarify it, implement it as a draft pull request, respond to CI failures and review the
change. The result is a pull request with a **proof bundle** that a person can merge, or that
the factory merges by itself for the change classes an operator switches on.

![Review sends PR #57 back to the author once. The revised PR passes CI and review. Policy allows auto-merge for this low-risk change, so kfactory merges the PR and issue #42 closes.](../images/kfactory.gif)

> [!WARNING]
> **kfactory is experimental.** Start with a disposable repository on a dedicated cluster.
> A person merges every pull request by default. See [Project status](status) for what has and
> has not run on a real cluster.

[Copy an AI prompt](getting-started/prompts) to onboard a repo, install kfactory, register a repo or upgrade.

## How it works

[Explore the inside of the factory](../#map) to trace an issue through review, try the merge rules and inspect how agents reach GitHub.

{{< issue-flow >}}

Each labelled issue moves through a fixed sequence of **stages**: `gate`, `author`,
`route`, `checks`, `review` and `decide`. Each stage that does work is carried out by a
kagent Agent playing a **role**. The controller keeps no database: on every pass it reads the
issue, its pull request, the commit statuses and its own Agents, and takes at most one step
per issue.

An issue can be written by hand or with [kfactory Studio](studio), a plugin for your coding assistant
that turns an idea into clear issues before the factory sees them. For work that is too big for one
issue, [feature branches](studio/plan-a-feature) (off by default) build a parent's sub-issues in order
and end in one pull request.

If CI fails or a reviewer asks for changes, the author gets another **round** (three by
default). When the round limit is reached, or the author declines to change anything, the
issue goes to a person with the `kfactory:needs-human` label and a comment saying why.

## What is in the box

| Part | What it does |
| --- | --- |
| `kfactory controller` | The reconciler. Reads the definition, creates Agents, sets commit statuses, writes the proof bundle and runs the merge step. |
| `kfactory mcp-server` | The agents' tools and the author's write path. Verifies each session's identity and holds it to one issue. |
| kfactory Studio | A Claude Code and Codex plugin on your computer that writes the issues with you. Optional. |
| `kfactory` CLI | `validate`, `init`, `doctor`, `plan`, `explain`, `onboard`, `blueprint`, `config resolve`, `llm` and a read-only terminal UI. |
| Helm chart `kfactory` | Installs one factory for one or more repositories into one namespace. |
| Helm chart `kfactory-platform` | Registers many repositories as Argo CD Applications. |

All of it ships as one Go binary in one image.

## Where to go next

{{% columns %}}
- ### Get started
  - [Install the CLI locally](getting-started/install-cli)
  - [Onboard a repository with your AI or the CLI](getting-started/onboard)
  - [Install on Kubernetes](getting-started/install)
  - [Run your first issue](getting-started/first-issue)

- ### Draw a blueprint
  - [Install the Studio](studio/install)
  - [Your first blueprint](studio/first-blueprint)
  - [Plan a feature](studio/plan-a-feature)

- ### Configure
  - [The repository definition](configuration/definition)
  - [Extending the factory: a docs reviewer](configuration/extending)
  - [Route policy](configuration/policy)
  - [Tooling images](configuration/tooling)
  - [Helm values](configuration/helm-values)

- ### Operate
  - [Controller and webhook](operations/controller)
  - [Web dashboard](operations/dashboard)
  - [Terminal UI](operations/tui)
  - [Security](security)
{{% /columns %}}
