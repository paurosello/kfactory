# Operating the controller

Each full pass loads the default branch definition, checks the published ConfigMap against
the last valid definition and repairs a missing or changed definition key. In webhook mode
keep periodic resync enabled for recovery when GitHub is quiet. Recovery requires a valid
definition in memory or a valid source on restart.

## Watched repositories

`KFACTORY_REPOS` lists the repositories one controller watches, `owner/name` separated by commas
or spaces, all of one owner. Each full pass and each tick goes through them in that order. Every
repository keeps its own issues, Agents, definition (its key in the ConfigMap
`kfactory-definition`) and retry delays; the loop, the webhook listener, the tokens and the
Kubernetes and kagent clients are shared. An error in one repository's pass, for example an
invalid definition or a failed GitHub read, is logged with its name and does not stop the others.
A webhook delivery from any of them starts a full pass of all of them.

Before minting tokens at startup and on refresh, the controller checks each watched repository
with the author, reviewer and merger Apps, and the gate App when the install has one. It names each failed check in the log. Only repositories
that pass every check share the new tokens and receive full passes and ticks. A missing
installation on the first repository has the same effect as one on the last.

When some checks fail, the controller retries after five minutes or the configured token refresh
interval, whichever comes first, even with webhook resync disabled. The poll interval can delay
the retry. If no repository passes, the controller requests no token and retries on the next poll.
During a failed refresh, previously issued tokens can continue to serve their repositories, except
where GitHub reported 403, 404 or a suspended installation. GitHub token minting must succeed for
every token before the controller updates any Secret. Existing Secrets are never deleted.

The gateway adds the author, review and gate tokens to the sessions' MCP calls, and Substrate uses the
read token for checkouts. Those Secrets can reach every repository in the shared scope.
The MCP server takes the repository from the session's Agent and serves only listed repositories.
Watch repositories together only when they may share that reach. Otherwise install once per
repository.
`KFACTORY_ISSUE_WORKERS` applies to each repository.

## Issue scheduling

Set `KFACTORY_ISSUE_WORKERS` to an integer from 1 through 16. The default is 1. Start small
and watch GitHub rate limits. A worker handles one labelled issue and its Agents. The queue
contains one entry per issue per full pass. Workers join before the next snapshot, so a slow
request can still delay the next pass. Closing issues outside the labelled list and tending
Agents between full passes remain sequential.

An issue step error delays that issue for at least 1 second, doubling up to 5 minutes. Successful
reconciliation or leaving the list resets the delay. The poll interval can extend the actual
delay. This is separate from the [retry policy](#agent-turns-and-outages) for an individual Agent
turn. Shutdown cancels
outstanding controller HTTP and Kubernetes calls. Conditional GitHub GETs share a cache with
limits of 1,024 entries and 32 MiB of response buffers.

## Feature branches

With `KFACTORY_FEATURES_ENABLED=true` and `features` in a repository's definition, a labelled issue with
sub-issues is built one pull request per sub-issue on the branch `kfactory/issue-<parent>`. See
[the contract](CONTRACT.md#feature-branches) for the rules. To operate it:

- Label the parent only. Removing its label pauses the sub-issues too.
- GitHub is the plan. Sub-issues, "blocked by" and closing reasons are read on every pass, so a
  person can change them at any time until the feature's own pull request is open.
- `features.parallel` limits the sub-issues in work, `KFACTORY_ISSUE_WORKERS` how many issues one pass
  handles at once. Size the worker pool for the gates as well: they all run at the start.
- A log line `reading the sub-issues failed` names a parent that waits, with its sub-issues, for the
  next try. Other issues are not affected.
- Webhook mode also needs the events `sub_issues` and `issue_dependencies`. Without them a change
  of the plan is seen at the next resync.
- Switching the setting off stops new steps on a parent without a pull request. It is not built as an
  ordinary issue. Its sub-issues wait unlabelled. A feature's open pull request goes on, at class
  normal or higher.
- A parent keeps the comment `**kfactory: built from its sub-issues**` once its feature was started.
  Unlinking all its sub-issues then hands it to a person. To build it in one piece, open a new issue.

## Agent turns and outages

A turn gets `KFACTORY_MAX_ATTEMPTS` attempts, each on a new session, before the issue goes to a
person. A turn that ends without its effect on GitHub, one that exceeds
`KFACTORY_TURN_TIMEOUT_SECONDS` and a definite error such as a 404 each use up an attempt.
So does kagent answering a send with an internal error, because the turn may have started.

A short outage does not. When kagent, GitHub or Kubernetes cannot be reached or answers with a
5xx, a 429 or a rate limit, the Agent keeps its phase, session and attempt, and every pass tries
the same step again. `kfactory.dev/last-error` then starts with `waiting:` and names the error,
and the log has one `stays in` line when it changes. Work continues on the first pass after
recovery.

An outage that outlasts the turn time limit uses up an attempt, unless the turn's work is already on
GitHub. With the defaults, a kagent that never comes back sends the issue to a person after about
an hour and a half. An Agent that is still starting has `KFACTORY_READY_TIMEOUT_SECONDS`, outage
or not.

## Decisions and checks

The binary writes an `issue decision` JSON record to stdout before each action and when a
wait reason changes. Fields include repository, issue, action, round, and when available PR
number, head, reason, UTC deadline (`until`) and `needsHuman`. Other operational logs remain plain text.
A decision describes intent. Check subsequent messages and GitHub for the outcome.

When the checks time out and a required context has never appeared on the current head,
the factory hands off to a person. Check CI triggers and exact context names
before pushing the next head and removing the needs-human label. Reported
failures and checks still pending at timeout follow the configured author round policy.

A required check that GitHub skipped does not count as passed. The factory hands off to a person
once the other required checks have their results. A failed one goes back to the author first.
Make the required job unconditional, or require another check. While the workflow of the skipped
job still runs, as in a re-run, the factory waits.

If only a stale base blocks automatic merge, the controller waits for GitHub to calculate
mergeability. A clean update preserves the round count. Conflicts use the next author round
and pin both commits. See [base conflict resolution](CONTRACT.md#base-conflict-resolution).

## Harness selection

Every Agent runs on a kagent Harness, which names the runtime (`claude`, `codex` or `kagent`)
and the worker pool that supplies the sandbox. When the controller creates an Agent, it takes
the first Harness that applies:

1. The Harness of the step's [step model](../chart/kfactory/README.md#a-model-per-step), when
   its entry sets `harness: codex` or `harness: kagent`.
2. For the acceptance tester, `KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME`, when set.
3. `KFACTORY_HARNESS_NAME`, which defaults to `kfactory`.

Then, unless the Harness came from rule 2, the controller looks for a
[tooling image](../chart/kfactory/README.md#project-tooling-images): when the definition names
one for that Harness's runtime and `KFACTORY_TOOLING_IMAGES` allows it, the Agent runs on the
`kfactory-tools-<hash>` copy of the Harness instead.

Template selection is independent of the Harness. See the
[installation guide](../chart/kfactory/README.md#platform-managed-agents).

## Run history

`kubectl -n kfactory get kfactoryruns -o wide` shows the controller's last observation of
each execution. The chart enables tracking even when the dashboard is off. For a standalone
controller set `KFACTORY_RUNS_ENABLED=true` after installing the shared CRD and granting
namespace permissions. See [chart installation and upgrades](../chart/kfactory/README.md#run-history).

A run starts when the controller observes a triggered issue. Its immutable spec contains
`repository` and `issue`. The object name identifies the execution across retries, new
commits and author rounds. A new PR gets a separate record. The labels
`app.kubernetes.io/name=kfactory`, `kfactory.dev/repo-key` and `kfactory.dev/issue` support
filtering. For example, watch all executions of issue 42 across repositories in this namespace.

```sh
kubectl -n kfactory get kfactoryruns -l kfactory.dev/issue=42 -w
```

| Status field | Meaning |
| --- | --- |
| `phase` | Pending, Running, Waiting, NeedsInput, NeedsHuman, Paused, Ready, Merged or Closed |
| `parent`, `waitsFor` | A sub-issue's parent, and the issues a wait is for (`WaitingForDependencies`, `WaitingForSubIssues`) |
| `stage`, `reason`, `deadline` | Workflow stage, short reason code and any known time to revisit a wait |
| `pullRequest`, `head`, `round` | Associated PR, revision and latest observed or requested round |
| `definitionSHA`, `classification` | Definition revision and route class when known |
| `checks`, `reviews` | Passed, failed, pending and (when there are any) skipped check counts and verdicts by role for this head |
| `decision` | Route (human, shadow or automatic) and readiness at the decision |
| `mergeSHA` | Merge commit when available on a confirmed merge |
| `startedAt`, `lastTransitionAt`, `firstHandoffAt`, `completedAt` | UTC observation times, including the first request for human intervention |
| `title` | Up to 200 characters of issue title, only with `KFACTORY_RUNS_INCLUDE_TITLES=true` |

The controller updates status on changed observations during full passes. Use Agent events
for individual turns. Changing head clears the old head's verdicts and decision. A successful
automatic decision can still lead to a refused merge. Only GitHub confirmation yields Merged.
A handoff can resume. Removing the trigger pauses the run. Closing an issue with an open PR
leaves the record paused until the PR outcome is known.

The controller revisits unfinished records even after cleanup or restart. Observation errors
are retried separately from delivery. A record is a summary, so intermediate states or evidence
missed during outages may be absent. Transition timestamps are not controller heartbeats.
The controller does not import historical PRs or use run status to decide whether to merge.

Only terminal records (Merged and Closed) expire after `KFACTORY_RUNS_RETENTION_DAYS`
(default 30, range 1–3650). Pruning requires an active controller watching the repository.
Disabling tracking or removing a repository leaves its records in place. Turning off titles
does not scrub previously completed records. Readers with access to runs can see their
repository names, revisions and any opted-in titles. Session IDs, prompts, raw errors,
comments, issue bodies and logs are excluded.
