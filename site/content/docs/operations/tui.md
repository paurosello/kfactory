---
title: "Terminal UI"
weight: 20
---

# Terminal UI

`kfactory tui` is a read-only terminal UI for a cluster that runs kfactory. Pick a kubeconfig
context and a repository to see the Agents working on it and the definition the controller
loaded.

```sh
kfactory tui                                     # the current kubeconfig context
kfactory tui --context kind-demo --repo acme/shop
kfactory tui --once                              # print one frame and exit
```

It reads the cluster at start, then every 5 seconds (`--refresh`), and at once on `r`.

## Views

**Agents** counts the repository's Agents by state, then groups them per issue, newest first,
with each issue's pull request and branch. Each row shows the phase, role, Ready condition,
attempt and age. `enter` opens details: last error, Ready message, kind, namespace, time in
phase, round, head, branch, model config, MCP server, AgentTemplate and Harness references,
definition commit, session and task.

```text
Issue #14  PR #17  kfactory/issue-14
    AGENT                                ROLE        PHASE       READY     ATTEMPT AGE
  ● author-shop-14                       author      Idle        Ready     1       15m
  ● spec-gate-shop-14                    spec-gate   Done        Ready     1       11m
  ● acceptance-tester-shop-17-db54524    acceptance… TurnSent    Ready     1       9m
  ● security-shop-17-db54524             security    TurnSent    Ready     1       9m
```

**Configuration** shows where the definition came from, then the six stages with the roles each
runs and how many Agents of that role exist. Left-out stages are dimmed. `enter` on a role
opens its description and prompt. Below: labels, checks and limits, and the route policy.

When a platform AgentTemplate is bound, the prompt shown is the definition's, not the
template's. Inspect the template in the Agent's namespace for the actual prompt.

**Runs** shows retained executions after Agent cleanup. Open it with `3` or run
`kfactory tui --view runs --once`. The latter exits 1 if history is inaccessible.
The other views remain available without the CRD or run permissions.

## Keys

| Key | Does |
| --- | --- |
| `tab`, `1`, `2`, `3` | Switch between Agents, Configuration and Runs |
| `↑`/`↓`, `j`/`k` | Move the cursor; scroll the prompt when a role is open |
| `g`/`G`, `home`/`end` | First or last row |
| `enter` | Open or close details or a role's prompt |
| `esc` | Close details, the prompt, a picker or help |
| `pgup`/`pgdn` | Scroll the main pane |
| `c` | Choose the kubeconfig context |
| `p` | Choose the repository |
| `r` | Read the cluster now |
| `?` | Help |
| `q`, `ctrl+c` | Quit |

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `--kubeconfig` | `KUBECONFIG` or `~/.kube/config` | kubeconfig path; in-cluster config when none is found |
| `--context` | the current context | Context to start on |
| `--repo` | the repository with the most Agents | Repository to start on, `owner/name` |
| `--refresh` | `5s` | Time between reads |
| `--view` | `agents` | `agents`, `configuration` or `runs` |
| `--once` | off | Read once, print one frame as text and exit |
| `--width` | `120` | Width of the `--once` frame |

`--once` exits 0, or 1 on a failed read, an unknown `--context` or an unknown `--repo`. Bad
flag values exit 2. Colours adapt to the terminal and are dropped when `NO_COLOR` is set or
the output is not a terminal.

## What it reads

The TUI lists the resources below across all namespaces. It never writes and never calls
GitHub.

| Read | Used for |
| --- | --- |
| Agents (`api.kagent.dev/v1alpha3`) labelled `app.kubernetes.io/name=kfactory` | The agent list |
| Deployments (`apps/v1`) | A container setting `KFACTORY_REPOS` marks an install of each repository it lists, so a repository with no Agents is still listed |
| ConfigMaps named `kfactory-definition` | The configuration view |
| KFactoryRuns (`kfactory.dev/v1alpha1`) | Retained run summaries |

The account needs `list` permissions. The final rule is optional if you skip run history.

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: kfactory-tui
rules:
- apiGroups: ["api.kagent.dev"]
  resources: ["agents"]
  verbs: ["list"]
- apiGroups: ["apps"]
  resources: ["deployments"]
  verbs: ["list"]
- apiGroups: [""]
  resources: ["configmaps"]
  verbs: ["list"]
- apiGroups: ["kfactory.dev"]
  resources: ["kfactoryruns"]
  verbs: ["list"]
```
