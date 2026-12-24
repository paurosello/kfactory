---
title: "Security"
weight: 60
---

# Security

kfactory runs model-driven agents on untrusted input: issues, repository files, CI output and
model responses. Its design keeps credentials away from agents and keeps merge rules out of the
repository, but the surrounding stack and your configuration matter as much.

## Report a vulnerability

Use **Security → Report a vulnerability** on the GitHub repository if available. Otherwise
contact the repository owner privately to arrange a channel. Keep reports out of issues, pull
requests and CI logs. Include the affected version, the access required, the expected behaviour
and a minimal reproduction with invented data. Remove tokens, keys, session identifiers and
private repository content.

## Before running a factory

- **Treat all input as untrusted.** Limit who can apply the trigger label, and who can review
  changes to `.kfactory/` and workflows.
- **Scope the GitHub Apps.** Use dedicated Apps installed on the watched repositories only, with
  the [permissions listed](../getting-started/install#github-apps). Require branch protection,
  with no bypass for the Apps.
- **Group repositories with care.** The token Secrets of one install cover every repository in
  `github.repositories`. No session holds them: the gateway and Substrate use them on its behalf,
  and the MCP server acts only on the repository of the session's issue. A flaw in that chain
  would reach every listed repository, so watch together only repositories with the same trust
  level, and install separately otherwise.
- **Keep automatic merging off** (`merge.autoClasses: []`) while evaluating. Listing
  `normal` or `sensitive` later removes the person from [changes that carry real risk](../concepts/merging#the-automatic-route).
- **Isolate sandboxes.** Review [sandbox egress by step](../operations/network-isolation).
  Use a dedicated cluster until you verify that runtime access cannot control other sessions.
- **Know your data flows.** Confirm what the model provider and the snapshot store receive.
- **Protect Secrets.** Keep App keys and model credentials in Kubernetes Secrets, and limit
  access to them and to the gateway, controller and worker namespaces.

## If credentials may have leaked

Pause processing (scale the controller to 0), revoke the affected App keys or model keys,
inspect repository and cluster activity, and replace the Secrets before resuming.
Uninstalling the chart leaves the controller-managed token Secrets in the namespace; delete
them too.

## What the design is meant to enforce

These are what the code is built to do. Most have not been exercised on a live cluster; see
[Project status](../status).

| Property | How |
| --- | --- |
| No agent holds a GitHub token | The gateway adds tokens per route; Substrate injects private checkout credentials outside the guest during preparation. See [Credentials](../concepts/credentials). |
| An agent acts only on its own issue | The MCP server maps each session's JWT to its Agent and takes the issue and pull request from there. |
| Tools follow the kind | The server denies tools the caller's kind does not own. |
| An author cannot change its reviewers | The definition is read from the default branch only, and only a person merges a change to `.kfactory/**` into that branch, whatever `merge.autoClasses` lists. |
| An author cannot edit workflows | The write path refuses `.github/workflows/**`, and the author App has no Workflows permission. |
| An author cannot overwrite others' changes | The write path checks each file's base blob and answers with a conflict. |
| A repository cannot pick an arbitrary sandbox image | A [tooling image](../configuration/tooling) must be pinned by digest and come from a registry in the install's `tooling.allowedImages`; otherwise the step keeps the install's Harness. With the list empty the controller has no access to Harnesses. |
| No agent can merge | The merger token stays in the controller's memory. |
| Forged evidence does not count | Factory statuses, reviews, criteria and proof bundles count only from the configured App bots. |

## What it does not enforce

- The acceptance tester's test results are reported by the agent itself.
- kagent OSS has no authorization between authenticated callers.
- The network policies are opt-in, and enforcement depends on your network plugin.
