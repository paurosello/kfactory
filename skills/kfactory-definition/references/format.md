# The definition format

What the packages `internal/definition` and `internal/policy` accept. Section 13 of `docs/CONTRACT.md` is
the design; the loader is the authority. Unknown keys are errors everywhere, so a typo cannot
pass unnoticed.

`kfactory init` writes these files once from the starter definition; the repository owns them
from then on. What the files say is the whole definition, and
`kfactory config resolve "$REPO"` prints it.

## `.kfactory/factory.yaml`

Required: a repository without it is not run, and `kfactory validate` fails.

```yaml
version: 1                       # required
labels:                          # each optional; a label left out takes the value shown
  trigger: kfactory              # a person puts this on an issue to start the factory
  needsInfo: kfactory:needs-info
  ready: kfactory:ready
  needsHuman: kfactory:needs-human
checks:
  required: [ci, security-scan]  # exact CI check names
limits:
  rounds: 3
  checksTimeoutSeconds: 1800
  replyWaitSeconds: 60
stages:                          # required
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
tooling:                         # optional: images with the project's tools, one per runtime
  images:
    claude: ghcr.io/example-org/demo-tools-claude@sha256:<64 hex digits>
features:                        # optional: build an issue from its sub-issues
  parallel: 1                    # sub-issues of one parent built at the same time
startApproval: codeowners        # optional: only a code owner's label starts the factory
```

| Key | Rule |
|---|---|
| labels | non-empty, one line, at most 50 characters, no comma, all four different |
| `checks.required` | a list of at most 10 names, each at most 50 characters, no duplicates |
| `limits.rounds` | integer, 1 to 10 |
| `limits.checksTimeoutSeconds` | integer, 60 to 86400 |
| `limits.replyWaitSeconds` | integer, 0 to 3600 |
| `tooling.images` | optional; keys `claude`, `codex`, `kagent` (at least one), each an image pinned by digest (`<registry>/<repository>@sha256:<64 hex>`, never a tag), built `FROM` that kagent runtime image (Alpine: tools from `apk` or musl/static binaries), with the project's pinned test dependencies installed too, since the sandbox cannot download them. The install must list a repository prefix of it in `tooling.allowedImages`, or it is ignored. Use it when the author or reviewers need the project's build, lint or test tools; ask the user for the digest rather than invent one |
| `features.parallel` | integer, 1 to 5; `1` with `features: {}`. Without `features`, a labelled issue is built on its own. The install must also set `features.enabled` |
| `startApproval` | only `codeowners`: the trigger label counts only from a user (not a team) named in `CODEOWNERS` who has write access. Recommend it for a public repository. Without the key anyone who can apply the label starts the factory |

### Stages

A fixed vocabulary in a fixed order: `gate`, `author`, `route`, `checks`, `review`, `decide`.
Each appears at most once. `checks` and `decide` are written bare; the others name roles.
`author`, `checks` and `decide` are required.

| Left out | What changes |
|---|---|
| `gate` | A labelled issue goes straight to the author. The acceptance criteria are the issue body as it was when the first author turn was queued. The `needsInfo` and `ready` labels are not used. |
| `route` | The class is exactly what the policy rules give; nothing can make it stricter for a particular change. |
| `review`, or `review: []` | The change goes from `checks` to `decide` with no review. With no reviewer that has `security: true`, the route is always human. |

`review` lists 0 to 6 reviewers, started together for each pull request head.

A role name is a lowercase letter, then up to 19 lowercase letters, digits or dashes, not ending
in a dash. No role may be named by two stages. A reviewer cannot be called `route`, `decision` or
`definition`: its status context is `kfactory/<role>` and those three are the factory's own.

## `.kfactory/roles/<role>.yaml`

One complete file per role a stage names; a missing file is an error.

```yaml
kind: reviewer            # gate | author | router | reviewer; must match the stage that names it
description: one line     # optional
model: default            # default | security: which of the install's two models (the install's stepModels can replace it per step)
security: false           # true only on a reviewer: its inline comments count as security findings
prompt: |                 # required, at most 32 KiB
  ...
```

| Stage | Kind it needs | The agent's tools come from |
|---|---|---|
| `gate` | `gate` | the author binding (`kfactory-author`), or `kfactory-gate` with a gate App |
| `author` | `author` | the author binding, plus the submit helper |
| `route` | `router` | the review binding |
| `review` | `reviewer` | the review binding |

Tools follow the kind. A reviewer's verdict marker is `**kfactory <role> review: pass|changes**`
and is written by its tool, not by the prompt's wording.

A prompt for a step on the kagent harness (`stepModels.<step>.harness: kagent`) must not contain
`{name}` (or `{name?}`, `{app:name}`, `{user:name}`, `{temp:name}`, `{artifact.file}`): kagent's
runtime reads it as a session-state key and fails the turn. Write `<id>`, not `{id}`.

## `.kfactory/issue-spec.md`

Optional Markdown for the gate and for people, UTF-8, at most 16 KiB: what an issue must and must not
contain. An empty file counts as none.

## `.kfactory/policy.yaml`

Optional, and every key in it is optional: a key left out takes the value shown, which is also
what `kfactory init` writes (it leaves `low.test_paths` commented out).

```yaml
protected_paths: []
sensitive_paths: []
dependency_manifests: []
low:
  max_files: 5
  max_lines: 80             # additions plus deletions
  paths: ["docs/**", "**/*.md", "tests/**"]
  bugfix_needs_test: true   # require evidence for bug fixes
  test_paths: ["tests/**"]  # where the tests live; Go: ["**/*_test.go", "tests/**"]
```

A list given in the file is the whole list. Edit the lists `kfactory init` wrote, so nothing is
dropped by accident.

### How a diff is classified

Protected or sensitive matches are always `sensitive`: a person merges them unless the operator
lists `sensitive` in `merge.autoClasses`. The loader always protects `.kfactory/**`, and only a
person merges a change there into the default branch. Explicit manifest rules reserve isolated modifications for security
patch review and make mixed changes sensitive. Otherwise, small diffs start at low,
large or empty diffs at normal, and so does a diff that adds a line silencing a linter or
scanner finding (`nosec`, `nolint`, `eslint-disable` and the like). The router inspects
changes across languages and can identify an isolated dependency fix without any path
list. Automatic patch merges require each security reviewer to submit `verified_patch` for
the same advisory with sources and an explanation of the vulnerability and fix.

Without a router, a small diff qualifies for low when all paths match `low.paths`,
a test path matches or `bugfix_needs_test` is false.

### Globs

Anchored at the repository root and case-sensitive. `*` and `?` stay inside one path segment;
`[...]` is a character class. A segment that is exactly `**` matches any number of whole
segments: `dir/**` is everything below `dir` (not `dir` itself), `**/*.md` is any Markdown file at
any depth, including the root.
