---
title: "Credentials and identity"
weight: 50
---

# Credentials and identity

No agent holds a GitHub credential. Agents reach GitHub only through the MCP server, behind
agentgateway, and each call is held to the one issue or pull request of the calling agent.

## The GitHub Apps

Every install has an author, a reviewer and a merger App. A fourth, for the gate, is optional.

| App | Token | Held by | Used for |
| --- | --- | --- | --- |
| Author | `kfactory-git-read` (contents read) | Substrate, for checkouts | Cloning the repository into sandboxes |
| Author | `kfactory-author-token` | the gateway, on `/author/*` | Author tools and the write path; the gate's tools without a gate App |
| Author | in memory only | the controller | Its own calls: comments, labels, feature branches, pull requests and review requests |
| Reviewer | `kfactory-review-token` | the gateway, on `/review/*` | Router and reviewer tools: reviews and their statuses |
| Gate (optional) | `kfactory-gate-token` (issues write) | the gateway, on `/gate/*` | Gate tools: its comments and labels |
| Merger | in memory only | the controller | `kfactory/decision`, `kfactory/definition`, `kfactory/route` without a `route` stage, the approval and the merge |

The controller holds the App keys and mints installation tokens into Secrets
every `controller.tokenRefreshSeconds` (tokens live one hour). The Secrets are patched in place
and never deleted. The merger token never leaves the controller's memory, so no agent can
reach the merge.

Splitting author and reviewer means an author cannot post a review that counts: the controller
counts only reviews by the reviewer App's bot (`github.apps.reviewer.botLogin`), and only
"Acceptance criteria" comments by the author or gate App's bot.

The gate App makes GitHub show the spec gate's questions, acceptance criteria and labels under the
gate's own name. Without it they appear under the author App's, as if the author had written them.
It also gives the gate a token that can do nothing but read and write issues.

You can add the gate App to a running install. Comments by both Apps count, so open issues carry on. Gate
Agents that already exist keep posting as the author App, and so does an AgentTemplate bound to `gate`
until it names `kfactory-gate`. See [Upgrade](../../operations/upgrade#add-a-gate-app-to-a-running-install).

## Session identity

```mermaid
sequenceDiagram
  participant S as Sandbox (session)
  participant G as agentgateway
  participant M as MCP server
  participant K as Kubernetes
  S->>G: MCP call + Actor JWT
  G->>G: verify JWT (aud kfactory-mcp)
  G->>M: call + x-github-*-token
  M->>M: verify JWT again
  M->>K: Agent with session-id label?
  K-->>M: kind, role, issue, PR
  M->>M: tool allowed for kind?
```

- Each session presents an Actor JWT issued by Agent Substrate (audience `kfactory-mcp`).
- The gateway verifies it and adds the token header for its route: `x-github-author-token` on
  `/author/*`, `x-github-review-token` on `/review/*`,
  `x-github-gate-token` on `/gate/*`.
- The MCP server verifies the JWT itself and maps its subject to the Agent carrying that
  session id in the label `kfactory.dev/session-id`.
- It reads the kind and role from the Agent's labels. A tool called by a kind that does not own
  it is denied; an Agent without a kind label is denied every tool.
- No tool takes a repository, issue or pull request argument: they come from the Agent.
- The server never returns or logs headers or tokens.

## Why the definition is read from the default branch only

The definition decides which reviewers run and with which prompts. If it were read from a pull
request's head, an author could rewrite its own reviewers. It is read only from the default
branch, and the factory never merges a change to `.kfactory/**` into that branch, so changing it always
needs a person.

See [Security](../../security) for the operator's checklist.
