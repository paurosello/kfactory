---
title: "Troubleshooting"
weight: 80
---

# Troubleshooting

Start with these three commands, from a checkout of the watched repository:

```sh
kfactory doctor --local --github --cluster --repo example-org/orders --namespace kfactory
kfactory plan --issue <issue>
kfactory web                  # open http://127.0.0.1:8080/
```

`doctor` checks the checkout, GitHub (labels, branch protection, checks on a recent pull
request) and the cluster (replicas, App IDs, definition ConfigMap, gateway and MCP bindings,
`kfactory-gate` included if you set a gate App). It cannot verify App permissions, model access or network connectivity. `plan --issue` estimates
the current stage from labels and checks; `web` shows the actual Agent phases, not their errors.

For the [web dashboard](../../reference/cli#web), check the namespace and verify that
your Kubernetes identity can watch Agents as well as list them. If session links are absent,
check `--kagent-url` and whether the Agent has a session yet.

To list the Agents and their last errors:

```sh
kubectl -n kfactory get agents -l app.kubernetes.io/name=kfactory \
  -o custom-columns='NAME:.metadata.name,KIND:.metadata.labels.kfactory\.dev/kind,ISSUE:.metadata.annotations.kfactory\.dev/issue-ref,PHASE:.metadata.annotations.kfactory\.dev/phase,ERROR:.metadata.annotations.kfactory\.dev/last-error'
```

## Common problems

**Nothing happens when I label an issue.**
Check `kfactory/definition` on the default branch head. With an invalid definition no new issue
starts; the status description has the error. Check that the label matches `labels.trigger`
and that the controller log shows passes. Look there for `skipping repository`: every App, the gate App
included if you set one, must be installed on the repository. If the controller pod does not start, check
that the Secret of each App key exists.

With `startApproval: codeowners` the label must come from a user named in `CODEOWNERS`. The controller log and
the dashboard show such an issue waiting for approval (`NeedsApproval`). It also pauses when someone else edits
the issue after the approval. Read the issue, then remove the label and apply it again.
`kfactory validate --hints` reports a `CODEOWNERS` file that names no user.

**The gate keeps asking questions.**
It looks again after each newer comment by a person, once that comment is
`limits.replyWaitSeconds` old (a minute by default). Answer on the issue, not on the pull
request, and put the whole answer in before the wait is up: each new comment restarts it. Editing the
issue's title or text also makes the gate look again, after the same wait.

**The gate does not react to my answer.**
It waits until the newest comment by a person is `limits.replyWaitSeconds` old (a minute by
default), so that the answer can span several comments. The controller log shows the wait and
when it ends (`until`). On a public repository only comments by the author of the issue and by people with at
least the triage role count. Ask one of them to answer.

**The pull request waits in checks, then goes to a person.**
A required context never appeared before `limits.checksTimeoutSeconds`. Compare
`checks.required` with the names your CI actually reports (`kfactory plan` and `doctor --github`
help), check the CI triggers for the `kfactory/issue-*` branches, then push and remove the
`needsHuman` label.

**The hand-off says `required check skipped`.**
GitHub skipped the job, so nothing was checked. Look for an `if:` on it, such as one that leaves
out draft pull requests, and for a job it `needs:` that failed or was skipped. Make the job
unconditional or require another check, then push and remove the `needsHuman` label.

**The acceptance tester answers `changes` on every head.**
Its sandbox is missing your test tools (see [Acceptance tester sandbox](../acceptance-tester-sandbox)), or it
cannot see the acceptance criteria. Then the reviewer App lacks Issues: read, or
`github.apps.author.botLogin` or `github.apps.gate.botLogin` is not the login of the App that posted them.

**No `kfactory/decision` although all reviews passed.**
The controller found conflicting evidence: two producers for one context, a status not written
by the expected App, or not exactly one matching review on the head. Check the controller log
and that `github.apps.reviewer.botLogin` matches the installed App.

**An Agent is Failed.**
Its attempts were used up or it was not Ready within `controller.readyTimeoutSeconds`. The
issue is with a person. Look at `kfactory.dev/last-error` and the Agent's conditions, and fix the cause.
To retry the step, delete the Agent first and then remove the `needsHuman` label:

```sh
kubectl -n kfactory delete agents.api.kagent.dev <agent>
gh issue edit <issue> --repo example-org/orders --remove-label kfactory:needs-human
```

The controller creates the Agent again and repeats the same step, in the same round, with all its
attempts. Removing only the label puts it straight back. If several reviewers failed, delete each of
their Agents. If the step fails again for the same reason, the label returns without a second comment.

**An issue is blocked by an Agent the controller did not create.**
An Agent without `kfactory.dev/kind` holds the name. The controller never moves it on or deletes
it: delete its kagent session and then the Agent.

**Webhook deliveries fail.**
See the response table under [Webhook mode](../controller#webhook-mode).

**A turn is refused with `KAGENT_TURN_ACTIVE`.**
The controller keeps the Agent in `SessionOpen` with an error starting `waiting:` and sends
again on later passes, up to the turn's time limit, after checking GitHub for the turn's effect.
No action is needed unless it reaches the limit.

**An Agent's error starts with `waiting:` and names a connection error, a 5xx or a rate limit.**
kagent, GitHub or Kubernetes is unavailable. The Agent keeps its session and attempt and goes on
once the service answers. See [Outages](../controller#outages).

## Exit codes

| Command | 0 | 1 | 2 |
| --- | --- | --- | --- |
| `validate` | valid | invalid, or no `factory.yaml` | bad arguments |
| `config resolve` | success | load or output error | bad arguments |
| `doctor` | no errors (warnings allowed) | at least one error, or no `factory.yaml` | bad arguments |
