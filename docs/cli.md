---
title: "CLI"
weight: 10
---

# CLI reference

One binary, `kfactory`, holds the cluster workloads and the tools for repository owners.
Put flags before positional arguments. Where a command takes `[root]`, it is the repository
root and defaults to the current directory. Local commands read the checkout as it is,
uncommitted changes included; the controller reads the default branch on GitHub.

| Command | Purpose |
| --- | --- |
| [`validate`](#validate) | Check `.kfactory/` against the factory's rules |
| [`init`](#init) | Write the starter definition into a repository |
| [`config resolve`](#config-resolve) | Print the resolved definition |
| [`doctor`](#doctor) | Inspect repository and installation readiness |
| [`plan`](#plan) | Simulate routing for files, a diff or an issue's pull request |
| [`explain`](#explain) | Estimate the current stage of an issue |
| [`onboard`](#onboard) | Preview repository setup and optionally create labels |
| [`web`](#web) | Watch live Agent activity in a read-only browser dashboard |
| [`tui`](#tui) | Read-only terminal UI for a cluster |
| [`controller`](#controller-and-mcp-server) | Run the reconciler |
| [`mcp-server`](#controller-and-mcp-server) | Run the agents' MCP server and write path |
| `version` | Print the version |
| [`llm`](#llm) | Explore documentation offline |

## Installing the CLI

[Install the prebuilt CLI](../../getting-started/install-cli) for macOS or Linux.
Choose the same release as your controller so local results match.

## validate

```
kfactory validate [--hints] [root]
```

Loads `<root>/.kfactory/` with the controller's own loader. Prints `valid: .kfactory/`, or one
line naming the file and key that is wrong. Without `factory.yaml` it fails and points to
`kfactory init`. Tooling images must be pinned by digest. `--hints` adds a summary of the loaded
definition and advice: CI workflows and files the definition refers to.

Exit codes: 0 valid, 1 invalid or missing `factory.yaml`, 2 bad arguments.

## init

```
kfactory init [root]
```

Writes the starter definition: `.kfactory/factory.yaml`, `.kfactory/policy.yaml` and one
complete file under `.kfactory/roles/` for each role its stages name (`spec-gate`, `author`,
`router`, `acceptance-tester`, `security`). It refuses to replace an existing `.kfactory/`,
reports known build, deployment and ownership files, and sets `checks.required` to the names of
unambiguous pull request workflow jobs. Review the excluded jobs in `onboard --json`. If no jobs
are detected or their count exceeds the validator limit, the starter's required checks stay;
review the warning and replace them with verified checks. Routing needs no inventory of
sensitive files or dependencies.

The repository owns the files from then on: edit them like any other source, and expect no
newer kfactory release to change them. See [the definition](../../configuration/definition).

## config resolve

```
kfactory config resolve [root]
```

Prints the expanded definition as JSON, full prompts included: the same schema the controller
publishes in `kfactory-definition`. A checkout without `factory.yaml` is an error that points
to `kfactory init`. Platform AgentTemplate bindings are not reflected.

Exit codes: 0 success, 1 load or output error, 2 bad arguments.

## doctor

```
kfactory doctor [--local] [--github] [--cluster] [--repo OWNER/REPO] [--namespace NS] [--json] [root]
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--local` | on when no mode is given | Inspect the checkout |
| `--github` | off | Inspect labels, default branch protection and checks on a recent pull request, through `gh` |
| `--cluster` | off | Inspect replicas, platform references, App IDs, step ModelConfigs and Harnesses, the definition ConfigMap, gateway and MCP bindings, through `kubectl` |
| `--repo` | from the checkout | GitHub repository |
| `--namespace` | `kfactory` | Installation namespace |
| `--json` | off | Print an array of `{level, message}` |

GitHub checks need an authenticated `gh`; cluster checks use kubectl's current context. Each
external command has a 30 second limit. Exit code 1 on errors, 0 on warnings alone.

## plan

```
kfactory plan [--files a,b] [--diff RANGE] [--issue N] [--repo OWNER/REPO] [root]
```

Runs the [policy classifier](../../concepts/routing) and prints the floor class, preview
requirement and reasons. No agent runs.

| Flag | Meaning |
| --- | --- |
| `--files` | Comma-separated relative paths, estimated as one added line each. Repeat for independent changes |
| `--diff` | A Git revision range such as `main...HEAD`, with real line counts. Renames count as delete plus add; binary diffs without counts are refused. |
| `--issue` | Use the files of the open pull request on `kfactory/issue-<N>` |
| `--repo` | GitHub repository for `--issue` |

For example, `kfactory plan --files main.go --files main.go,main_test.go` prints one
line per scenario with its floor, preview requirement and reasons. A single scenario
also lists checks and reviewers. Invalid paths reject the whole batch.

With a `route` stage, the plan reports the floor before patch inspection. A small
source edit can have a low floor even when the router will require a person. The
router can recognize an isolated security patch in any ecosystem or raise the class.
A definition without a router uses file rules alone.

## explain

```
kfactory explain [--repo OWNER/REPO] ISSUE [root]
```

Estimates the issue's current stage from its labels and GitHub checks, with or without an open
pull request. The estimate can lag a new commit and does not verify who produced a check. Use
the [TUI](../../operations/tui) for actual Agent phases.

## onboard

```
kfactory onboard [--local | --apply] [--repo OWNER/REPO] [--cluster] [--namespace NS] [root]
```

Detects project files and pull request jobs, previews a configuration for a new repository
and reports readiness and next steps. A new repository's preview is the starter that
`kfactory init` writes; with an existing definition, the current settings apply. See [repository setup](../../getting-started/onboard).

Without `--json` or `--local`, the command inspects GitHub through `gh`. Add `--cluster` for Kubernetes checks
in the selected namespace (default `kfactory`). Use `--local` for an offline preview, which
excludes `--cluster`, `--apply` and `--github`. Only `--apply` creates missing labels, using the
current definition. No mode writes repository files. A successful preview can still report
readiness errors. Use `doctor` for a failing exit code on those findings.

### Read-only agent report

`kfactory llm schema onboard` and `kfactory llm schema find` print JSON Schema directly,
with or without `--json`. See [the onboarding procedure](https://github.com/paurosello/kfactory/blob/main/ONBOARD.md) for jq queries.
`completed` lists checks actually run, including failed scenario evaluations. The effective
policy includes the policy's default test paths even when the controller omits them.

```sh
kfactory onboard --json [--github] [root]
kfactory onboard --json --include 'src/**/*.py' --find 'session|permission' [root]
kfactory onboard --json --expect 'sensitive:true:.kfactory/factory.yaml' --expect 'low:false:README.md' [root]
```

With `--json`, onboarding is local by default. It never creates labels or runs project tools.
The first report contains a proposed definition, example paths and CI evidence. After editing,
run it again to validate the effective definition, check changed paths and review warnings.
`valid` covers the definition only. Check `source`, `unverified`, `warnings` and `exceptions`
before reporting readiness. Without a definition `source` is `proposal`: the report warns and
proposes the starter `factory.yaml`; create the files with `kfactory init`.

- `--github` reads recent merged pull requests through gh. It reports names matching workflow
  jobs or configured checks, counts other names and includes a Markdown-only sample when
  available among the ten most recent merges. This does not verify branch protection.
- `--find` takes a Go regular expression. Pair it with a repository-relative policy glob in
  `--include` for a separate search of tracked source. Choose non-secret files. It returns up
  to 20 lines, each clipped to 160 characters. Binary files, symlinks and files over 1 MiB
  are skipped. Inspect the reported skip count and narrow truncated searches.
- Repeat `--expect CLASS:PREVIEW:PATH[,PATH]` for independent changes of one added line
  per file. Use true or false for preview. Put the primary file first to detect a companion
  masking missing protection. Prefix the specification with `?` for a hypothetical change.
  Missing real paths, mismatched classes and unexpected preview decisions return exit 1
  with the exceptions. The report counts passed cases and shows actual floors for real scenarios, including zero counts. Use `plan` for full individual reasons.

## web

```sh
kfactory web
kfactory web --kubeconfig ./config --context kind-demo --namespace shop --port 8181 --kagent-url http://127.0.0.1:3000
```

Open the printed address (by default `http://127.0.0.1:8080/`). The server listens
on IPv4 loopback. It has no login. Use it on a trusted machine and keep the port private.
Press Ctrl+C to stop.

The dashboard follows Agent phases by repository and issue. Open GitHub links to inspect
the issue or pull request. Set `--kagent-url` to the browser-accessible HTTP or HTTPS base URL
of your kagent UI to open conversations. Omit credentials, query strings and fragments.
Your browser handles authentication at each destination. If kagent says `Session not found`,
try the Agent link instead. Your account may lack access to a controller-owned session,
or the controller may have cleaned it up.

The **Runs** tab reads retained KFactoryRuns from Kubernetes. Filter by phase or search for
an issue, PR, revision or title (when enabled). The controller publishes the latest summary
for each execution. Runs recorded before Agent cleanup remain visible until retention expires.
The dashboard never calls GitHub. It needs no GitHub credentials. Unrelated pull requests and
historical work already cleaned up before tracking began are absent.

The command uses the current kubeconfig context unless you select one with `--context`.
Use `--kubeconfig` to select a file. In the namespace selected by `--namespace` (default
`kfactory`), grant `list` and `watch` on `agents.api.kagent.dev` and `list` on
`deployments.apps` and the `kfactory-definition` ConfigMap. For run history also grant
`list` and `watch` on `kfactoryruns.kfactory.dev`. No Secret access is needed.

Reserve `--cluster-service` for the chart’s dedicated dashboard pod. It requires in-cluster
credentials, rejects `--kubeconfig` and `--context`, and still listens on loopback.
With `web.enabled=true`, use `kubectl -n kfactory port-forward deployment/kfactory-web 8080:8080`.
Restrict access to trusted viewers because anyone who can reach the
server can see the same data.

The browser receives live updates over Server-Sent Events. The feed starts with each current
Agent’s timestamped phase and keeps the latest 200 observations across the namespace.
A disconnected watch can miss intermediate changes. Restarting
the server clears this history. Check GitHub for CI results, reviews and the final decision.

See [Web dashboard](../../operations/dashboard) for the views and the requests the server accepts.

## tui

```
kfactory tui [--context C] [--repo OWNER/NAME] [--view agents|configuration|runs] [--once] ...
```

Press `3` for retained runs, or use `kfactory tui --view runs --once`. This view requires
cluster-wide list permission for `kfactoryruns.kfactory.dev`. The other views still work
without it.

See [Terminal UI](../../operations/tui) for all flags and keys.

## controller and mcp-server

```
kfactory controller
kfactory mcp-server
```

The two cluster workloads. They take no arguments and are configured by
[environment variables](../../configuration/environment). The Helm chart runs both from the
same image.

## llm

Run `kfactory llm` from any directory. It reads only the installed binary. Choose the
same release as the controller and cite the source path and version in your answer.
Add `--json` to any query for structured output.

```sh
kfactory llm tasks onboard
kfactory llm docs contract --toc
kfactory llm docs contract --section stages
kfactory llm commands config resolve
kfactory llm config policy
kfactory llm search "preview"
kfactory llm full
```

`kfactory llm config defaults` summarizes roles by name. Use `kfactory llm config roles`
for role details and prompts.

Search returns up to 20 matching lines. Use the section identifiers from the table
of contents to read more. The full export includes the index, documents, command
metadata and the starter definition that `kfactory init` writes. A repository's own definition
appears in `kfactory config resolve`.
