# kfactory build contract

Everything two parts of kfactory must agree on.

## Onboarding and platform interfaces

- `tooling/build.sh go|python|node RUNTIME LOCAL_TAG` builds an Alpine tooling image from
  a locally available digest-pinned runtime. The operator supplies project dependencies
  and publishes the image separately.

- `scripts/install.sh -f VALUES [-n NAMESPACE] [--context NAME] [--offline | --apply]`
  lints and renders the local Helm chart. It checks cluster prerequisites unless offline.
  Only `--apply` runs Helm upgrade or install. The local render sets `substrate.allowPlaceholderCA`;
  the cluster render and the install do not.
- Substrate's CA (ConfigMap `kfactory-substrate-ca`, key `ca.crt`) is Helm value `substrate.caBundle`,
  or a copy of the ClusterTrustBundle `substrate.trustBundle` when Helm reaches the cluster. Without
  either, rendering fails. `substrate.allowPlaceholderCA: true` renders a placeholder instead, for offline
  checks only; it never replaces the copy when Helm reaches the cluster.

- [AI onboarding](../ONBOARD.md) is a standalone local setup guide. `onboard` previews
  inferred configuration and checks GitHub by default. Use `--local` for offline operation
  or `--cluster` for installation checks. Only `--apply` creates missing labels. The
  preview and `init` use the same starter definition.
- [CLI onboarding](ONBOARDING.md) covers init, doctor, plan and onboard.
- `kfactory setup` creates the App key Secrets with the annotations `kfactory.dev/github-app-id`
  and `kfactory.dev/github-app-slug`. It never replaces an existing Secret.
  If detected jobs exceed the required-check limit, `init` and `onboard` warn and keep the
  starter's required checks. Each repeated `plan --files` argument describes an independent change
  evaluated against the same loaded policy. The [agent report](cli.md#read-only-agent-report)
  is read-only and local unless `--github` requests PR evidence. Static check candidates
  exclude filtered and ambiguous jobs. `--expect` uses the same estimator as `plan`,
  checks real files by default and reports unexpected results with a nonzero exit.
  The short onboarding task is the introduction to ONBOARD.md. The docs query retains
  the full procedure. The agent report distinguishes completed checks from unverified work.
  `llm schema onboard` describes the JSON report. `init --agents-md=yes` adds an issue-spec
  link to AGENTS.md. By default init only writes the starter. `plan --issue N` estimates the
  stage even before a PR exists and lists checks and the policy floor when one is open.
- [Blueprints](cli.md#blueprint) use `checked` to record findings, `show` to review the plan
  in the terminal and `send` to create and link issues using the local gh login. Only send
  accesses GitHub. It records progress in the file and applies the trigger label last.
- `config resolve [root]` prints the expanded version 1 JSON used at the ConfigMap boundary.
- [Registration](../chart/kfactory-platform/README.md) maps each namespace to one repository
  and Helm profile via an Argo CD Application. The defaults or the profile must set
  `substrate.caBundle`, which Argo CD cannot copy from the cluster. `existingHarness` selects a local Harness
  (`KFACTORY_HARNESS_NAME`, default `kfactory`) and suppresses chart worker resources.
  `createModels: false` requires gate, author and reviewer bindings and suppresses chart ModelConfigs.
  It also requires a model for the router: a router binding, `stepModels.router.existingModelConfig` or
  `securityModel.existingModelConfig`. The chart cannot see the definition, so it asks this even
  of a definition without a router.
- [Web dashboard](cli.md#web) defaults to `127.0.0.1:8080`. Helm `web.enabled` defaults to false.
  When enabled, the dedicated pod listens only on loopback for port forwarding, without
  a Service, Ingress or gateway route. It uses `--cluster-service` for in-cluster credentials. This mode rejects
  `--context` and `--kubeconfig`. The dashboard has no login. It lists and watches
  kfactory Agents in one namespace (default `kfactory`) and periodically lists Deployments
  and the `kfactory-definition` ConfigMap there. The embedded page consumes `/events`
  (Server-Sent Events). Recent activity is bounded and held in memory. Links open GitHub
  and optionally the configured kagent UI at `/agents/<session-id>/conversation`. The Agent
  link is a fallback when a viewer cannot access a controller-owned session. Set `web.kagentUrl` for Agent and session links.
  The dashboard reads only Kubernetes. The previous `--github-repo`, `web.githubRepo` and
  `web.githubTokenSecret` settings have been removed.
- [Run history](CONTROLLER.md#run-history) uses namespaced `kfactory.dev/v1alpha1`
  `KFactoryRun` objects. Install the shared CRD before upgrading a release. Helm enables
  publication independently of the web pod. Consumers can inspect `kubectl get kfactoryruns`
  or the dashboard Runs tab. The controller alone writes status.
  These summaries cannot authorize actions, and deleting them does not cancel or restart work.
- [Watched repositories](CONTROLLER.md#watched-repositories): one install watches one or more
  repositories of one owner (`github.repositories`, `KFACTORY_REPOS`, `owner/name` separated by
  commas or spaces; the controller and the MCP server read the same list). Each repository has
  its own issues, Agents (`kfactory.dev/repo-key`), definition and commit statuses; the token
  Secrets cover the repositories that pass every App's check. The MCP server serves an Agent only when its issue and
  pull request are in one listed repository, and every call it makes is for that repository.
- [Controller scheduling](CONTROLLER.md) allows 1 to 16 issue workers per pass
  (`controller.issueWorkers`, `KFACTORY_ISSUE_WORKERS`, default 1).

## 1. Build or reuse

| Part | Choice | Why |
|---|---|---|
| Orchestration (issue to merge) | **Ours**: one controller, state on Agents and on GitHub | Nothing found runs on kagent with agents that hold no token |
| Agent tools and scope | **Ours**: one MCP server behind agentgateway | Stock GitHub MCP servers cannot be held to one issue or pull request |
| Writing the commit | **GitHub's API** (GraphQL `createCommitOnBranch` for submissions, REST Git data for conflict resolutions), called by our server | No Git protocol in the sandbox, no `git` binary in the server image |
| Enforcing the merge gate | **GitHub branch protection**: required status checks and one approval | GitHub refuses a merge that does not meet them; we do not re-implement that |
| Does the change fix the advisory? | Security reviewers inspect the checkout and authoritative sources | Every security reviewer must attest to the same advisory on this head |
| Scanners in CI | **Off-the-shelf** tools in the workflow of the demo repository, which is a separate repository (dependency, secret, static analysis, manifest policy) | Required checks the agents cannot edit |
| Human approval of protected paths | **GitHub CODEOWNERS** in the demo repository, as a second lock next to our policy file | Native |

Not adopted: another orchestrator (Kelos, OpenHands, GitHub agentic workflows), because each
gives the agent a credential or does not run on kagent.

## 2. Target stack

kagent OSS `main` at commit `0295692721c1` or later (the first with the workspace `depth` field; no
release has it yet), Agent Substrate OSS `v1.1.0` (the version that kagent commit pins),
agentgateway OSS, the `claude` harness, API group `api.kagent.dev/v1alpha3`. Go 1.27: one
binary, `kfactory`, in one image, built by the root `Dockerfile` on a distroless base. One install
watches one or more GitHub repositories (`owner/name`) of one owner.

## 3. Files and who owns them

```
main.go                              CLI dispatch for workloads, repository tools, web, llm and version
guide.go, sources_gen.go             kfactory llm and the embedded documents it serves (go generate .)
internal/controller/                 the reconciler (kfactory controller)
internal/merge/                      the merge step
internal/policy/                     route rules and the Security patch check (no I/O of its own)
internal/definition/                 the definition loader; starter/ is the starter that kfactory init writes
internal/server/                     the MCP server and the /author/change endpoint (kfactory mcp-server);
                                     submit.sh, the helper the author runs in its sandbox, embedded and served by it
internal/writepath/                  turns a submitted change into a commit through GitHub's API
internal/validate/                   the check of a repository's .kfactory/ files (kfactory validate [--hints] [root])
internal/configcmd/                  kfactory config resolve [root]
internal/blueprint/                  kfactory blueprint: review planned issues locally and send them through gh
internal/dependency/                 dependency cycles in blueprints and feature plans
internal/onboard/                    kfactory setup, init, doctor, plan and onboard
internal/catalog/                    the llms.txt index reader; generate/ writes sources_gen.go
internal/runs/                       shared KFactoryRun API and paged reads
internal/web/                        read-only browser dashboard (kfactory web)
internal/cluster/                    reads and watches the cluster and parses it into the model kfactory web shows
internal/charttest/                  the chart test (helm template and helm lint)
internal/testdata/                   fixtures several packages share: golden/, and demo-repo/.kfactory/, the
                                     definition of the demo repository (a separate repository)
Dockerfile                           the one image; a repository's CI runs it as `validate /repo`
chart/kfactory/                      Chart.yaml, values.yaml, templates/, README.md
chart/kfactory-platform/             Argo CD Applications that register repositories, one namespace each
scripts/                             install.sh, e2e.sh, release.sh, checksums.sh
tooling/                             build.sh and the Dockerfile of the tooling images
skills/                              skills for an agent setting up a repository
docs/                                this contract, cli.md and the other reference documents
site/                                the documentation site (Hugo)
AGENTS.md                            how to work on the repository: checks, commit messages, releasing
```

Each unknown sits behind one package so that a wrong assumption changes one place: the write path
in `internal/writepath` and `submit.sh`, the merge in `internal/merge`, kagent's API in the kagent
client of `internal/controller`.

Function names in this contract (`policy.classify`, `merge.decide`, `definition.load`, ...) name
the function of that package; the Go spelling and types are in the package.

Tests: Go's standard `testing` package, next to the code of each package. From the repository
root: `go test ./...`. Each package is tested the same way:
the package configured with its environment set, in-memory fakes for
Kubernetes, GitHub and kagent, a clock moved by hand.

## 4. Roles

The starter's roles (the files `kfactory init` writes) are `spec-gate`, `author`, `router`,
`acceptance-tester` and `security`.
The router uses `model: security` unless a step override or platform template supplies its model.
A definition may omit routing for policy alone.

| Kind (`kfactory.dev/kind`) | Agent name (`<role>` is `kfactory.dev/role`) | Lifetime | Workspace | RemoteMCPServer |
|---|---|---|---|---|
| `gate` | `<role>-<repo>-<issue>` | one Agent per issue; each turn on the same session (a retry opens a new one) | default branch head when the Agent is made, depth 1 | `kfactory-author`, or `kfactory-gate` with a gate App (section 11) |
| `author` | `<role>-<repo>-<issue>` | one Agent per issue, recreated for the next revision after a base conflict resolution | round 1: default branch head when the Agent is made, depth 1. A new session in round 2 or later: the head of `kfactory/issue-<n>`, depth 1 | `kfactory-author` |
| `router` | `<role>-<repo>-<pr>-<sha7>` | new Agent per pull request head | none | `kfactory-review` |
| `reviewer` | `<role>-<repo>-<pr>-<sha7>` | new Agent per pull request head, one per role of the `review` stage | head, deep enough for the merge base | `kfactory-review` |

By default each Agent gets `spec.template.inline` from its role file (the
prompt, the ModelConfig its `model` names, the RemoteMCPServer of its kind). Agent names are at most 63 characters.
If the repository name needs normalization or truncation, its segment ends with the first six
hex digits of the SHA-256 hash of `owner/name`.
Section 13 describes platform AgentTemplate references.
Default Harness name: `kfactory`. Inline ModelConfigs: `kfactory-model` (`model: default`) and
`kfactory-security-model` (`model: security`; may point at a different model; defaults to the same).
The install may name existing ModelConfigs in their place (`KFACTORY_MODEL_CONFIG`,
`KFACTORY_SECURITY_MODEL_CONFIG`; section 13).
The install's step models (section 13) replace both for the steps they name, and the Harness
when they name one.

The `checks` stage waits for the required checks. The `acceptance-tester` runs
afterwards as a reviewer in a separate per-head Agent sandbox. It compares the
checkout to the head from `get_pr`, creates a detached scratch worktree, writes
and runs its own tests there and, when feasible, repeats a bug probe at the
merge base. It reports commands, inputs, expected and actual outcomes and limits
through `post_review`. Its prompt requires `changes` when independent verification
is blocked. Execution evidence is agent-reported. The server enforces reviewer
permissions and head identity. The acceptance tester has no author write path.

The optional local Harness name `KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME` (chart value
`acceptanceTesterHarness`) overrides the installation Harness only for kind `reviewer`
with role `acceptance-tester`. Empty inherits the usual Harness. A nonempty name must
be a DNS subdomain. The Harness must supply Git worktrees, a writable sandbox
and the project's offline build and test dependencies.

## 5. Labels and annotations on Agents

Labels: `app.kubernetes.io/name=kfactory`, `kfactory.dev/role` (the role name),
`kfactory.dev/kind` (`gate`, `author`, `router` or `reviewer`; an Agent without it is not
handled by the controller and is denied every tool), `kfactory.dev/repo-key` (first 12 hex digits of the SHA-256 hash of `owner/name`),
`kfactory.dev/issue` (number), `kfactory.dev/pr-number` (when there is one),
`kfactory.dev/head` (40 hex; kinds `router` and `reviewer` only), `kfactory.dev/session-id`.

Annotations: `kfactory.dev/issue-ref` (`owner/name#n`), `kfactory.dev/pull-request`
(`owner/name#n`), `kfactory.dev/branch`, `kfactory.dev/merge-base` (reviewers), `kfactory.dev/phase`,
`kfactory.dev/attempt`, `kfactory.dev/task-id`, `kfactory.dev/phase-since`,
`kfactory.dev/retry-after`, `kfactory.dev/last-error`, `kfactory.dev/round` (author: the round
its current or last turn belongs to), `kfactory.dev/turn-for` (kinds `gate` and `author`: what
the current turn answers: `issue`, a comment id, `edit-<hash>`, `round-<n>` or
`resolve-<n>-<headSHA>-<baseSHA>`; lets a restarted controller see the turn was sent), `kfactory.dev/turn-queued` (when that turn was recorded; a decline comment
counts only if made after it), `kfactory.dev/issue-hash` (kind `gate`: the SHA-256 of the issue's
title, a NUL and its body, as they were when the turn was queued), `kfactory.dev/base` (every Agent
of a sub-issue: its feature branch, `kfactory/issue-<parent>`), `kfactory.dev/feature` (`true` on every
Agent of a parent built from its sub-issues), `kfactory.dev/definition` (the default branch sha of the
definition the Agent was made from, or `unknown`).

Per-Agent phases: `Pending`, `Ready`, `SessionOpen`, `TurnSent`, then `Idle` for the
kinds `gate` and `author` (waiting for the next turn) or `Done` for `router` and `reviewer`, or
`Failed`.

The MCP server serves a session only if its Agent carries the session-id label.
A retry replaces the label.

## 6. State on GitHub

Label names come from the definition's `labels` (defaults shown). Issue labels: `kfactory`
(`trigger`; applied by a person), `kfactory:needs-info` (`needsInfo`), `kfactory:ready`
(`ready`), `kfactory:needs-human` (`needsHuman`); with no `gate` stage the needs-info and ready
labels are not used.

Branch: `kfactory/issue-<n>`. Pull request: draft, body ends with `Closes #<n>`.

Commit message trailer on every commit the server makes: `Kfactory-Round: <n>`. The round of a pull
request is the newest trailer among its commits.

A feature branch (section 7) is `kfactory/issue-<parent>`. The pull requests of the sub-issues have it as
their base. Its own pull request is titled as the parent, lists the sub-issues as plain links, carries the
marker `<!-- kfactory:feature-head <sha> -->` on a line of its own and ends with `Closes #<parent>`.
`<sha>` is the branch's head when it was opened: only later commits count for the round, as
one that a person merged by hand can carry a sub-issue's trailer. The write path refuses a
description that contains `<!-- kfactory:`.

Commit status contexts on the pull request head, except `kfactory/definition` (state `success`
or `failure`; `pending` while running):

| Context | Set by | Token | `description` |
|---|---|---|---|
| `kfactory/route` | server, on `set_route`; with no `route` stage, the controller (the rule floor) | reviewer; merger when set by the controller | `class=<low\|security-patch\|normal\|sensitive>` |
| `kfactory/<role>`, one per reviewer of the `review` stage (default `kfactory/acceptance-tester`, `kfactory/security`) | server, on `post_review` | reviewer | `pass` or `changes` (state `success` / `failure`) |
| `kfactory/decision` | controller | merger | `ready: <class>, <human\|automatic\|automatic (shadow)>` or the first thing missing; after a failed delivery, what failed (`automatic merge refused, a person merges: …`, `automatic merge interrupted, a person merges`, `review request rejected (422): …`) |
| `kfactory/definition`, on the default branch head | controller | merger | `valid: repository`, or the error message (state `failure`; without `.kfactory/factory.yaml`: `.kfactory/factory.yaml: missing; run kfactory init to create the definition`) |
| CI contexts | the repository's workflow | Actions | named in the definition: `checks.required` (default `ci`, `security-scan`) |

A push makes a new head with no statuses; nothing carries over.

For each required name the controller reads every page of the latest check runs and commit
status history. It takes the newest status per context. A failure takes precedence over
pending, which takes precedence over success, which takes precedence over skipped. A `neutral`
check run counts as success: the check ran and chose that result. A `skipped` one never ran and
never counts as passed. The name is skipped only when no other run or status of it gave a
result. While the check suite of a skipped run is not `completed` (a re-run, for example), the
name counts as pending.
For factory contexts in the table it checks the status creator against the installed App's
bot login. A check run cannot supply a factory status. A conflicting run or unexpected
creator blocks the decision. External CI producers are configured through GitHub
branch protection.

A passing reviewer status also requires exactly one matching `COMMENTED` review on this head
by the installed and configured reviewer bot, with the role's `pass` marker. On inconsistent
evidence the controller logs the error and retries the read before posting `kfactory/decision`.

Two more comments carry state: the author's decline, on the
pull request, `**kfactory author: no change in round <N>**`, a blank line and the reason (server,
author token); and on each hand-off to a person, on the pull request when one is open, else on
the issue, `**kfactory: with a person**`, a blank line and the reason, once per hand-off
(controller, author token). On the parent of a feature,
`**kfactory: a sub-issue is with a person**` names a sub-issue that went to a person and what waits for
it, once per hand-off (controller, author token). `**kfactory: built from its sub-issues**` marks a parent
before its feature branch is made (controller, author token).

## 7. The issue-level flow the controller derives

No ledger: each poll the controller reads the issue, its pull request, the statuses of its head
and its own Agents, and takes at most one step per issue. Decide the step in one pure function
(`next_step(view) -> Step`) so it can be unit-tested without fakes.

Labels, checks and limits are the definition's (`labels`, `checks`, `limits`; defaults in
section 6 and 13). An issue with the `needsHuman` label waits, except that an unfinished delivery of a
published decision is completed while the `trigger` label is there. While the definition is invalid,
no new issue starts. A final `kfactory/decision` ends work on that head.

With `startApproval: codeowners` the `trigger` label counts only while the start is approved; otherwise the
issue waits (`NeedsApproval`) and starts no further step, except an unfinished delivery. It is approved when:

- the newest `labeled` event of the trigger label is by a user, not an App, whom `CODEOWNERS` at the default
  branch head names for any path and who has `write` or `admin` permission. The file is the first of
  `.github/CODEOWNERS`, `CODEOWNERS` and `docs/CODEOWNERS`. Teams and email addresses do not count;
- nobody else changed the title (`renamed` event) or the body (GraphQL `lastEditedAt`, `editor`) at or after
  that event.

For a sub-issue of a feature the parent's label counts, and a sub-issue that anyone but a code owner wrote after
it is not approved. Applying the label again approves the text as it is then. A turn already started
ends as usual.

1. `gate` stage present, issue open, `trigger` label, no `ready`, no pull request: gate turn
   (once per issue and once per newer comment by a person). With `needsInfo` and a comment by
   a person newer than the gate's last questions or acceptance criteria: gate turn (the
   controller removes `needsInfo` first). Every other comment of an App is ignored, the author
   App's own hand-offs included: it is no reply and does not hide one (if GitHub gives no
   `app_slug` for the author App or the gate App, questions or criteria by any bot count). A turn
   for a comment waits until that comment is `limits.replyWaitSeconds` old (by its
   `created_at`), so that the person can add further comments; a newer comment restarts the
   wait. A person's comment counts when they opened the issue, when its `author_association` is
   `OWNER`, `MEMBER` or `COLLABORATOR`, when the repository is private, or when
   `GET /repos/{owner}/{repo}/collaborators/{login}/permission` gives `admin`, `write` or the role `triage`. Any
   other comment is ignored: it starts no turn, does not restart the wait and does not hide an answer.
   An edit answers too: with `needsInfo`, no newer reply, and a title or body whose hash
   is not the gate Agent's `kfactory.dev/issue-hash`, the gate gets a turn `edit-<first 12 of
   the hash>` once the issue's `updated_at` is `limits.replyWaitSeconds` old. A reply goes
   first. An Agent without the annotation (an older release) never gets that turn, and after
   `ready` an edit starts nothing. No `gate` stage: go to 2 with the `trigger` label alone.
2. `ready` (or no `gate` stage), no pull request: author turn, round 1.
3. Pull request head without `kfactory/route`: the `route` stage's router Agent for that head; no
   `route` stage: the controller sets `kfactory/route` to the rule floor of `policy.classify`.
4. Route set: wait for the `checks.required` contexts. A failed check or a pending check at the
   checks deadline requests another author round. If a required context never appeared
   by `limits.checksTimeoutSeconds` after `kfactory/route`, hand off to a person instead of
   requesting a round for that absence. A skipped required context also hands off to a person
   and requests no round by itself. That waits until every other required context has its
   result, or for the deadline, and a failure still requests a round first. So a required job
   must not be conditional (`if:`, or `needs:` on a job that is not itself required), and must run on draft
   pull requests, which is what the factory opens.
5. Checks green: one Agent per reviewer of the `review` stage for that head (all at once). No
   reviewers: go to 7.
6. Any verdict `changes` starts the next author round. After all reviews pass, the controller
   also starts a revision for any inline security finding on this head. Missing or conflicting
   advisory evidence alone leaves the merge to a person. Round limit `limits.rounds` (default
   3): when the limit is reached, go to 7 with a hand-off to a person.
   In round 2 or later the author may answer with `decline` instead of a commit: go to 7 with a
   hand-off ("the author declined round <N>"); no further round.
7. Every reviewer of the `review` stage at `pass`, the limit reached, or a decline: take the
   decision of `merge.decide(...)`, write the proof bundle comment, take the pull request out
   of draft and on a hand-off post the `**kfactory: with a person**` comment. Publish
   `kfactory/decision` with the decision state and a temporary description prefix
   `[review #<PR>] `, `[handoff #<PR>] ` or `[merge #<PR>] `. For a hand-off add `needsHuman`.
   Request a review from the person who applied the trigger label, or on the automatic
   route run `merge.execute(...)`. Clear the prefix when done. A subsequent pass for the
   same open pull request and head completes an unfinished hand-off or review request.
   Skip the request when the labeler has an outstanding request or reviewed this head.
   Record a rejected request (422) on `kfactory/decision`. If an automatic attempt was interrupted
   and the pull request is still open, ask a person to finish it. Never replay approval
   or merge. A closed pull request goes straight to cleanup even if a prefix remains.
8. Pull request merged or closed, or issue closed: delete every Agent of the issue, sessions
   first.

An Agent that is `Failed` (its attempts used up, or not Ready in time) also hands the issue to a
person: the hand-off comment, then `needsHuman`. To retry the step, a person deletes that Agent and
then removes the label: the controller creates the Agent again for the same turn or head, with all its
attempts. Removing the label alone puts it straight back.

kagent's `CreateSession` returns the same session for the same request id. The controller's
request id is `kfactory-<agent>-<agent uid>-<turn>-a<attempt>`, so an Agent deleted and created
again under the same name (a person retrying a failed step) opens new sessions on its new
template and model, never the sessions of the Agent it replaces.

Per-head Agents of a head the pull request moved away from are deleted. A send
while a turn is active is refused by kagent: the controller never sends a turn to a session
whose Agent is in `TurnSent`. If a send is refused anyway (reason `KAGENT_TURN_ACTIVE`, for
example when the `TurnSent` patch of an accepted send was lost), the Agent stays in `SessionOpen`
with an error annotation starting `waiting: `, and the controller sends again to the same session
on later passes, up to the turn's time limit. Before every send it checks GitHub for the turn's
effect, so a turn that was accepted and has done its work is not sent a second time.

An attempt fails when the turn ended without its effect on GitHub, when it did not end within the
turn's time limit, or on a definite error (a 4xx answer other than the ones below). A transient
error of kagent, GitHub or Kubernetes fails no attempt: no connection or no answer in time, HTTP
408, 429 or 5xx (for kagent also the gRPC statuses that stand for those and JSON-RPC's internal
error), or a 403 of GitHub's that is a rate limit. The exception is a send that kagent answers with
a JSON-RPC error (unless with HTTP 429 or 503): the turn may have started, so it fails the attempt
rather than being sent on every pass. After a transient error the Agent keeps its phase, session, task
and attempt, its error annotation starts with `waiting: ` followed by the error, and a later pass
takes the same step again. This lasts until the Agent has been in its phase for the turn's time
limit (in `Ready`, counted from `retry-after`); an outage longer than that fails the attempt. As
for any failed attempt, GitHub is asked first, and a turn whose effect is there has succeeded. If
GitHub gives a transient error to that check on the last attempt, the Agent becomes `Failed` only
after a second time limit. `Pending` has only its own limit, the Agent's Ready time limit.

The automatic route is off unless the class is listed in `KFACTORY_AUTO_CLASSES` (default
empty). When a class would merge automatically but is not listed, the `kfactory/decision` description says
`automatic (shadow)` and a person merges. Any class can be listed. A change to `.kfactory/**`, one with
more files than GitHub lists (3000), or one with incomplete patches is `human` whatever is listed. Patches
are incomplete when a file has none (binary, very large, a plain rename), when one does not match its
line counts, or when they exceed 64 KiB together. The floor is then at least `normal`, with or without a
router. Merges into a feature branch are not held back; its final pull request is.

### Feature branches

Active only with `KFACTORY_FEATURES_ENABLED` and `features` in the definition. Without either, no
sub-issue is read and nothing below applies.

A person labels the parent. A labelled issue with sub-issues is a feature when a sub-issue is open
or `kfactory/issue-<parent>` was started or merged into. It is an ordinary issue when its own author
turn or pull request came first, or when every sub-issue was closed or unlinked before that. The
open sub-issues are handled as if they were labelled, so removing the parent's label pauses all of
them. A sub-issue labelled itself is ordinary while its parent is not, unless its open pull request
goes into a feature branch: then it waits. A feature that cannot be read is left out of the pass
with its sub-issues and tried again after 1 second, doubling up to 5 minutes; other issues go on.

`planFeature` (pure, beside `nextStep`) evaluates the sub-issues on each pass:

- **Done**: the pull request is merged into the feature branch, by the controller or a person, or
  the issue was closed as completed. **Left out**: closed as not planned or as a duplicate.
- **Blocked**: an issue it is blocked by is not done. An issue outside the plan counts as done once
  closed.
- **In work**: it has an author Agent or an open pull request, and is not with a person. At most
  `features.parallel` are; free places go by issue number.
- **Invalid**, to a person with the reason, and no further turn of a gate or first turn of an author
  starts: a cycle, a sub-issue with sub-issues, a sub-issue or a blocking issue in another
  repository, one blocked by its parent, or one blocked by an issue that was left out.

The gates of the parent and of every sub-issue run at once. Steps 1 to 8 then apply, with these
differences:

1. The parent, once ready, gets the branch at the default branch's head and no author turn. It waits
   (`WaitingForSubIssues`) until no sub-issue remains. Then the controller opens the feature
   branch's draft pull request, which goes through steps 3 to 8. If nothing was merged, or the
   branch has no commit of its own, a person takes the parent. A sub-issue added later is
   not built, and a person merges.
2. A sub-issue's first author turn waits for the parent and the branch (`WaitingForParent`), for the
   issues it is blocked by (`WaitingForDependencies`) and for a free place (`WaitingForSlot`). Its
   gate and author start from the feature branch's head, or the default branch's while there is
   none.
3. A sub-issue is merged by `merge.decide_feature` (section 9). GitHub closes issues only from the
   default branch, so the controller closes it as completed and deletes its Agents.
4. A sub-issue moved to another parent while its pull request is open goes to a person: the pull request
   still goes into the first parent's branch. A sub-issue with a person stops only what is blocked by it. The parent gets one comment. Reviews
   are requested from the person who labelled the parent.
5. Before the route of each head of the feature's pull request, the default branch is merged in when
   the head is behind it, or a conflict round starts. After the reviews a conflict starts a round
   also when a person will merge; a branch that is only behind is then left alone.
6. The class of the feature's pull request is the stricter of its route and the highest class among
   the pull requests merged into the feature branch, by their `kfactory/route` (by the factory's
   Apps; without a readable one, normal). Unlinking or reopening a sub-issue does not change it.
   For one that was itself a feature's, what was merged into its branch counts too.
   `low` and `security-patch` rank the same, and there the route's own class stays.

Two rules hold for every pull request from `kfactory/issue-<n>`, with the setting off too. They are read
from GitHub's pull requests, events and comments, not from links, labels, Agents or the pull request's text:

- **One base.** A status names a commit and a review a pull request, not the base it was made against. So a
  pull request goes to a person when its base was ever changed (the issue events `base_ref_changed` and
  `automatic_base_change_succeeded`), or when an earlier one from the same branch had another base or a
  changed one. A new commit does not lift this. The base is read again right before every merge.
- **All that is in it.** If pull requests from other `kfactory/issue-<n>` branches were merged into the
  branch, or the issue carries the comment below, it is a feature's pull request and has the class of difference 6. A person merges it when the
  factory did not open it or a linked sub-issue is not done. The factory opened it when its creator is
  the author App and its text has the marker: the marker alone can be written by anyone.

If one of these cannot be read, the step fails and is tried again.

The comment `**kfactory: built from its sub-issues**` is posted before the branch is made and makes a
parent a feature for good. If all its sub-issues are unlinked before its pull request is open, it goes
to a person. If the setting is switched off, it waits. Neither makes it an ordinary issue. With no `gate` stage the
parent's acceptance criteria are posted at the same time.

When a parent is closed, the Agents of its sub-issues are deleted.

## 8. `internal/policy` (pure, no network, no files)

Field names are those of the JSON the definition is published as (section 13); the Go types are
in the package.

```
classes   low, security-patch, normal, sensitive
rank      low 0, security-patch 0, normal 1, sensitive 2   (higher is stricter)

load(text, parse) -> policy
    Parses .kfactory/policy.yaml with parse(text) (the definition package hands in its YAML
    parser; an empty document means every default) and fills defaults; ".kfactory/**" is always
    added to protected_paths. Fails with a readable message.

classify(policy, files) -> {floor: <class>, reasons: [string],
                            security_patch_candidate: bool}
    files: [{path, status (added|modified|removed|renamed), additions, deletions}].
    floor is the least strict class the rules allow for this diff.

accept_route(floor, proposed) -> {class, accepted: bool, reason}
    The router may only tighten. A proposal less strict than the floor is not accepted; the
    result then carries the floor. "security-patch" is accepted only when the floor's
    security_patch_candidate is true.
```

Policy file, read from the default branch only (`.kfactory/policy.yaml`, YAML, optional; loaded
through `internal/definition` as part of the definition). Every key may be left out; the defaults are:

```yaml
protected_paths: []
sensitive_paths: []
dependency_manifests: []
low: {max_files: 5, max_lines: 80, paths: ["docs/**", "**/*.md", "tests/**"], bugfix_needs_test: true,
      test_paths: ["tests/**"]}
```

`.kfactory/**` is always a protected path, even when `protected_paths` leaves it out.

An empty diff is normal. Protected or sensitive matches always force sensitive.
An explicitly listed manifest modified alone (or a listed, modified Go module pair)
forces a security-patch candidate. Other listed manifest changes force sensitive.

For remaining changes, the router floor is low within both size limits and normal
otherwise. A low floor with only modified files permits a security-patch proposal in
any ecosystem. The router checks actual effects and relevant tests for fixes when
`bugfix_needs_test` is true. Without a router, a small diff needs all paths in
`low.paths`, a `low.test_paths` match or `bugfix_needs_test: false` for low.

For routers, `get_pr.changed_files[]` includes `patch` (64 KiB total, omitted content
represented by an empty string) and `previous_path` on renames. `policy_floor` includes
`bugfix_needs_test` and `patches_complete`. Missing patches, zero changed lines or
line counts inconsistent with the patch require at least normal. So does an added patch
line that silences a finding: `nosec`, `nolint`, `nosemgrep`, `nosonar`, `noqa` (whole words),
`eslint-disable`, `@SuppressWarnings`, `tfsec:`/`trivy:`/`kics:`/`checkov:` `ignore` or `skip`,
`gitleaks:allow` or `pragma: allowlist secret`, case ignored. This holds without a router too,
for each file whose patch GitHub returns. The server repeats
the evidence check on `set_route`. An ineligible security-patch proposal on a low
floor returns a correctable error without recording low. Local plans report only
the file-based floor.

Who fetches what: the controller loads the policy with the definition and publishes it; the
server takes it from the published definition (section 10) and fetches the file list for
`set_route`; with no `route` stage the controller fetches the file list and classifies it
itself.

For a `security-patch`, each current security reviewer must provide `verified_patch`
in its one passing review on this head. Only reviews by the configured reviewer App
count. Reviewers independently check the issue, full diff, dependency resolution,
lock data and authoritative sources. They must establish that the base is affected
and the isolated update fixes it, including any release line or backport details.
They omit the attestation if the evidence is inconclusive or conflicting.

The controller requires complete attestations naming the same advisory. Sources
and explanations can differ. The controller does no advisory lookups or version
comparisons. Missing evidence or disagreement requires a person. The proof bundle
records the result and links to the reviews. Shadow mode uses the same policy.

## 9. `internal/merge`

```
decide(view, auto_classes) -> {route: "human" | "automatic" | "automatic (shadow)", ready: bool,
                               reasons: [string]}
    Pure. view: {class, head, statuses: {context: state}, required: [contexts],
    verdicts: {role: "pass" | "changes" | null}, security_reviewers: [role], rounds,
    max_rounds, behind: bool, security_patch: {ok, reasons} | null, security_findings: int,
    person_only: string}.
    verdicts has one entry per reviewer of the definition's review stage (possibly none);
    security_reviewers names those with security: true; max_rounds is the definition's
    limits.rounds.
    ready: every required context success and every verdict pass.
    person_only: why a person merges whatever the class, "" for none. The controller sets it when a
    normal or sensitive head changes .kfactory/** or has more files than GitHub lists.
    automatic for every class when ready, at least one security reviewer, not behind, no security
    finding, rounds <= max_rounds, person_only empty, and for security-patch the check ok. A
    class that qualifies but is not in auto_classes gives "automatic (shadow)".

decide_feature(view) -> as decide
    For a sub-issue's pull request into its feature branch. Every class is automatic, whatever auto_classes
    says, and there is no shadow route. ready, a security reviewer, not behind, no security
    finding and rounds <= max_rounds are asked for as in decide; person_only and the security patch check are not.

execute(github, repo, number, head, commit) -> {merged: bool, status, message}
    Approves the pull request and squash-merges it with the merger token, passing `sha=head` so
    GitHub refuses if the head moved. The squash commit is `<pull request title> (#<n>)` and
    `Issue: #<n>` (for a sub-issue also `Part of: #<parent>`), without the round trailers GitHub's own message would quote. github is a function (method, path, body) -> (status, JSON).
    Never retries a refusal.
```

When only base drift blocks automatic merge, the controller reads the current PR. A null
`mergeable` waits for GitHub. True calls `PUT /repos/{repo}/pulls/{n}/update-branch` with
`expected_head_sha` without spending a round. False queues a conflict resolution turn
within `limits.rounds`. A decline or exhausted budget hands off to a person. Both kinds of
update restart at step 3 on the new head. Human and shadow routes leave updates to a person,
except that a feature's own pull request gets the conflict round on every route.

Merges into feature branches happen one at a time. Right before one, the controller reads the pull
request and the comparison again and merges nothing that moved or fell behind.

## 10. The MCP server

One server, two gateway routes to it, three with a gate App. The gateway adds a different token header on each:

| Route | Header the gateway adds | Kinds served | RemoteMCPServer |
|---|---|---|---|
| `/author/mcp`, `/author/change`, `/author/submit.sh` | `x-github-author-token` | `gate`, `author` | `kfactory-author` |
| `/review/mcp` | `x-github-review-token` | `router`, `reviewer` | `kfactory-review` |
| `/gate/mcp` (only with a gate App) | `x-github-gate-token` | `gate` | `kfactory-gate` |

The controller sets no `spec.egressPolicyRefs`. For the reviewed kagent build, the
checkout grant applies only during preparation. Live inline Agents share a gateway origin
and use their configured model and runtime origins. Tool permissions apply within the
gateway origin. See [sandbox egress by step](../site/content/docs/operations/network-isolation.md#sandbox-egress-by-step).

The chart's optional `networkPolicy.enabled` restricts MCP ingress to same-namespace
`networkPolicy.gatewayPodLabels` on TCP 3000. With that policy enabled,
`networkPolicy.workerEgress.enabled` selects workers by `networkPolicy.workerEgress.podLabels`
and allows the local gateway on TCP `gateway.port` plus `networkPolicy.workerEgress.extraRules`.
Both switches default to false. Each enabled selector requires a nonempty label map.
See [network isolation](../chart/kfactory/README.md#network-isolation) for enforcement limits.

The server verifies the Actor JWT itself (audience `kfactory-mcp`), maps
its subject to the Agent with that session-id label, and reads the kind (`kfactory.dev/kind`) and
the role name (`kfactory.dev/role`) from the Agent. A tool called by a kind that does not own it
is denied, whatever route it came in on; an Agent without a kind label is denied every tool. No
tool takes a repository, issue or pull request argument. The server never returns or logs
headers or tokens.

Labels, the review stage and the route policy come from the definition (section 13), which the
server reads from the ConfigMap `kfactory-definition` (the key of the caller's repository,
`<owner>.<name>.json`, read with `definition.loads`) with every Agent resync; it reads no rule from the repository. While that ConfigMap is absent or
invalid for the caller's repository, every tool and the write path answer "the factory definition is not loaded yet" (`503`
on HTTP); there are no built-in rules to fall back to.

| Tool | Kind | Arguments | Effect |
|---|---|---|---|
| `get_issue` | gate | none | title, body, author, labels, comments (capped), the issue template's fields, `issue_spec` (the definition's issue spec, or null) and `issue_spec_commit` (the commit it was read at, or null), and `parent` or `sub_issues` (below) |
| `ask` | gate | `questions: str` | comment headed `**kfactory spec gate: questions**`, label `labels.needsInfo`; once per gate turn: refused, posting nothing, while a gate comment (questions or `Acceptance criteria`) by the author App or the gate App has no comment by a person after it (its missing label is added then). In a turn for an edited issue (below) older gate comments do not count. With an issue spec the comment ends with `Checked against the issue spec at <sha7>.` |
| `accept` | gate | `summary: str`, `acceptance_criteria: str` | comment headed `Acceptance criteria`, label `labels.ready`; once per gate turn, as `ask` (one of the two per turn), with the same last line |
| `get_task` | author | none | issue, accepted criteria (always from the "Acceptance criteria" comment of the author App or the gate App; null until it exists), `branch`, `base_branch`, `round`, `pull_request` or null, protected paths, how to submit, when to decline, and `parent` for a sub-issue |
| `get_feedback` | author | none | for the current head: failed checks (name, summary, log tail capped; for a GitHub Actions job whose check run has no output, the summary names its failed steps and the log tail is its log up to the last `##[error]` line, read with the author App's Actions read; refused or failed, the check keeps empty fields) and each review of a role in the current `review` stage (profile, verdict, body, inline comments) |
| `resolve_base` | author | `resolutions: object` | Conflict rounds only. Map each path in `get_feedback.base_conflicts.files` to its full merged text. Returns `commit` and `round`. |
| `decline` | author | `reason: str` | rounds 2 and later only: pull request comment `**kfactory author: no change in round <N>**`, a blank line, the reason (at most 2000 characters); once per round |
| `get_pr` | router, reviewer | none | Returns PR metadata, changed files, commentable lines, review scope, previous comments, issue, accepted criteria and role. The router also receives the policy floor, patches and previous paths. Security reviewers receive `security_patch` for their head. Adds `parent` or `sub_issues` (below). |
| `set_route` | router | `route_class: str`, `reasons: str` | `policy.accept_route` with the definition's policy; sets `kfactory/route`; one per head |
| `read_security_source` | current security reviewer | `url: str` | Anonymous HTTPS GET of a public record. Returns `url` and `untrusted_record`. |
| `post_review` | reviewer | `body: str`, `verdict: "pass" \| "changes"`, `comments`, optional `verified_patch` | Posts a COMMENT review and sets `kfactory/<role>`; one per head and role; refused for a role not in the current `review` stage |

Each inline comment needs a path, body and line on the new side of the diff. Use an integer
for `line`. Decimal strings and numbers such as `"12"` and `12.0` also work when the value is
a whole number in the signed 64-bit range. Invalid comments reject the entire review.

**The issue spec.** `issue_spec` is the only text in a tool result that holds rules. It comes from
the definition (section 13), so from the default branch. The server, not the model, writes the
line `Checked against the issue spec at <sha7>.`; it leaves out ` at <sha7>` when the
definition names no commit.

**A turn for an edited issue.** The controller queues it with a `kfactory.dev/turn-for` that starts
with `edit-`. No person commented, so the server ignores gate comments created before that turn's
`kfactory.dev/turn-queued`. A gate comment made since still counts, so a repeated turn posts
nothing twice. `ask` and `accept` first read the Agents again (at most once a second), because
the annotations change just before the turn starts.

**The base branch and the family of an issue.** The base of the write path, `get_task`, `get_feedback`,
`resolve_base` and `decline` is the default branch, unless the calling Agent has the annotation
`kfactory.dev/base` with a value that matches `^kfactory/issue-[1-9][0-9]*$` and names another issue.
Any other value is ignored. The Agent is then one of a sub-issue: the base is that feature branch,
and the number in it is the parent. Its tools return `parent`: `{number, title, body,
acceptance_criteria}`, with the criteria from the author App's or the gate App's comment on the parent, or null.
An Agent annotated `kfactory.dev/feature: "true"` works on a parent: `get_issue`, `get_task` and `get_pr` return
`sub_issues`, up to 100 of `{number, title, state, body}` with 2000 characters of each body. All of
it is untrusted text. When GitHub does not answer for them the tool fails, so that an agent never
mistakes a part for a whole issue.

The body of a parent's pull request holds `<!-- kfactory:feature-head <sha> -->`, with the full sha of
the feature branch when the controller opened it. The server counts `Kfactory-Round` trailers only
in the commits after that sha, and takes the assembled pull request as round 1. The sub-issues'
own rounds, which a manual merge can leave in the branch, are not rounds of the parent.
The author cannot write the marker: a description that holds one of the factory's markers is refused.

The server accepts public record URLs on `api.osv.dev/v1/vulns/ID`,
`cveawg.mitre.org/api/cve/ID`, `api.github.com/advisories/GHSA-…` and
`api.github.com/repos/OWNER/REPO/` followed by `releases/tags/TAG` or
`commits/FULL_SHA`. No redirects, query strings, session headers or App credentials.
The limit is 256 KiB of JSON and 15 seconds per request.

The server writes the review header `**kfactory <role> review: <verdict>**`.

Only a `security: true` reviewer passing a `security-patch` head with no inline comments
can supply `verified_patch`. Supply single-line strings for `advisory` (256 bytes),
`affected` and `fix` (2000 bytes each), plus `sources` (1–8 references of up to
1024 bytes each). The server writes
`Verified security patch: ` followed by compact JSON on the second line, before the
blank line and reviewer prose. A plain pass or the same text in prose grants no
verification. For example, a reviewer might submit

```json
{"advisory":"CVE-2099-1234","sources":["https://vendor.example/bulletin/17"],"affected":"The base locks widget 1.0, listed as vulnerable.","fix":"The new lock resolves 1.1, which includes the vendor backport."}
```

### Base conflict resolution

The controller pins the PR head and base branch commit in the author turn. During this
turn `POST /author/change` returns 409. `get_feedback` adds `base_conflicts` with `head`, `base`
and `files`. Each overlapping edit has a path and the text at the common ancestor (null for
two additions), PR head and base. The author resolves every overlapping edit, including
edits to different lines of the same file. Unsupported cases such as modify/delete,
binary conflicts, incomplete trees and changes beyond the limits require a decline.
At most six files are shown, 64 KiB per version and 256 KiB combined. Resolutions are
bounded to 64 KiB each and 256 KiB total, within the write limits.

The server checks the open PR, branch tips and round. It overlays PR-only changes and
the supplied resolutions on the base tree using the normal path restrictions. It creates
a commit with parents [head, base] and a `Kfactory-Round` trailer, rechecks both refs and
advances only the issue branch with `force: false`. Any later revision starts a new author
session on the PR head.

### The write path (`POST /author/change`, kind author only)

The author never calls GitHub. In its sandbox it commits with git, then runs the helper:

```
wget -qO /data/submit.sh --header "Authorization: Bearer kagent-credential-injected" "$KFACTORY_GATEWAY/author/submit.sh" && sh /data/submit.sh "<title>" /data/description.md
```

`submit.sh` needs only `sh`, `git`, `tar`, `base64` and `wget` or `curl`. It compares `HEAD` with the ref
`refs/kfactory/submitted` (the commit last accepted; the workspace's first commit when absent),
and posts a tar (`Content-Type: application/x-tar`), sent as base64 text
(`Content-Transfer-Encoding: base64`) because busybox `wget` cuts a posted file at its first zero
byte. It also sends `X-Kfactory-Status-In-Body: 1`: the server then always answers `200` with
`status=<code>` on the first line and its JSON after it, because busybox `wget` shows no body on
an error status. The tar holds:

```
.kfactory-submit/title          one line
.kfactory-submit/description    Markdown
.kfactory-submit/deleted        paths, one per line
.kfactory-submit/base           "<blob sha>\t<path>" for every changed file that existed before
files/<path>                    the new content of every added or modified file
```

On success it moves `refs/kfactory/submitted` to `HEAD`. Symlinks, submodules and file modes
are not supported in this version: the helper refuses them.

The server (`internal/writepath`) checks the caller is the issue's author session, then: refuses
paths with `..`, absolute paths, `.git/**` and `.github/workflows/**`; caps file count and total
size; creates the branch from the base branch head when it does not exist; for every entry
in `base`, compares the blob sha with the file on the branch head and answers `409` naming the
files that differ (someone else changed them: the author must not overwrite that; see below what
the answer carries); makes one
commit with `createCommitOnBranch` (`expectedHeadOid` = branch head) whose message is the title,
a blank line and `Kfactory-Round: <n>`; opens the draft pull request on round 1. The body is the
description, the line `<!-- kfactory:description <hash> -->` and `Closes #<n>`. A later submit replaces
the body with its description while the hash (of the rest of the body, blank space ignored) still
matches: a body a person edited, or one without the marker, stays. The title stays. When GitHub refuses the
update the submit still succeeds, and the answer has a `"note"` that says so. It answers
`{"commit", "pull_request", "round", "changed", "protected": [paths]}`. `protected` uses the
definition's `protected_paths`, which always hold `.kfactory/**`. When the branch head already
holds every submitted file, no commit is made: the answer is still a success, names the head as
`commit` and has `"changed": false` (`true` otherwise), and `submit.sh` prints
`submit: nothing changed; the branch already has this content` instead of `accepted`.

That conflict `409` answers `{"error", "files": [paths], "branch", "head", "conflicts"}`: `head`
is the commit compared (the base branch's head when the issue branch does not exist yet), and
`conflicts` has, per conflicting file only, `{"path", "state", "sha", "size"}` plus `"content"`
(UTF-8 text) when `state` is `text`. The other states give no content: `deleted` (absent on the
branch), `not-a-file` (a directory or submodule there), `binary` (a NUL byte or not UTF-8),
`too-large` (over 64 KiB), `answer-cap` (the answer already holds 256 KiB of content, or 20 files
were read), `unreadable`. Caps: 64 KiB per file, 256 KiB of content per answer, 20 blobs read.
With `X-Kfactory-Status-In-Body: 1` the JSON on line 2 holds no `content`; after it comes
`kfactory-head <sha>`, then per conflicting file `kfactory-conflict <state> <sha or -> <size or ->`,
the path on its own line, for `text` the content as base64 (76 characters a line), and
`kfactory-end`. `submit.sh` writes each text file to `conflicts/<path>` next to itself
(`/data/conflicts/<path>`), prints one line per file and what to do (merge, commit, run it again),
and records in `<git dir>/kfactory-conflicts` the blob it was shown and the workspace's own blob
of each such path. A later run sends the shown blob as that path's `base` only once the committed
file differs from the refused one (it was merged), and no `base` for a file deleted on the branch
once `HEAD` has moved; it clears the record and `conflicts/` on success. A file shown without
content can only be left out of the change.

The commit GitHub makes has a different sha than the author's local one. That is expected: the
helper tracks what was submitted by its own ref, and the per-file blob check is what keeps the
two in step.

## 11. Credentials

Three GitHub Apps, and an optional fourth for the gate. The controller holds all their keys and mints hourly tokens
into Secrets, patched and never deleted. Each App checks
`GET /repos/{owner}/{repo}/installation` before minting. Only repositories accessible
to every App share the tokens and receive controller passes. No token is minted for
an empty list. Partial coverage is retried after at most 300 seconds plus polling delay.
A failed refresh can reuse prior tokens except for repositories denied with 403, 404 or a
suspended installation.

| Secret | From App | Read by | Permissions |
|---|---|---|---|
| `kfactory-git-read` | author | Substrate, for checkouts | contents read |
| `kfactory-author-token` | author | the gateway, `/author/*` | issues write, contents write, pull requests write, statuses, checks and actions read (actions only when the App has it) |
| `kfactory-review-token` | reviewer | the gateway, `/review/*` | contents read, issues read, pull requests write, statuses write |
| `kfactory-gate-token` (only with a gate App) | gate | the gateway, `/gate/*` | issues write |
| (in memory) | author | the controller, for its own calls: comments, labels, branches and pull requests | issues write, contents write, pull requests write, statuses and checks read |
| (in memory) | merger | the controller, for `kfactory/decision`, `kfactory/definition`, `kfactory/route` without a `route` stage, the approval and the merge | pull requests write, contents write, statuses write |

The gate App (`github.apps.gate`, `KFACTORY_GATE_APP_ID`) puts the gate's comments and labels under
their own name on GitHub. Without it the gate uses the author App, `kfactory-author` and
`/author/mcp`. With it, new gate Agents use `kfactory-gate`; a gate Agent made before the App was
added, or a bound AgentTemplate that names `kfactory-author`, keeps posting as the author App. The
gate's questions and criteria count from both Apps, so issues in flight carry on. The controller
still posts its own comments, the criteria of a definition without a `gate` stage included, as the
author App.

## 12. Rules for everyone writing files here

They are in `AGENTS.md` at the root: the checks to run, commit messages, and what must not be in
the repository. Claims in comments and READMEs say what is tested and what is not. Do not add
features, endpoints, versions or back-compat paths that are not in this contract.

## 13. The definition in the repository

This section is the reference for the definition. What the factory does (labels, stages, roles, prompts, checks, limits, route policy) is
read from YAML files in each watched repository. What it may do (which token a role gets, the write
path's checks, the merge step, `merge.autoClasses`, attempts and turn time limits) stays in the
install.

### Files

All under `.kfactory/` on the **default branch**. Never read from a pull request's head: an author
could otherwise rewrite its own reviewer. `.kfactory/**` is always a protected path, whatever
`policy.yaml` says.

```
.kfactory/factory.yaml        version, labels, checks, limits, stages, tooling, features, startApproval
.kfactory/policy.yaml         optional route policy
.kfactory/roles/<role>.yaml   one complete file for each role a stage names
.kfactory/issue-spec.md       optional issue spec, Markdown for the gate and for people
```

There is one format, and every file is explicit. The only supported version is `version: 1`.
`factory.yaml` names the stages; each role a stage names has its complete file under `roles/`;
`policy.yaml` is optional and, when absent, the route policy's default rules apply. Nothing is
inherited from the binary: an unknown key (`extends`, `roles` or `policy` inside
`factory.yaml`, `instructions` in a role) is an error, and role files outside the selected
stages are ignored.

A repository without `.kfactory/factory.yaml` is not run. The controller treats it as an invalid
definition (`.kfactory/factory.yaml: missing; run kfactory init to create the definition`):
`kfactory/definition` is `failure` and no issue starts. `kfactory validate` fails with the same
message, and `config resolve`, `doctor`, `plan` and `onboard` report it and point to
`kfactory init`.

**The starter.** The binary carries one starter definition (`internal/definition/starter/`):
`factory.yaml`, `policy.yaml`, `issue-spec.md` and the roles `spec-gate`, `author`, `router`,
`acceptance-tester` and `security`. `kfactory init` copies all of it into a repository that has
no `.kfactory/` yet, once. From then on the repository owns every file: the controller never
reads the starter, and a newer kfactory binary never changes the repository's files. To adopt a
later starter's changes, compare it with `kfactory llm config` and edit the files by hand.

The expanded JSON (`kfactory config resolve`) is a snapshot for inspection and the ConfigMap;
edit the YAML to change the definition. A full definition looks like this.

```yaml
# factory.yaml
version: 1
labels:
  trigger: kfactory
  needsInfo: kfactory:needs-info
  ready: kfactory:ready
  needsHuman: kfactory:needs-human
checks:
  required: [ci, security-scan]
limits:
  rounds: 3
  checksTimeoutSeconds: 1800
  replyWaitSeconds: 60
stages:
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
# optional: the project's tooling images, by runtime (claude, codex, kagent)
tooling:
  images:
    claude: ghcr.io/example-org/demo-tools-claude@sha256:<64 hex digits>
# optional: how many sub-issues of one parent are built at the same time
features:
  parallel: 1
# optional: only a code owner's trigger label starts the factory
startApproval: codeowners
```

```yaml
# roles/<role>.yaml
kind: reviewer            # gate | author | router | reviewer
description: one line
model: default            # default | security: which of the install's two ModelConfigs (unless the install's stepModels names the step)
security: false           # reviewers only: its inline comments count as security findings
prompt: |
  ...
```

**The issue spec** says what an issue must and must not contain. It is free Markdown, UTF-8, at most
16 KiB; an empty file counts as no issue spec. The gate receives it from `get_issue` and asks when an issue
breaks it. Without the file the gate judges only whether the issue is clear enough to build.
The spec states rules about issues only; it gives no agent a permission.

**Start approval.** `startApproval` takes only `codeowners` (section 7). Without the key any
person's trigger label starts the factory.

**Features.** `features.parallel` (1 to 5, default 1) is the repository's part of building an issue
from its sub-issues. Whether that happens at all is the install's choice (`features.enabled` in the
chart, off by default).

### Stages

A fixed vocabulary in a fixed order: `gate`, `author`, `route`, `checks`, `review`, `decide`.
`author`, `checks` and `decide` are required. The others may be left out:

- no `gate`: a labelled issue goes straight to the author; the acceptance criteria are the issue
  body as it was when the first author turn was queued: the controller then posts it as the
  author App's "Acceptance criteria" comment, and the server reads only that comment, never the
  live body; the `needsInfo` and `ready` labels are not used.
- no `route`: the class is the rule floor of `policy.classify`; the
  controller sets `kfactory/route` itself.
- `review`: a list of 0 to 6 reviewer roles, started together per head. No `review` stage or an
  empty list: the change goes from `checks` to `decide`.

A stage names roles by file name. `gate`, `author` and `route` name one role of the matching
kind; `review` names roles of kind `reviewer`. A role name matches `[a-z]([a-z0-9-]{0,18}[a-z0-9])?`
(it is a label value, which must end in a letter or digit). A reviewer cannot be named `route`,
`decision` or `definition`: those status contexts are the factory's own.
Each reviewer's verdict marker is `**kfactory <role> review: pass|changes**` and its status
context `kfactory/<role>`. The automatic route needs every reviewer at `pass`, at least one
reviewer with `security: true`, and no security finding; with no security reviewer the route is
always human.

### The router

The starter puts the router between `author` and `checks`; keep it in that position when editing
the stages. It reads the patches of each head, so it can recognize a security update in any
ecosystem without a manifest list. An automatic patch merge needs every security reviewer to
verify the same isolated fix on the current head and cite evidence for the same advisory. Use
`protected_paths` or `sensitive_paths` only for changes that must always have a person's review,
including comments, in an install that does not list `sensitive` in `merge.autoClasses`; `.kfactory/**`
is always protected. The router uses the security model; the
operator can pick a stronger one with `stepModels.router`, and a platform template supplies its
own model and prompt.

To evaluate a router prompt, the [router examples](../internal/server/testdata/router.json) pair
changes that look alike by filename and size. From the kfactory checkout, print the tool inputs
without the answer key:

```sh
go test ./internal/server -run '^TestDiffAwareRoutes$' -count=1 -v | sed -n 's/^.*get_pr //p'
```

Give each line, as the result of `get_pr`, to a fresh session with the repository's
`.kfactory/roles/router.yaml` prompt, and compare its first `set_route` class with
the examples in order. Count sensitive changes given an automatic class separately from
unnecessary escalations. The advisories and packages are fictional.

### `internal/definition` (pure, no network; the package that parses the definition's YAML)

```
role kinds   gate, author, router, reviewer
path         .kfactory

load(read) -> definition
    read(path) -> text, or nothing when absent, gives a file's text under the repository root.
    Returns the definition; fails with one readable message naming file and key.
    Unknown keys are errors. Every default is filled, so callers never test for a key.

starter files -> {path: text}
    The starter that kfactory init writes, by path under the repository root
    (".kfactory/factory.yaml", ".kfactory/policy.yaml", ".kfactory/issue-spec.md", ".kfactory/roles/author.yaml", ...).
    It is never used as a repository's definition at run time.

dumps(definition) -> text    JSON, stable key order, for the ConfigMap
loads(text) -> definition    the inverse; validates again
```

The definition, as returned (and as published, in JSON):

```
{"version": 1,
 "source": {"kind": "repository", "sha": "<default branch head>" | null},   (set by the caller)
 "labels": {"trigger", "needsInfo", "ready", "needsHuman"},
 "checks": {"required": [string]},
 "limits": {"rounds": int, "checksTimeoutSeconds": int, "replyWaitSeconds": int},
 "stages": {"gate": string | null, "author": string, "route": string | null, "review": [string]},
 "roles": {name: {"kind", "description", "model", "security": bool, "prompt"}},
 "policy": {...},           (policy.load's result; policy.load takes YAML text; low.test_paths
                            only when it differs from the default, loads fills it back in)
 "tooling": {"images": {"claude" | "codex" | "kagent": string}},   (only when factory.yaml has tooling)
 "issueSpec": string,                                              (only with an issue spec)
 "features": {"parallel": int},                                    (only when factory.yaml has features)
 "startApproval": "codeowners"}                                    (only when factory.yaml has startApproval)
```

Limits on what is accepted: `rounds` 1 to 10, `checksTimeoutSeconds` 60 to 86400,
`replyWaitSeconds` 0 to 3600, a prompt at
most 32 KiB, label and context names at most 50 characters without newlines (labels also
without commas), at most 10 required checks. A tooling image is pinned by digest,
`<registry>/<repository>@sha256:<64 hex digits>` (a tag is refused); `tooling.images` names at
least one of `claude`, `codex`, `kagent`. `policy.load(text)` parses YAML (through a parser
the definition package hands it).

### Who loads it, and when

The controller, once per pass for each watched repository, from that repository's default branch
head (cached by that head's sha). It publishes the result as JSON in the ConfigMap
`kfactory-definition`, under the repository's key `<owner>.<name>.json` (an owner never holds a
dot); the
MCP server reads that ConfigMap on its Agent resync and holds no copy of its own rules. An invalid
definition: the controller keeps the last valid one for issues already in flight, starts no new
issue, logs the message, and sets the commit status `kfactory/definition` to `failure` with the
message on the default branch head (merger token); a valid one sets it to `success`.

### What changes for the Agents

By default the controller creates each Agent with `spec.template.inline`:
`systemPrompt` from the role file, `modelConfig` `kfactory-model` or `kfactory-security-model`
(or the ModelConfigs the install names instead, below),
and the tool binding of its kind (`gate`, `author`: RemoteMCPServer `kfactory-author`; `router`,
`reviewer`: `kfactory-review`; `gate` with a gate App: `kfactory-gate`). Every Agent gets the label `kfactory.dev/kind` and the annotation
`kfactory.dev/definition` (the sha it was made from, or `unknown`). The MCP server decides which
tools a session may call from `kfactory.dev/kind`. Public record lookups also require a
current reviewer with `security: true`. The `post_review` tool writes
the marker and status of the caller's role. The proof bundle names the definition's source:
`repository (.kfactory/ at <sha>)`, or `unknown`.

The install may set `controller.agentTemplates` (`KFACTORY_AGENT_TEMPLATES`, JSON object,
default `{}`). Keys are `gate`, `author`, `router`, `reviewer` or `reviewer/<role>`. A named
reviewer binding takes precedence over its kind. Values are local AgentTemplate names.
Invalid selectors or names fail controller startup. For a match the controller sets only
`spec.template.ref.name` under `spec.template`. kagent resolves it in the Agent namespace.
An unresolved reference never triggers inline fallback. Unmapped kinds remain inline.
The platform template supplies the description, prompt, model and tools including the MCP
binding above. The definition format, role validation, security classification, Harness,
workspace and turn handling are unchanged. Mapping changes apply at Agent creation.

The install may name existing ModelConfigs in this namespace, for example ones the platform team
owns, for `model: default` (`model.existingModelConfig`, `KFACTORY_MODEL_CONFIG`, default
`kfactory-model`) and `model: security` (`securityModel.existingModelConfig`,
`KFACTORY_SECURITY_MODEL_CONFIG`, default `kfactory-security-model`). The chart then creates no
ModelConfig for that model. A `securityModel` with every field empty follows `model`, so it names
the same existing ModelConfig. Invalid names fail controller startup; onboarding checks that the
named ModelConfigs exist.

The install may set `stepModels` (`KFACTORY_STEP_MODELS`, JSON object, default `{}`): the
model of one step for inline roles. Keys are the selectors above; `reviewer/<role>` takes
precedence over `reviewer`. Each value is `{"modelConfig": <name>, "harness": <name>}`;
`harness` is optional. The chart names the ModelConfig `kfactory-model-<key>` (`/` becomes `-`),
or the entry's `existingModelConfig`, an existing ModelConfig in this namespace that it does not
create (the entry then sets no `provider`, `name`, `apiKeySecret` or `extra`, and needs no
`createModels`), writes no `harness` for `harness: claude`, `kfactory-codex` for `codex` and `kfactory-kagent` for
`kagent`. An entry's empty `provider` and `name` come from `model`, and its key Secret and `extra`
too when its provider is `model`'s; another provider needs its own key Secret. When `model` is an
existing ModelConfig, an entry that creates one needs its own `name`. For a match the
controller sets that `modelConfig` in place of the one the role file's `model` names and, when
the entry has a `harness`, that `harnessRef`, which then also takes precedence over the acceptance tester
Harness; without one the step keeps its Harness. A step bound to an AgentTemplate ignores its
entry, and the chart refuses both for one key. Invalid selectors or names fail controller
startup. Changes apply at Agent creation.

The definition's `tooling.images` gives, for each kagent runtime, an image with the project's
tools: the runtime's own image (`FROM` it) with linters, compilers and the like added. kagent's
runtime images are Alpine, so tools come from `apk` or as static or musl binaries. The image
replaces the runtime image and keeps its command. The install allows it through
`tooling.allowedImages` (`KFACTORY_TOOLING_IMAGES`, comma-separated repository prefixes, default
empty); a prefix admits the repository it names and those under it on a `/` boundary, so
`ghcr.io/example-org` admits `ghcr.io/example-org/tools` and not `ghcr.io/example-org-other/tools`.
Empty, the definition's tooling is ignored, and the controller has no access to Harnesses. For a
step, the controller takes the Harness it would run on (the install's Harness, the step's
`stepModels` harness, or `existingHarness`), reads it, and when the definition has an allowed
image for its runtime (the one of `claude`, `codex`, `kagent` its spec sets) creates
`kfactory-tools-<12 hex digits of sha256(base name, newline, base spec as JSON, newline, image)>`: a copy of its spec
with `workload.image` set to the image, labelled `app.kubernetes.io/name: kfactory` and
`kfactory.dev/tooling-base: <base>`, annotated `kfactory.dev/tooling-image: <image>`. That Harness
is the Agent's `harnessRef`. It is created once and shared by every step and repository with the
same base and image; the controller never patches or deletes it, so a new image or a change to
the base Harness gives a new Harness and the old one stays for the Agents that still name it. A disallowed image (logged), a
runtime with no image, a `byo` Harness or a missing Harness keep the base Harness. The acceptance tester
Harness (`acceptanceTesterHarness`) is the install's explicit choice for the acceptance tester and is used as it is.
A step bound to an AgentTemplate takes the copy too: the template does not name the Harness.
Without an allowed image the controller makes no Harness call. Changes apply at Agent creation; an image built for
one kagent release is rebuilt from the runtime image of the next.

Nothing is installed when a pod starts: the YAML parser is part of the binary.

### Seams (binding for controller, server, merge and chart)

- **Agent names.** `agent_name` uses the role name itself: `<role>-<repo>-<issue>` for `gate`
  and `author` kinds, `<role>-<repo>-<pr>-<head[:7]>` for `router` and `reviewer` kinds, cut as
  today to 63 characters (the repository part is what gets shortened).
- **`merge.decide`.** The view's `"verdicts"` is `{role: "pass" | "changes" | null}` for every
  reviewer of the definition's `review` stage (possibly empty), and the view gains
  `"security_reviewers": [role]`. `ready` needs every required context at success and every
  verdict `pass`. `automatic` needs, on top of today's conditions, a non-empty
  `security_reviewers`. `max_rounds` comes from the definition. The controller's owner also owns
  `internal/merge`, its tests and section 9.
- **Reviews that count.** Only reviews by the reviewer App's bot (`KFACTORY_REVIEW_BOT_LOGIN`)
  whose marker names a role of the current `review` stage. The marker pattern is built from the
  definition's reviewer names, never from free text.
- **A definition change while issues are in flight.** Stage logic, labels, checks and limits use
  the current definition on every pass. An Agent keeps its original inline prompt or template reference. Per-head
  Agents of a role no longer in the definition are deleted, and that role's reviews and status
  stop counting. A head with a final `kfactory/decision` is finished: a later definition (a new
  reviewer, for example) does not reopen it; the next head is judged by the new definition. The
  proof bundle names the definition the head was judged by.
- **No `route` stage.** The controller sets `kfactory/route` with the merger token.
- **No definition.** A repository without `.kfactory/factory.yaml` gets the invalid-definition
  path above; there is no built-in definition to fall back to. The chart renders no ConfigMap,
  mount or environment variable for a definition.
- **RBAC.** The controller may create, get and patch the ConfigMap `kfactory-definition`; the
  MCP server may get that one ConfigMap by name.
- **Placeholders in prompts.** `${KFACTORY_GATEWAY}` is replaced by the controller with the
  gateway URL when it builds an inline template. No other substitution.

### A round the author answers without a change

The author may decline a reviewer's point, which its prompt allows; an unchanged branch is then
not a failed attempt.

- Author tool `decline(reason)` (kind `author` only, rounds 2 and later only): the server
  posts the pull request comment `**kfactory author: no change in round <N>**` followed by the
  reason (at most 2000 characters), as the author App.
- The controller counts that comment, for the Agent's current round and made after the turn was
  sent, as the turn's effect. The issue then goes to a person: `needsHuman`, with the reason
  "the author declined round <N>" and the author's text in the proof bundle. A disagreement
  between author and reviewer is a person's call; no further round is started.
- A retry of an author turn in round 2 or later must not start from the default branch: before
  opening the new session the controller points the Agent's workspace at the head of
  `kfactory/issue-<n>`.
- A write-path answer that names the commit already at the head (nothing changed) is not a
  round's effect.
- Every hand-off to a person leaves its reason on GitHub: a comment on the pull request when one
  exists, else on the issue, starting `**kfactory: with a person**`, once per hand-off.

### Agents, definition changes and hand-offs

- The issue's `gate` and `author` Agents are found by kind, not by role name: renaming a role in
  the definition keeps the existing Agent, with the prompt it was created with.
- A `gate` stage removed while its turn runs: the author waits for that turn; the gate Agent is
  then deleted, and it gets no new session or retry.
- A name taken by an Agent without `kfactory.dev/kind` is a failed
  step naming that Agent; the controller never deletes it.
- A new definition is written to the ConfigMap first and adopted only when that write succeeded.
- The proof bundle and hand-off markers count only in comments by the author App's bot that
  start with the marker's own heading; `<!--` is neutralized in every text the controller quotes.
- A hand-off comment says what resumes the work. Round limit: a new commit and the removal of
  the `needsHuman` label get the new head checked and reviewed, with no further author round.
  Decline: the new head comes back to a person. Failed Agent: a person
  deletes the Agent and removes the label, which retries the step, or takes over or closes the issue.
- Without a `gate` stage the controller posts the issue body as the author App's
  "Acceptance criteria" comment before the first author turn; the server reads only that comment.

## Release artifacts

A release tag `vX.Y.Z` must be on main and match the chart version. Each
`kfactory_<os>_<arch>.tar.gz` contains the executable, README.md, LICENSE and
THIRD_PARTY_NOTICES.txt. The image includes both license files at its root.
The release also carries the packaged chart, a combined SPDX inventory of the four
binaries (`kfactory.spdx.json`) and `SHA256SUMS` covering all those assets.
Public repositories generate GitHub build attestations for the checksum entries.
Private repositories with attestation support can set the repository variable
`KFACTORY_PRIVATE_ATTESTATIONS=true` to enable them.

The chart is published at `oci://ghcr.io/<owner>/kfactory/charts/kfactory` with version
`X.Y.Z`. The two-platform image includes BuildKit provenance and an image SBOM.

## Offline discovery

`kfactory llm` serves the installed version's [command reference](cli.md) and all
documents indexed by [llms.txt](../llms.txt). Run `go generate .` after changing
the link set. The generator records paths only. Go embeds current file contents
on every build. The site mounts the shared CLI reference and installation guide.
