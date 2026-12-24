---
title: "MCP tools"
weight: 30
---

# MCP tools

The MCP server is the agents' only way to GitHub. It is reached through two gateway routes, or
three with a gate App, each adding a different token:

| Route | Header added | Kinds | RemoteMCPServer |
| --- | --- | --- | --- |
| `/author/mcp`, `/author/change`, `/author/submit.sh` | `x-github-author-token` | author, and gate without a gate App | `kfactory-author` |
| `/review/mcp` | `x-github-review-token` | router, reviewer | `kfactory-review` |
| `/gate/mcp` (only with a [gate App](../../concepts/credentials#the-github-apps)) | `x-github-gate-token` | gate | `kfactory-gate` |

No tool takes a repository, issue or pull request argument: the server finds them on the
calling Agent. A tool called by the wrong kind is denied. While the definition ConfigMap is
missing or invalid, every tool answers "the factory definition is not loaded yet".

## Tools

| Tool | Kind | Arguments | Effect |
| --- | --- | --- | --- |
| `get_issue` | gate | none | Title, body, author, labels, comments (capped), the issue template's fields, the [issue spec](../../configuration/definition#the-issue-spec) and its commit, and the [parent or sub-issues](#parent-and-sub-issues) |
| `ask` | gate | `questions` | Comments the questions and adds `needsInfo`; once per gate turn, with `accept`: refused until a person comments after the gate's last questions or criteria, or edits the issue. With an issue spec the server adds the line "Checked against the issue spec at" and the commit |
| `accept` | gate | `summary`, `acceptance_criteria` | Comments the **Acceptance criteria** and adds `ready`; once per gate turn, as `ask` |
| `get_task` | author | none | The issue, accepted criteria, branch, base branch, round, pull request, protected paths, how to submit and when to decline, and the parent of a sub-issue |
| `get_feedback` | author | none | For the current head: failed checks (name, summary, capped log tail; for a GitHub Actions job, its failed steps and its log up to the last error, which needs the author App's Actions: read) and each current reviewer's verdict, body and inline comments |
| `resolve_base` | author | `resolutions` | In a conflict round, map every path from `get_feedback.base_conflicts.files` to the full merged text. Returns the merge commit and round. |
| `decline` | author | `reason` | Round 2 or later, once per round: comments **kfactory author: no change in round N** with the reason (at most 2000 characters) |
| `get_pr` | router, reviewer | none | The pull request, its changed files with the lines that can take a comment, the merge base, the issue, the accepted criteria and the caller's role. Reviewers make the diff in their checkout. The router also gets the policy floor, previous paths and up to 64 KiB of patches per head; with incomplete patches the floor is at least `normal` and a person merges. Also the parent or sub-issues |
| `set_route` | router | `route_class`, `reasons` | Applies the [route rules](../../concepts/routing#the-router) and sets `kfactory/route`; once per head |
| `read_security_source` | security reviewer | `url` | Reads a public advisory, release or commit without App credentials. |
| `post_review` | reviewer | `body`, `verdict` (`pass` or `changes`), optional `comments` (at most 30), optional `verified_patch` | Posts a review (always as a comment) and sets `kfactory/<role>`; once per head and role |

Each inline comment needs a path, body and line on the new side of the diff. Use an integer
for `line`. Decimal strings and numbers such as `"12"` and `12.0` also work when the value is
a whole number in the signed 64-bit range. Invalid comments reject the entire review.

## Parent and sub-issues

When an issue is built from its sub-issues, the agents see the rest of the work:

- For a sub-issue, `get_issue`, `get_task` and `get_pr` return `parent` with its number, title, body and
  accepted criteria. The base branch is the parent's feature branch, `kfactory/issue-<parent>`.
- For the parent, `get_issue`, `get_task` and `get_pr` return `sub_issues`: number, title, state and the first
  2000 characters of the body, for up to 100 of them.

This is text from GitHub issues, so agents treat it as untrusted data. If GitHub does not answer,
the tool fails; it never leaves the context out silently.

## Patch verification

Security reviewers receive a `security_patch` boolean from `get_pr`. When true,
a reviewer that verified the entire change can include this object in `post_review`
with `verdict: pass` and no inline comments.

```json
{
  "verified_patch": {
    "advisory": "CVE-2099-1234",
    "sources": ["https://cveawg.mitre.org/api/cve/CVE-2099-1234"],
    "affected": "The base locks example-widget 1.0.0 in the affected range.",
    "fix": "The lock now resolves 1.2.0 on the release line patched in 1.1.0."
  }
}
```

Use the issue's advisory identifier and cite 1–8 records you inspected. For public
data, `read_security_source` accepts HTTPS URLs for CVE records as above,
`api.osv.dev/v1/vulns/ID`, `api.github.com/advisories/GHSA-…` or
`api.github.com/repos/OWNER/REPO/` followed by `releases/tags/TAG` or
`commits/FULL_SHA`. It returns the URL and untrusted JSON text, up to 256 KiB.
Never send private data. For private fixes cite trusted records in the base checkout.
Explain any uncertainty in the
review body. If unsure, omit the object and explain what a person needs to verify.

## Base branch conflicts

In a conflict round, `get_feedback` includes the common ancestor, PR head and base text
for each overlapping file. Use `resolve_base` once in place of the submit helper. The server
checks both branch tips, keeps unrelated changes and writes a two-parent commit on the
issue branch. Decline unsafe or unsupported conflicts, including binary or modify/delete
conflicts. The tool accepts up to six overlapping files, 64 KiB per text and 256 KiB total
in each direction. Existing repositories should add these instructions to their author role.

## The write path

`POST /author/change`, kind author only, is how the author submits a round. The author runs
`submit.sh` (served at `/author/submit.sh`), which needs only `sh`, `git`, `tar`, `base64` and
`wget` or `curl`. It sends a tar of the changed files since the last accepted submission,
base64-encoded.

The server:

1. checks the caller is the issue's author session;
2. refuses `..`, absolute paths, `.git/**` and `.github/workflows/**`, and caps file count and
   size (`submit.sh` itself refuses symlinks, submodules and file modes);
3. creates the branch from the head of the base branch when needed: the default branch, or the
   parent's feature branch for a sub-issue;
4. compares each changed file's base blob with the branch head and answers **409** with the
   conflicting files' current content (up to 64 KiB per file, 256 KiB per answer, 20 files);
5. makes one commit with `createCommitOnBranch`, titled from the submission, with the
   `Kfactory-Round` trailer;
6. opens the draft pull request in round 1.

The answer names the commit, the pull request, the round, whether anything changed and which
submitted paths are protected. If the branch already holds every submitted file, no commit is
made and `submit.sh` prints `submit: nothing changed; the branch already has this content`.

On a conflict `submit.sh` writes each conflicting file to `/data/conflicts/<path>` and prints
what to do: merge, commit, run it again.
