---
title: "Repository definition"
weight: 10
---

# The repository definition

What the factory **does** in a repository (its labels, stages, roles, prompts, required checks,
limits and routing rules) is read from the `.kfactory/` directory in that repository. What it
**may do** (tokens, the write path's checks, the merge step, automatic classes, timeouts,
models) stays in the [install](../helm-values).

Every repository owns its whole definition. `kfactory init` writes a starter definition once:
`factory.yaml`, `policy.yaml`, `issue-spec.md` and one file per role. From then on the files are yours to edit
and maintain; a newer kfactory release never changes them, and kfactory ships no profile or
preset for them to extend.

```sh
kfactory init                 # writes the starter definition into .kfactory/
kfactory validate --hints
kfactory config resolve
```

For a repository whose CI jobs are named `test` and `security`, the `factory.yaml` that
`init` writes looks like this:

```yaml
# .kfactory/factory.yaml
version: 1
labels:
  trigger: kfactory
  needsInfo: kfactory:needs-info
  ready: kfactory:ready
  needsHuman: kfactory:needs-human
checks:
  required: [test, security]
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
```

To tell the author how the repository is built and tested, edit its prompt in
`.kfactory/roles/author.yaml`, which `init` wrote next to it.

## Where it is read

```
.kfactory/factory.yaml        required: version, stages, and the factory's settings
.kfactory/roles/<role>.yaml   required for every role a stage names: the complete role
.kfactory/policy.yaml         optional: the route policy
.kfactory/issue-spec.md       optional: what an issue must and must not contain
```

- The controller reads `.kfactory/` at the head of the **default branch** once per pass,
  cached by that commit. A change takes effect once it is merged.
- It is never read from a pull request's head: an author could otherwise rewrite its own
  reviewers.
- `.kfactory/**` is always a protected path, and the factory never merges a change to it into the default
  branch: a person does, whatever `merge.autoClasses` lists.
- A repository without `.kfactory/factory.yaml` is not run: the commit status
  `kfactory/definition` is `failure` and no issue starts. Run `kfactory init` and merge the
  files it writes.

## All keys

`version` and `stages` are required; every other key is optional. The values shown for
`labels`, `checks` and `limits` are what a key takes when you leave it out. `tooling`, `features` and
`startApproval` are off unless you write them, and the starter does not.

```yaml
version: 1                       # required

labels:
  trigger: kfactory              # a person adds it to an issue to start the factory
  needsInfo: kfactory:needs-info # the gate asked questions
  ready: kfactory:ready          # the gate accepted the issue
  needsHuman: kfactory:needs-human

checks:
  required: [ci, security-scan]  # exact CI check names that must pass on the head

limits:
  rounds: 3                      # author rounds before a person takes over
  checksTimeoutSeconds: 1800     # how long to wait for the checks
  replyWaitSeconds: 60           # how long the gate waits for more comments

stages:                          # required: the whole pipeline, in order
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide

tooling:                         # images with the project's tools, see Tooling images
  images:
    claude: ghcr.io/example-org/demo-tools-claude@sha256:<64 hex digits>

features:
  parallel: 1                    # sub-issues of one parent built at the same time

startApproval: codeowners        # only a code owner's label starts the factory
```

Unknown keys are errors everywhere, so a typo cannot silently fall back to a default.
`factory.yaml` has no `roles` or `policy` key: roles and the policy live in their own files.

## `labels`

| Key | Default | Used for |
| --- | --- | --- |
| `trigger` | `kfactory` | A person adds it to an issue to start the factory. |
| `needsInfo` | `kfactory:needs-info` | The gate asked questions. Unused without a `gate` stage. |
| `ready` | `kfactory:ready` | The gate accepted the issue. Unused without a `gate` stage. |
| `needsHuman` | `kfactory:needs-human` | The issue was handed to a person. |

Set any of them; the others keep their defaults. Each label is non-empty, one line, at most 50
characters, without commas, and all four differ.

## `checks`

| Key | Default | Rule |
| --- | --- | --- |
| `required` | `[ci, security-scan]` | Exact CI check names that must pass on the head. At most 10, each at most 50 characters, no duplicates. |

Use the names a pull request actually reports. Watch matrix jobs, reusable workflows,
conditional jobs and external providers.

A required job must not be conditional. A check that GitHub skipped never ran, so it does not
count as passed, and the issue goes to a person. That includes a job with an `if:` that leaves
out draft pull requests (the factory works on a draft), and a job whose `needs:` failed while the
failed job is not itself required. A check that ran and reported `neutral` counts as passed.

## `limits`

| Key | Default | Range | Meaning |
| --- | --- | --- | --- |
| `rounds` | `3` | 1 to 10 | Author rounds before the issue goes to a person. |
| `checksTimeoutSeconds` | `1800` | 60 to 86400 | How long to wait for the required checks after the route is set. |
| `replyWaitSeconds` | `60` | 0 to 3600 | How long the gate waits after a person's newest comment on the issue before it reads the reply, so that the answer can span several comments. Each new comment restarts the wait; `0` reads it at once. |

## `stages`

`stages` is required and lists the whole pipeline; a stage you leave out does not run. The vocabulary and its order are fixed: `gate`, `author`, `route`, `checks`, `review`,
`decide`. Each appears at most once. `checks` and `decide` are written bare; the others name
roles. `author`, `checks` and `decide` are required.

| Stage | Names | Left out |
| --- | --- | --- |
| `gate` | one role of kind `gate` | A labelled issue goes straight to the author. The issue body, as it was when the first author turn was queued, is posted as the acceptance criteria. |
| `author` | one role of kind `author` | Required. |
| `route` | one role of kind `router` | The class is exactly what the policy rules give. |
| `checks` | (bare) | Required. |
| `review` | a list of 0 to 6 roles of kind `reviewer` | `review: []` or no stage: the change goes from checks to decide. With no `security: true` reviewer the route is always human. |
| `decide` | (bare) | Required. |

A role name is a lowercase letter, then up to 19 lowercase letters, digits or dashes, not
ending in a dash. No role may be named by two stages. A reviewer cannot be called `route`,
`decision` or `definition`, because its status context is `kfactory/<role>`.

### The router

The starter includes the router. It reads the patches for each head. It can
recognize a security update in any ecosystem without a manifest list. Automatic
patch merges require every security reviewer to verify the same isolated fix on
the current head and cite evidence for the same advisory. Use `protected_paths` or `sensitive_paths` only for mandatory
review, including comments; it holds while the install does not list `sensitive` in `merge.autoClasses`. The factory always protects `.kfactory/**`.

The router uses the security model. The operator can select the strongest available
code reasoning model with `stepModels.router`. A platform template supplies its own
model and prompt. When you edit the stages, keep the router in this position:

```yaml
stages:
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
```

## Roles

Every role a stage names has its own complete file, `.kfactory/roles/<role>.yaml`, with at least
`kind` and `prompt`; a missing file is an error. Nothing is filled in from elsewhere: the file is
the role. Role files that no stage names are ignored. The starter writes `spec-gate`, `author`,
`router`, `acceptance-tester` and `security`. See [Roles](../role-files) for the keys and
examples.

## Policy

The route policy, in `.kfactory/policy.yaml`: which paths are protected or sensitive, which are
dependency manifests, and what may take the `low` class. The file is optional,
keys you leave out keep their defaults, and a list you give replaces the default list. See
[Route policy](../policy).

## The issue spec

`.kfactory/issue-spec.md` says what an issue must contain, what it must not, and what the gate should
do when it breaks a rule. It is plain Markdown for people and for the gate, at most 16 KiB. The
starter asks for a problem, the desired behaviour and acceptance criteria, and keeps technical
decisions, root-cause theories and estimates out.

- The gate checks every issue against it and names the requirement behind each question. It asks
  when a rule is broken, also when the behaviour could be guessed.
- The gate's comment ends with "Checked against the issue spec at" and a short commit, so you can see
  which version applied.
- Like the rest of `.kfactory/`, it is read from the default branch, and a change to it always goes to
  a person.
- The file is optional. Without it the gate judges only whether an issue is clear enough to build.
  An empty file counts as none. A file over 16 KiB, or one that is not UTF-8 text, is an error.

A repository set up before the issue spec existed needs the file and
[a newer spec gate prompt](../role-files#updating-an-existing-repository).

## `features`

| Key | Default | Range | Meaning |
| --- | --- | --- | --- |
| `parallel` | `1` | 1 to 5 | How many sub-issues of one parent issue are built at the same time. |

Building an issue from its sub-issues needs both this key and the operator's switch (`features.enabled` in
the Helm values). Without `features` in `factory.yaml` a labelled issue is built on its own; `features: {}`
turns it on with the default. With more than one at a time, sub-issues that touch the same
files are more likely to conflict; say in GitHub which one is blocked by which.

## `startApproval`

`startApproval: codeowners` starts the factory on an issue only when a user named in the
repository's `CODEOWNERS` file applied the trigger label. Use it on a
[public repository](../../operations/public-repository), where anyone can open an issue. Left out, anyone who can
apply the label starts the factory.

- The user can be named for any path, and needs write access, as GitHub asks of a code owner. Teams and
  email addresses do not count: name the users.
- `CODEOWNERS` is read from the default branch. Without a user in it, no issue starts.
- The approval is for the issue as it was. When anyone but a code owner then edits the title or body, the
  issue pauses until a code owner removes the label and applies it again.
- For a [feature](../../concepts/how-it-works#feature-branches), the label on the parent approves its
  sub-issues too.

When you turn it on, open issues that someone else labelled pause until a code owner labels them again.

## `tooling`

The images the agents run in, one per kagent runtime (`claude`, `codex`, `kagent`): the runtime's
image with the project's linters, compilers and test tools added, pinned by digest. Left out,
the agents run in the runtime images as they are. The install must allow the image's registry. See
[Tooling images](../tooling).

## Defaults and ownership

- **Settings** (a label, a check name, a limit, a policy key) left out of `factory.yaml` or
  `policy.yaml` take the default in the tables above. The starter writes them out so you can see and
  edit them, with `low.test_paths` as a comment.
- **Lists** (`stages`, `checks.required`, every policy path list) you give replace the default
  list as a whole.
- **Roles** have no defaults beyond `model: default` and `security: false`: the prompt in the
  file is the prompt the agent gets.
- **kfactory never edits the files.** Upgrading the binary or the chart leaves the definition as
  it is. Changes to the starter in a newer release reach a repository only if you copy them in.
- **Install settings win.** Automatic merging and [platform AgentTemplates](../../operations/platform)
  are set by the operator. When a template is bound, it supplies the actual prompt, tools and
  model; `config resolve` shows only the repository side.

## Validation

Check the files from a checkout before merging them:

```sh
kfactory validate --hints
kfactory config resolve
```

`config resolve` prints the fully expanded definition as JSON, full prompts included: the
same document the controller publishes in the ConfigMap `kfactory-definition`. Use the same
binary version as the controller.

In CI, run the controller's own loader from the image:

```sh
docker run --rm -v "$PWD/.kfactory:/repo/.kfactory:ro" <image> validate /repo
```

It exits 0 when the files are valid, and 1 with one line naming the file and key when they are
not. A checkout without `.kfactory/factory.yaml` fails too, with a message that points to
`kfactory init`.

On the cluster, the controller sets the commit status `kfactory/definition` on the default
branch head: `success` (`valid: repository`), or `failure` with the message. With an invalid
or missing definition it keeps the last valid one for issues already in flight and starts no
new issue.
