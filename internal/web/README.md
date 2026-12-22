# kfactory web

A read-only browser dashboard for one namespace that runs kfactory. It shows the Agents working
on each issue as they change phase, and the retained runs of each repository, with links to
GitHub and optionally to the kagent UI.

```sh
kfactory web                         # the current kubeconfig context, namespace kfactory
kfactory web --context kind-demo --namespace shop --port 8181
kfactory web --kagent-url http://127.0.0.1:3000    # adds Agent and session links
```

Open the printed address (by default `http://127.0.0.1:8080/`) and press Ctrl+C to stop. The
flags, the permissions the viewer needs and the in-cluster mode are in the
[command reference](../../docs/cli.md#web). To run the dashboard as a pod of the release, see
[Dashboard](../../chart/kfactory/README.md#dashboard) in the chart's README.

## What it shows

The header names the kubeconfig context and the namespace, and the state of the connection:

| Pill | Meaning |
|---|---|
| Connecting | The server has not read the cluster yet. |
| Live | The last read of the cluster succeeded. |
| Stale | The cluster could not be read. The last good data stays on the page and the server retries every 3 seconds. |
| Reconnecting | The browser lost its connection to the server. The page reconnects on its own. |

When the namespace holds more than one repository, a selector chooses which one to show. A
repository that is no longer installed stays in the selector while it has retained runs.

### Live

- **Issues**: one entry per issue that has Agents or an active run, newest first, with its pull
  request and either the run's phase or how many Agents are working. Agents without an issue
  are grouped as "Unassigned".
- **The selected issue**: links to the repository, the issue, the pull request and the head
  commit, the round, and the run's summary when run tracking is on. Below it, one box per role
  of the repository's definition (gate, author, router, then the reviewers) shows the phase of
  that role's Agent on the current head, or "No agent".
- **Agents**: one row per Agent of the issue with its role, model config, attempt, the time it
  entered its phase and the phase. An Agent that reviews an older head is marked "Other head".
  With `--kagent-url`, the role links to the Agent in the kagent UI and "Session" opens its
  conversation.
- **Repository activity**: the phase changes the server observed, newest first. The first read
  adds each Agent's current phase with its own timestamp. Later entries are a new phase, a new
  attempt, a session that was linked or unlinked, and an Agent that was removed.

The phase `TurnSent` is shown as "Working". The other phases are shown by name, with a space
between the words (`SessionOpen` as "Session Open").

### Runs

The retained `KFactoryRun` records of the selected repository, latest change first, 25 per page.
The tab needs run tracking (`runs.enabled`, on by default in the chart) and the permission to
list and watch runs. Without them the Live view still works and the tab says that history is
unavailable.

Each run shows the issue, the phase, the stage, the reason, the class, the route decision, the
counts of passed, failed, pending and any skipped checks, each reviewer's verdict, and when it
started, last changed, was first handed over, is due and finished. It links to the issue, the pull request with
its checks and files, and the head, merge and definition commits. The issue title appears only
when `runs.includeTitles` is set.

With [feature branches](../../chart/kfactory/README.md#feature-branches), the runs of sub-issues are
listed under the latest run of their parent issue, in the order of their numbers. The group stands
where its latest change stands and counts as one entry of the page. A sub-issue whose parent has no
run in the list, because it was pruned or the filter hides it, is an entry of its own that names the
parent. The reasons for waiting are written out:

| Reason | Shown as |
|---|---|
| `WaitingForDependencies` | "waiting for #14, #15": the issues that must merge first |
| `WaitingForParent` | "waiting for the parent issue #12": it is not `ready` yet, or paused |
| `WaitingForSlot` | "waiting for another sub-issue to finish": `features.parallel` are in progress |
| `WaitingForSubIssues` | "waiting for its sub-issues": the parent, until the last one has merged |

Search matches the title, the run's name, a commit, the stage, the reason, the class,
`PR #<number>`, `Issue #<number>` and `Sub-issue of #<number>`. The phase filter has one entry per phase and "Active",
which is every run that has not finished, merged or closed.

## What it reads

The server reads one namespace (`--namespace`, default `kfactory`). It never writes to the
cluster and never calls GitHub.

| Read | How | Used for |
|---|---|---|
| Agents (`api.kagent.dev`) with the label `app.kubernetes.io/name=kfactory` | list, then watch | The issues, the Agents and the activity. |
| Deployments (`apps/v1`) | list | A container that sets `KFACTORY_REPOS` marks an install, so a repository with no Agents yet is still listed. |
| The ConfigMap `kfactory-definition` | list | The roles of each repository's definition, for the role boxes. |
| KFactoryRuns (`kfactory.dev/v1alpha1`) with the same label | list, then watch | The Runs tab and the run summary of an issue. |

A change to an Agent or a run reaches the page as it happens. Each watch lasts at most 30
seconds, after which the server lists everything again, so a new install or a changed definition
appears within about 30 seconds. One watch is shared by every open page.

The kubeconfig context is fixed when the server starts. A `--context` that the kubeconfig does
not have leaves the dashboard on "Stale"; the server does not fall back to the current context.

### What the browser receives

Only the fields the page displays: names, roles, phases, attempts, model config names, rounds,
commit hashes, issue and pull request numbers, the run status and the links. Prompts, Agent
errors, task IDs, annotations and the text of a failed read stay on the server. Issue titles
are included only when the controller records them (`runs.includeTitles`).

The controller keeps an Agent's last error in an annotation. To read it:

```sh
kubectl -n kfactory get agents.api.kagent.dev AGENT -o jsonpath='{.metadata.annotations.kfactory\.dev/last-error}'
```

Links to GitHub are built from the repository name and open in the viewer's browser, which
handles sign-in there. The same holds for the kagent UI.

## The server

The server listens on `127.0.0.1` only and has no login: anyone who can reach the port sees the
same data. It serves four paths, to `GET` requests only:

| Path | Serves |
|---|---|
| `/` | The page. |
| `/app.js`, `/style.css` | The page's script and style, embedded in the binary. |
| `/events` | The live feed, as Server-Sent Events. |

Any other path answers 404 and any other method 405. A request is refused with 403 when its
`Host` header is not `localhost`, `127.0.0.1`, `::1` or the address the server listens on, and
when a browser marks it as coming from another site (`Sec-Fetch-Site`) for anything but `/`.
A reverse proxy that sends its own host name is therefore refused; reach the pod with
`kubectl port-forward` instead. Responses are not cached and carry a Content-Security-Policy
that allows only the server's own script and style.

Each message on `/events` is the whole current state as one JSON object: the repositories with
their issues, Agents and runs, and the latest 200 activity entries of the namespace. A page that
falls behind skips to the newest state. An idle connection gets a keepalive comment every 15
seconds. The activity is held in memory, so restarting the server clears it, and changes that
happened while the watch was disconnected are not in it.

`kfactory web` exits 2 on bad flags, and 1 when it cannot listen on the port or when
`--cluster-service` finds no in-cluster credentials.

## Tested, and not

`go test ./internal/web/...` (standard library `testing` only):

- The flags: defaults, every flag, `--cluster-service` with and without `--context` or
  `--kubeconfig`, and the rejected values of `--port`, `--namespace` and `--kagent-url`.
- What the browser receives, from made-up snapshots: the GitHub and kagent links, the roles,
  that task IDs, errors, annotations and the text of a failed run read are left out, a failed
  read that keeps the last good data, the activity's order and its limit of 200, a removed
  Agent, runs grouped by repository, a sub-issue's parent and the issues it waits for, a run without Agents and a repository that has only
  retained runs.
- The HTTP handler: the four paths, 404, 405, 403 for another host, and the event stream's
  content type and framing.

`go test ./internal/cluster/...` runs the read loop the server uses (`TestWatch`) against a
stand-in HTTP API server: the list and watch requests with their selectors, Agent events, a
missing run API and an expired watch.

`go test ./internal/charttest/...` checks the pod the chart renders with `web.enabled`: its
Role, the NetworkPolicy, the arguments, no Service, Ingress or gateway route, and no credentials.

Not tested: the page itself. No test runs `app.js` in a browser, so the layout, the filters, the
search, paging, the grouping of sub-issues and reconnecting are unchecked by the suite.

`scripts/e2e.sh` starts `kfactory web` against a throwaway API server and checks `/events`. It does
not load the page.
