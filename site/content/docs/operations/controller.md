---
title: "Controller and webhook"
weight: 10
---

# Controller and webhook

## Passes

Each full pass loads the default branch definition, checks the published ConfigMap
`kfactory-definition` against the last valid definition, repairs a missing or changed key,
and moves each labelled issue on by at most one step. A new definition is written to the
ConfigMap first and adopted only when that write succeeded.

## Watched repositories

`github.repositories` (`KFACTORY_REPOS`) lists the repositories one controller watches, all of
one owner. Each pass goes through them in that order. Every repository keeps its own issues,
Agents, definition (its key `<owner>.<name>.json` in `kfactory-definition`) and retry delays;
the loop, the webhook listener and the tokens are shared. An error in one repository's pass,
such as an invalid definition or a failed GitHub read, is logged with its name and the others
carry on. A webhook delivery from any of them starts a full pass of all of them.

On startup and token refresh, the controller checks each repository with the author,
reviewer and merger Apps, and the gate App if there is one. Check the controller log for the repository and App if access
is missing. Restore access in the App installation. Other accessible repositories continue
working. With partial coverage, retries happen within five minutes plus polling delay.
Shared tokens cover the accessible repositories. The MCP server,
which takes the repository from the session's Agent, keeps each session to its own. Watch
together only repositories that may share that reach. `controller.issueWorkers` applies to
each repository.

## Issue workers

`controller.issueWorkers` (`KFACTORY_ISSUE_WORKERS`) sets how many issues are processed at
once within a pass, from 1 to 16. The default is 1. Start small and watch GitHub rate limits
and sandbox capacity (`substrate.workerPool.replicas`).

- A worker handles one labelled issue and its Agents.
- The queue holds one entry per issue per pass. Workers finish before the next snapshot, so a
  slow request can delay the next pass.
- Closing issues that left the labelled list, and tending Agents between passes, stay
  sequential.

An issue step that fails delays that issue for at least 1 second, doubling up to 5 minutes.
Success, or the issue leaving the list, resets the delay. This is separate from the retry of
an Agent turn (`controller.maxAttempts`, `controller.retryBackoffSeconds`).

### Feature branches

With `features.enabled` (`KFACTORY_FEATURES_ENABLED`) in the install and `features` in a
repository's definition, the controller builds an issue's sub-issues on a
[feature branch](../../concepts/how-it-works#feature-branches). `features.parallel` limits how many
sub-issues are in work at once. Every gate runs at the start, so size the worker pool for them.

A parent whose sub-issues cannot be read is left out of the pass with them and tried again after 1
second, doubling up to 5 minutes. The log says `reading the sub-issues failed`. Other issues go on.

### Outages

When kagent, GitHub or Kubernetes cannot be reached or answers with a 5xx, a 429 or a rate limit,
an Agent with a turn in progress keeps its phase, session and attempt. Every pass tries the same
step again, `kfactory.dev/last-error` starts with `waiting:`, and work continues after recovery.

An outage longer than `controller.turnTimeoutSeconds` uses up an attempt, unless the turn's work
is already on GitHub. With the defaults, a kagent that never comes back sends the issue to a person
after about an hour and a half. An Agent that is still starting has
`controller.readyTimeoutSeconds`, outage or not. Other errors, such as a 404, and a turn that ends
without its effect on GitHub use up an attempt at once.

Conditional GitHub GETs share a cache of up to 1,024 entries and 32 MiB of response bodies.
Unchanged conditional requests do not count against GitHub's rate limit.

## Decision log

Before each action, and when a wait reason changes, the controller writes an
`issue decision` JSON record to stdout with the repository, issue, action, round and, when
available, the pull request number, head, reason and UTC deadline (`until`). Other logs are
plain text. A decision records intent: check the following messages and GitHub for the outcome.

```sh
kubectl -n kfactory logs deploy/kfactory-controller | grep 'issue decision'
```

## Webhook mode

By default the controller asks GitHub every `controller.pollSeconds` (15) whether anything
changed. With `controller.webhook.enabled: true`, GitHub tells it: a delivery starts a pass
within seconds.

A delivery only says "look now". The controller checks its signature and never reads its
payload; the pass reads GitHub as a poll would.

### When it still reads GitHub

| Reason | Why a delivery does not cover it |
| --- | --- |
| A delivery arrived, and once more `pollSeconds` later | GitHub's lists can lag the delivery |
| The last pass took a step or met an error | Many steps only change the cluster, so no delivery follows |
| An Agent ended its turn, failed or was deleted | A failed Agent leaves nothing on GitHub |
| A checks timeout passed with no Agent running | Nothing happens on GitHub when a check never reports |
| `controller.webhook.resyncSeconds` (300) passed | A delivery may have been lost. `0` disables this. |

Between those, while an Agent is starting, in a turn or waiting for a retry, the controller
checks its Agents every `pollSeconds`, on Kubernetes and kagent only. Token minting and checks
for a turn's effect also call GitHub.

Deliveries from other people's activity start passes too, at least 5 seconds apart. On a very
busy repository that can mean more passes than polling. GitHub must be able to reach the
cluster over HTTPS; if it cannot, stay with polling.

### Set it up

1. **Create a shared secret.** The chart never creates it.

   ```sh
   openssl rand -hex 32 > webhook-secret.txt
   kubectl -n kfactory create secret generic kfactory-webhook --from-file=secret=webhook-secret.txt
   ```

2. **Enable the mode** and upgrade:

   ```yaml
   controller:
     webhook:
       enabled: true
       # port: 8090
       # secret: {name: kfactory-webhook, key: secret}
       # resyncSeconds: 300
   ```

   The controller listens on `POST /webhook` and the chart adds the ClusterIP Service
   `kfactory-controller-webhook` on port 8090.

3. **Expose `/webhook` over HTTPS** with your own ingress or public Gateway. Pass the body on
   unchanged, with a `Content-Length` header, or the signature breaks. A
   `kubectl port-forward svc/...` tunnel follows one pod and stops on every controller restart.
   Do not use `kfactory-gw`: it serves plain HTTP for
   sessions and must stay internal.

   ```yaml
   apiVersion: gateway.networking.k8s.io/v1
   kind: HTTPRoute
   metadata:
     name: kfactory-webhook
     namespace: kfactory
   spec:
     parentRefs:
       - {name: <public gateway>, namespace: <its namespace>, sectionName: <https listener>}
     hostnames: [<your host>]
     rules:
       - matches: [{path: {type: Exact, value: /webhook}, method: POST}]
         backendRefs: [{name: kfactory-controller-webhook, port: 8090}]
   ```

4. **Add the webhook on GitHub** (repository Settings, Webhooks): payload URL
   `https://<your host>/webhook`, content type `application/json`, the secret, SSL
   verification on, and these events:

   | Event | Tells the controller |
   | --- | --- |
   | Issues | A label changed, the issue was edited or closed |
   | Sub-issues, Issue dependencies | With feature branches: the plan of a parent changed |
   | Issue comments | A person answered the gate; the author declined a round |
   | Sub issues | With [feature branches](../../studio/plan-a-feature): a sub-issue was added or removed |
   | Issue dependencies | With feature branches: a "blocked by" relation was added or removed |
   | Pull requests | Opened, new head, label changed, merged or closed |
   | Pull request reviews | A reviewer posted its review |
   | Pushes | The default branch moved: reload the definition |
   | Statuses | Factory contexts, commit-status checks |
   | Check runs | GitHub Actions checks |

5. **Check it.** GitHub sends a `ping` when the webhook is saved.

   ```sh
   kubectl -n kfactory logs deploy/kfactory-controller | grep -E 'started|webhook|full pass'
   ```

   Each full pass is logged with what started it and how long it took, for example
   `full pass (delivery) done in 1.8s`.

   | Response | Meaning |
   | --- | --- |
   | `202` | Accepted; a pass was started |
   | `401` | Signature missing or wrong: the secrets differ, or something changed the body |
   | `503` | The Secret's key is empty |
   | `404`, `405` | Not `POST /webhook` |
   | `411` | No `Content-Length`: the body arrived chunked |
   | timeout | GitHub cannot reach the controller |

To rotate the secret, update the Secret and GitHub; the controller picks up the mounted file
without a restart. To go back to polling, disable the mode, upgrade and delete the webhook.

## Harness selection

Every Agent runs on a kagent Harness, which names the runtime (`claude`, `codex` or `kagent`)
and the worker pool that supplies the sandbox. When the controller creates an Agent, it takes
the first Harness that applies:

1. The Harness of the step's [step model](../../configuration/helm-values#a-model-per-step),
   when its entry sets `harness: codex` or `harness: kagent`.
2. For the acceptance tester, `KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME`
   (`acceptanceTesterHarness`), when set.
3. `KFACTORY_HARNESS_NAME` (`existingHarness`), which defaults to `kfactory`.

Then, unless the Harness came from rule 2, the controller looks for a
[tooling image](../../configuration/tooling): when the definition names one for that Harness's
runtime and `KFACTORY_TOOLING_IMAGES` (`tooling.allowedImages`) allows it, the Agent runs on the
`kfactory-tools-<hash>` copy of the Harness instead. The controller logs each copy it creates
and each image it refuses.

Template selection is independent of the Harness. See
[Managing many repositories](../platform).
