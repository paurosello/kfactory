---
title: "Web dashboard"
weight: 15
---

# Web dashboard

`kfactory web` is a read-only browser dashboard for one namespace that runs kfactory. It shows
the Agents working on each issue as they change phase and the retained runs of each repository,
with links to GitHub and optionally to the kagent UI.

```sh
kfactory web                                     # the current context, namespace kfactory
kfactory web --context kind-demo --namespace shop --port 8181
kfactory web --kagent-url http://127.0.0.1:3000  # adds Agent and session links
```

Open the printed address (by default `http://127.0.0.1:8080/`) and press Ctrl+C to stop. The
flags and the permissions the viewer needs are in the [CLI reference](../../reference/cli#web).

## Run it in the cluster

Set `web.enabled: true` to run the dashboard as its own pod with a read-only ServiceAccount,
then forward a local port to it:

```sh
kubectl -n kfactory port-forward deployment/kfactory-web 8080:8080
```

The chart creates no Service, Ingress or gateway route for it. See the
[dashboard values](../../configuration/helm-values#read-only-dashboard).

## Views

The header shows the context, the namespace and the connection: **Connecting**, **Live**,
**Stale** (the cluster could not be read; the last good data stays and the server retries) or
**Reconnecting** (the browser lost the server). With more than one repository in the namespace,
a selector chooses which one to show.

**Live** lists the repository's issues, newest first, each with its pull request and its run
phase or the number of Agents working. The selected issue shows:

- links to the issue, the pull request and the head commit, the round, and the run's summary;
- one box per role of the definition (gate, author, router, reviewers) with the phase of that
  role's Agent on the current head;
- the Agents with their model config, attempt, time in phase and phase. With `--kagent-url`
  each links to the Agent and its session in the kagent UI;
- the repository's activity: phase changes, new attempts, sessions linked and Agents removed,
  newest first.

**Runs** lists the repository's retained runs, latest change first, 25 per page. Each shows the
phase, stage, reason, class, route decision, check counts, review verdicts and timestamps, and
links to the issue, the pull request with its checks and files, and the head, merge and
definition commits. Search by title, run name, commit, `PR #<number>` or `Issue #<number>`, and
filter by phase. The tab needs [run tracking](../../configuration/helm-values#run-history);
without it the Live view still works.

With [feature branches](../../studio/plan-a-feature), the runs of sub-issues are listed under their
parent issue, each with what it waits for, such as "waiting for #14". A sub-issue whose parent has
no run in the list is shown on its own and names the parent.

## What it reads

The server reads one namespace and nothing else. It never writes to the cluster and never calls
GitHub.

| Read | How | Used for |
| --- | --- | --- |
| Agents labelled `app.kubernetes.io/name=kfactory` | list, then watch | Issues, Agents and activity |
| Deployments | list | The repositories installed in the namespace |
| The ConfigMap `kfactory-definition` | list | The roles of each repository's definition |
| KFactoryRuns with the same label | list, then watch | The Runs tab and each issue's run summary |

Agent and run changes reach the page as they happen. A new install or a changed definition
appears within about 30 seconds.

The browser receives only what the page displays. Prompts, Agent errors, task IDs and
annotations stay on the server. Issue titles are included only with `runs.includeTitles`.

## Access

The dashboard has no login. Anyone who can reach the port sees the same data, so keep it on a
trusted machine.

- It listens on `127.0.0.1` only, also in the pod.
- It answers `GET` on `/`, `/app.js`, `/style.css` and `/events` (the live feed, Server-Sent
  Events) and nothing else.
- It refuses, with 403, a request whose `Host` is not `localhost`, `127.0.0.1`, `::1` or its
  own address, and requests that a browser marks as coming from another site, except for the
  page itself. A reverse proxy
  that sends its own host name is therefore refused: use `kubectl port-forward`.

The activity holds the latest 200 entries of the namespace in memory. Restarting the server
clears it, and changes made while the watch was disconnected are missing from it. Check GitHub
for CI results, reviews and the final decision.

The dashboard shows one namespace; for another, start it again with `--namespace`. It does not
show prompts or Agent errors. Read prompts in the [role files](../../configuration/role-files)
under `.kfactory/` on the default branch, or in the
[AgentTemplate](../platform#shared-agenttemplates) when the role is bound to one. Read errors with
[kubectl](../troubleshooting) or in the kagent UI.
