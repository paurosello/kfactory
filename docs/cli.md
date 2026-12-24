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
| [`setup`](#setup) | Create the GitHub Apps from a local page and see what is left |
| [`config resolve`](#config-resolve) | Print the resolved definition |
| [`doctor`](#doctor) | Inspect repository and installation readiness |
| [`plan`](#plan) | Simulate routing or inspect an issue and its checks |
| [`onboard`](#onboard) | Preview repository setup and optionally create labels |
| [`blueprint`](#blueprint) | Review planned issues and create them on GitHub |
| [`web`](#web) | Watch live Agent activity in a read-only browser dashboard |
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

Loads `<root>/.kfactory/` with the controller's own loader. Prints `valid: .kfactory/` with the
files and roles it loaded, or one line naming the file and key that is wrong. Without `factory.yaml` it fails and points to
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
kfactory init [--agents-md yes|no] [root]
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--agents-md` | `no` | `yes` adds a line to `AGENTS.md` that points agents at the issue spec |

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

## setup

```
kfactory setup [--repo OWNER/REPO] [--context NAME] [--namespace NS] [--port N] [--no-browser] [root]
```

Opens a page on this computer that lists each part of an installation and shows the next action.
It creates the GitHub Apps (gate, author, reviewer and merger): for each, GitHub opens with the name
and permissions filled in, you confirm, and you install the App on the repository.

The command uses your own `gh` and `kubectl`. It needs an existing namespace and permission to
create and read Secrets there. In an organization, you must be allowed to create GitHub Apps.

- Each private key goes straight into the Secret `kfactory-<app>-app-key`. It is not printed,
  written to disk or shown on the page. An existing Secret is never replaced.
- If the cluster cannot store a key, keep the command running, fix the problem and check again.
  GitHub hands over each key only once.
- The App's ID and slug are annotations on the Secret. To check that an App is installed, the
  command reads its key back. For a Secret made by hand it skips that check.
- The page opens the next step, starting with the gate App. **Show how** opens a later one, and a
  problem always shows. It covers the one repository you name.
- For the model and the definition, it shows the commands to run. The model step is "Done" with the
  Secret `kfactory-model` or a ModelConfig of your own in the namespace. With the key in another
  Secret it stays open: carry on with the later steps.
- For the chart, it shows the required Helm values, with what it cannot know in capitals, and links to
  the [install guide](../../getting-started/install). It shows no values once a controller is deployed in
  the namespace.
- The installation is "Done" once the controller watches the repository and has reported
  `kfactory/definition` as `success` on the latest commit of its default branch.

`--repo` defaults to the checkout's repository, `--context` to the current kubeconfig context and
`--namespace` to `kfactory`. The page listens on `127.0.0.1`, on a free port or the one `--port` names, and
opens in your browser unless you pass `--no-browser`. Everything is read again on each load, so you
can stop with Ctrl+C and continue later. Run it on the computer where your browser is.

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
| `--cluster` | off | Inspect replicas, platform references, App IDs, step ModelConfigs and Harnesses, the definition ConfigMap, gateway and MCP bindings, the gate App's included if there is one, through `kubectl` |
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
| `--issue` | Estimate the issue stage and inspect any open PR on `kfactory/issue-<N>` |
| `--repo` | GitHub repository for `--issue` |

For example, `kfactory plan --files main.go --files main.go,main_test.go` prints one
line per scenario with its floor and reasons. A single scenario
also lists checks and reviewers. Invalid paths reject the whole batch.

With a `route` stage, the plan reports the floor before patch inspection. A small
source edit can have a low floor even when the router will require a person. The
router can recognize an isolated security patch in any ecosystem or raise the class.
A definition without a router uses file rules alone.

`plan --issue N` estimates the issue's current stage from its labels and GitHub checks, with or without an open
pull request. The estimate can lag a new commit and does not verify who produced a check. Use
[`kfactory web`](#web) for actual Agent phases.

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

`kfactory llm schema onboard` prints JSON Schema directly,
with or without `--json`. See [the onboarding procedure](https://github.com/paurosello/kfactory/blob/main/ONBOARD.md) for jq queries.
`completed` lists checks actually run, including failed scenario evaluations. The effective
policy includes the policy's default test paths even when the controller omits them.

```sh
kfactory onboard --json [--github] [root]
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
- Repeat `--expect CLASS:PATH[,PATH]` for independent changes of one added line
  per file. Put the primary file first to detect a companion
  masking missing protection. Prefix the specification with `?` for a hypothetical change.
  Missing real paths and mismatched classes return exit 1
  with the exceptions. The report counts passed cases and shows actual floors for real scenarios, including zero counts. Use `plan` for full individual reasons.

## blueprint

```sh
kfactory blueprint checked [--finding TEXT]... FILE
kfactory blueprint show [--root DIR] FILE
kfactory blueprint send [--root DIR] FILE
```

A blueprint is a file with one issue, or a feature and the issues it splits into. An assistant
writes it, you review it with `show`, and the command creates the issues on GitHub with your own
signed-in `gh`. It needs no cluster access.

| Action | What it does |
| --- | --- |
| `checked` | Records the result of a check against the issue spec: ready, or one finding for each `--finding` |
| `show` | Prints the blueprint, its check and its warnings. Changes nothing |
| `send` | Creates the issues without a preview |

| Flag | Default | Meaning |
| --- | --- | --- |
| `--root` | `.` | The checkout whose `.kfactory/` gives the trigger label and the warnings |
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

Review the full text and trigger label with `show` before running `send`. Check any HTML comments
and link definitions, which GitHub may hide. If the file or checkout changes, review it again.
The check is advisory. Only `send` writes to GitHub. It uses the current file without prompting,
prints `outcome: sent` and lists issue numbers and URLs on success.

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

Warnings appear in `show` and `send`. They cover a missing issue spec and, for a split plan, a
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
