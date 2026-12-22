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
| [`blueprint`](#blueprint) | Preview planned issues in the browser and create them on GitHub |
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
definition and advice: CI workflows and files the definition refers to. It warns when

- `.kfactory/issue-spec.md` exists but the gate's prompt does not mention `issue_spec`, or there is no gate
- `features` is set and a workflow that holds a required check has a `branches` or
  `branches-ignore` filter that leaves out feature branches (`kfactory/issue-<n>`). The check would
  never report on a sub-issue's pull request. There is no warning when a push to the sub-issue's
  own branch, also `kfactory/issue-<n>`, runs the check. When that depends on changed paths or a
  job's `if`, the warning says that the check may not report

Exit codes: 0 valid, 1 invalid or missing `factory.yaml`, 2 bad arguments.

## init

```
kfactory init [--agents-md yes|no] [--studio project|user|no] [root]
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--agents-md` | ask on a terminal | `yes` adds a line to `AGENTS.md` that points agents at the issue spec |
| `--studio` | ask on a terminal | Install the kfactory Studio skills for the `project`, for your `user`, or `no` |

Writes the starter definition: `.kfactory/factory.yaml`, `.kfactory/policy.yaml`,
`.kfactory/issue-spec.md` and one
complete file under `.kfactory/roles/` for each role its stages name (`spec-gate`, `author`,
`router`, `acceptance-tester`, `security`). It refuses to replace an existing `.kfactory/`,
reports known build, deployment and ownership files, and sets `checks.required` to the names of
unambiguous pull request workflow jobs. Review the excluded jobs in `onboard --json`. If no jobs
are detected or their count exceeds the validator limit, the starter's required checks stay;
review the warning and replace them with verified checks. Routing needs no inventory of
sensitive files or dependencies.

The repository owns the files from then on: edit them like any other source, and expect no
newer kfactory release to change them. See [the definition](../../configuration/definition).

After the files are written, `init` asks the two questions its flags answer. Without a terminal
and without a flag it does neither, and prints how to do it. For the Studio skills it runs the
tools' own commands when `claude` and `codex` are on the path, and prints them when they are not:

| Tool | `project` | `user` |
| --- | --- | --- |
| Claude Code | `claude plugin marketplace add paurosello/kfactory --scope project`, then `claude plugin install kfactory-studio@kfactory --scope project` | The same two commands with `--scope user` |
| Codex | Copies the skills to `.agents/skills/` | `codex plugin marketplace add paurosello/kfactory`, then `codex plugin add kfactory-studio@kfactory` |

With `project`, commit what `init` lists. Everyone else who uses Claude Code runs the same two
commands once in their own clone. Codex reads the copied skills without an install. `init` never
replaces a skill file that has other content.

Exit codes: 0 success, 1 when the definition was not written or a requested step after it failed
(the definition stays, and the message says so), 2 bad arguments.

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
| `--local` | on when no mode is given | Inspect the checkout, with the advice of `validate --hints` |
| `--github` | off | Inspect labels, default branch protection and checks on a recent pull request, through `gh` |
| `--cluster` | off | Inspect replicas, platform references, App IDs, step ModelConfigs and Harnesses, the definition ConfigMap, gateway and MCP bindings, through `kubectl` |
| `--repo` | from the checkout | GitHub repository |
| `--namespace` | `kfactory` | Installation namespace |
| `--json` | off | Print an array of `{level, message}` |

GitHub checks need an authenticated `gh`; cluster checks use kubectl's current context. Each
external command has a 30 second limit. Exit code 1 on errors, 0 on warnings alone.

With `features` set, `--github` also warns about rulesets and branch protection rules that cover
feature branches (`kfactory/issue-<n>`), because GitHub may then refuse to create the branch or to
merge a sub-issue into it.

## plan

```
kfactory plan [--files a,b] [--diff RANGE] [--issue N] [--repo OWNER/REPO] [root]
```

Runs the [policy classifier](../../concepts/routing) and prints the floor class
and reasons. No agent runs.

| Flag | Meaning |
| --- | --- |
| `--files` | Comma-separated relative paths, estimated as one added line each. Repeat for independent changes |
| `--diff` | A Git revision range such as `main...HEAD`, with real line counts. Renames count as delete plus add; binary diffs without counts are refused. |
| `--issue` | Use the files of the open pull request on `kfactory/issue-<N>` |
| `--repo` | GitHub repository for `--issue` |

For example, `kfactory plan --files main.go --files main.go,main_test.go` prints one
line per scenario with its floor and reasons. A single scenario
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
kfactory onboard --json --expect 'sensitive:.kfactory/factory.yaml' --expect 'low:README.md' [root]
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
- Repeat `--expect CLASS:PATH[,PATH]` for independent changes of one added line
  per file. Put the primary file first to detect a companion
  masking missing protection. Prefix the specification with `?` for a hypothetical change.
  Missing real paths and mismatched classes return exit 1
  with the exceptions. The report counts passed cases and shows actual floors for real scenarios, including zero counts. Use `plan` for full individual reasons.

## blueprint

```sh
kfactory blueprint checked [--finding TEXT]... FILE
kfactory blueprint show [--root DIR] FILE
kfactory blueprint open [--root DIR] [--port N] [--no-browser] FILE
kfactory blueprint send [--root DIR] FILE
```

A blueprint is a file with one issue, or a feature and the issues it splits into. An assistant
writes it, you read it in the browser, and the command creates the issues on GitHub with your own
signed-in `gh`. It needs no cluster access.

| Action | What it does |
| --- | --- |
| `checked` | Records the result of a check against the issue spec: ready, or one finding for each `--finding` |
| `show` | Prints the blueprint, its check and its warnings. Changes nothing |
| `open` | Serves the preview page and waits for your answer: ask for changes, or send |
| `send` | Creates the issues without a preview |

| Flag | Default | Meaning |
| --- | --- | --- |
| `--root` | `.` | The checkout whose `.kfactory/` gives the trigger label and the warnings |
| `--port` | `8090` | First port to try for the page. The next free one is used when it is busy |
| `--no-browser` | off | Only print the address of the page |
| `--finding` | none | One finding of the check. Repeat for more |

### Blueprint file

```yaml
version: 1
repository: example-org/shop
feature:                    # only for a split plan
  title: Let customers export their orders
  body: |
    Customers get a file of all their orders.
issues:
  - id: store
    title: Store export jobs
    body: |
      Every export has a customer and a status.
  - id: csv
    title: Build the CSV file for an export
    waitsFor: [store]
    body: |
      One row per order.
```

Without `feature` there is exactly one issue. With it there are 1 to 100, which become sub-issues of
the feature. An `id` has up to 40 lowercase letters, digits and hyphens. A title has at most 256
characters and a body at most 65,336: GitHub's limit less room for a marker. `waitsFor` names other
ids and cannot form a cycle. Unknown keys are errors.

Sending adds `sendId`, a `number` on the feature and on each issue, and `sent: true` at the end.
Leave these alone. Comments and layout stay, except that a file written in one-line style (`{...}`) is
laid out anew. While a send runs there is also `FILE.lock`, which keeps a second send of the same
file out. One left behind by a stopped process blocks nothing.

The check is kept beside the blueprint in `FILE.check.json` with a hash of the content. When the
content changes, the check no longer counts and the blueprint shows as not checked.

### Preview

`open` prints `blueprint: URL` and blocks until you answer on the page or press Ctrl+C. An assistant
whose commands have a time limit should run it in the background. The page reads the file again on
every load. It shows raw HTML, comments included, as plain text, and **Exact text** below each issue shows
what is sent. A warning names each issue with HTML comments or link definitions, which GitHub does
not display. The answer is printed on standard output:

```text
outcome: changes
<your note, one or more lines>
```

```text
outcome: sent
parent #41 https://github.com/example-org/shop/issues/41
store #42 https://github.com/example-org/shop/issues/42
csv #43 https://github.com/example-org/shop/issues/43
```

A single issue prints one line that starts with its id. `send` prints the second form too. Progress,
warnings and errors go to standard error. The exit code is 0 after an answer, 1 after an error or
when `open` is stopped without one, and 2 for wrong usage. `checked` prints `check: ready` or
`check: N findings`. When an earlier send of the file stopped part way, `open` says on standard error
that some issues may exist already.

The server listens on 127.0.0.1 only. Its address holds a random token, and it refuses requests with
another host name or from another site. Send is refused when the file changed since the page was
loaded. Do not share the address while the page is open: whoever can reach it can send the blueprint.

### Sending

The issues are created first, without labels. Then come the sub-issue links, then what each issue
waits for, and last the trigger label on the parent or the single issue. The factory therefore never
starts on half a plan. The label is `github.labels.trigger` of the checkout when its Git remote is
the blueprint's repository, else `kfactory`. Sending works on macOS and Linux.

Your GitHub account needs permission to set labels in the repository (triage or higher). When
sending stops halfway, send again: the command reads what exists and continues, without creating
anything twice. It finds an issue whose creation was never confirmed by a hidden comment at the end
of each issue's text. Ctrl+C stops between two requests, never in the middle of one.

Before it continues, it compares the issues on GitHub with the file: titles, texts, sub-issues, what
each waits for, and whether one was closed. When they differ, for example because you edited the file in between, it
names each difference and stops without setting the label. Change GitHub or the file so that both
say the same, then send again. When the label is on the parent already, the factory may have started:
the command says so, lists the differences and completes the rest.

Warnings appear on the page and in `show`. They cover a missing issue spec and, for a split plan, a
factory that does not list `features` or is not ready for feature branches. The checkout cannot show
whether the operator turned on `features.enabled`, so check that before you send a split plan.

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
kfactory llm search "branch protection"
kfactory llm full
```

`kfactory llm config defaults` summarizes roles by name. Use `kfactory llm config roles`
for role details and prompts.

Search returns up to 20 matching lines. Use the section identifiers from the table
of contents to read more. The full export includes the index, documents, command
metadata and the starter definition that `kfactory init` writes. A repository's own definition
appears in `kfactory config resolve`.
