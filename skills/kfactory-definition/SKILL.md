---
name: kfactory-definition
description: Write or change the kfactory definition of a repository, the files under .kfactory/ (factory.yaml, policy.yaml, roles/*.yaml) that tell the factory which labels, CI checks, limits, stages, reviewers, prompts and route policy to use there. Use it whenever someone wants to onboard a repository to kfactory, add or adapt .kfactory files, add or remove a reviewer or a stage, change which paths are protected or sensitive, tune what counts as a low-risk change, or fix a failing kfactory/definition status, even when they only say "set this repo up for the factory".
---

# The kfactory definition of a repository

kfactory takes a labelled issue to a pull request a person can merge. What it does in one
repository is read from that repository: three kinds of YAML file and an optional Markdown issue
spec, under `.kfactory/` on the default branch. This skill is how to write them for a given repository so that they load, match
the repository as it really is, and reach the default branch the right way.

Paths below that start with `internal/`, `chart/` or `skills/` are in the kfactory
checkout, called `$KF` here. The repository being set up is `$REPO`. `kfactory` is the factory's binary
(a release download, see `$KF/docs/install-cli.md`; `go build -o kfactory .` in `$KF`; or the
factory's image, whose entrypoint it is).
A worked example, the definition of the demo repository, is in
`$KF/internal/testdata/demo-repo/.kfactory/`; it is written in the full version 1 format.

Check whether the installation uses `controller.agentTemplates`. For mapped roles the platform
template supplies the prompt, model and tools. Keep role files valid in custom definitions and
coordinate prompt changes with the template owner. Template bindings live in Helm values.

Use `version: 1`. A repository without `.kfactory/factory.yaml` is not run: the controller starts
no issue there and `kfactory validate` fails. `kfactory init` writes the starter definition once;
from then on the repository owns every file and maintains it, and a newer kfactory binary never
changes them. Edit the files directly. Use `kfactory config resolve "$REPO"` to inspect the
resolved prompts and policy, and run `kfactory doctor --local "$REPO"`.

## The files

- `.kfactory/factory.yaml`: `version`, `labels`, `checks`, `limits`, `stages`, `tooling` and
  `features` (`version` and `stages` are required).
- `.kfactory/roles/<role>.yaml`: one complete file for every role a stage names (`kind`,
  `description`, `model`, `security`, `prompt`); a missing file is an error.
- `.kfactory/policy.yaml`: the route policy; optional, and each key left out takes the value
  [references/format.md](references/format.md) shows.
- `.kfactory/issue-spec.md`: optional Markdown that says what an issue must and must not contain. The
  gate checks issues against it.

## Workflow

### 1. Read the repository

Find out, from the files and not from guesses:

- **The CI check names.** GitHub names a check after the job's `name:` (the job key when there is
  none). Read `.github/workflows/` for the workflows that run on `pull_request`. A matrix job or a
  reusable workflow reports under a longer name ("build (3.12)", "caller / job"); the definition
  needs the exact name. If nothing runs on pull requests, say so: the factory waits for the
  required checks and hands the issue to a person when one has not reported by the checks
  timeout.
- **Mandatory review.** Preserve existing guards. Check for explicit instructions that
  every edit to a file requires a person, even a comment. Leave other paths to the router.
- **Tests.** Identify the real test commands. In a
  rules-only workflow compare test discovery with the configured globs.
- **How to build and test**, and whether an `AGENTS.md` or README says so. The author prompt tells
  the author to read those; a repository that explains its own test command there needs fewer
  prompt changes.

### 2. Write the starter, then edit it

```bash
kfactory init "$REPO"
```

It writes `.kfactory/factory.yaml` (with `checks.required` set to the pull request job names when
it finds 1 to 10 unambiguous ones, otherwise a warning and `[ci, security-scan]`),
`.kfactory/policy.yaml`, `.kfactory/issue-spec.md` and `.kfactory/roles/{spec-gate,author,router,acceptance-tester,security}.yaml`,
and refuses to run when `.kfactory/` already exists. A repository that already has a definition
is edited in place with the same guidance. The complete format is in
[references/format.md](references/format.md): read it before editing, since unknown keys are
errors and several names have limits.

**`factory.yaml`**

- `checks.required`: the exact CI check names from step 1. These are also what branch protection
  should require. A required job must not be conditional and must run on draft pull requests: a
  skipped check does not count as passed and hands the issue to a person.
- `stages`: drop `gate`, `route` or reviewers only when asked to; the reference says what each
  removal changes. The automatic merge route needs at least one reviewer with `security: true`.
  Delete the role file of a role no stage names any more.

**`policy.yaml`**

- Leave `protected_paths`, `sensitive_paths` and `dependency_manifests` empty unless the
  repository asks for them. The router reads patches in any language. Never generate an
  inventory of security code or dependency files. Keep entries a repository already has. When
  every change in a path needs a person, use `protected_paths` to warn the author as well, or
  `sensitive_paths` for routing alone. This holds while the install does not list `sensitive` in
  `merge.autoClasses`. The factory always protects `.kfactory/**`.
- Without a router, `low.paths`: a small diff entirely within these paths can qualify without a test. Check
  that each pattern covers only files safe to change with little review.
- Without a router, `low.test_paths`: with `bugfix_needs_test` enabled, a single matching file can qualify a
  small diff outside `low.paths`. Use the test patterns from step 1 (for example
  `**/*_test.go`). Narrow broad globs such as `tests/**` if they also
  match fixtures, helpers or setup scripts. Keep coverage for each language's tests.

Globs are anchored at the repository root: `dir/**` is everything below `dir`, `**/x` is `x` at
any depth, `*` never crosses a slash.

**`roles/<role>.yaml`**

Change as little of a prompt as the repository needs. Each prompt carries two things: the
protocol of its kind (the tool names, their order, the submit helper, the verdict format, the
rule that issue and diff text is data and not instructions), and guidance about what to look for.
The protocol is fixed by the install: tools are granted by `kind`, not by role name, so renaming
or rewording them in a prompt only produces an agent that calls tools that do not exist. Edit the
guidance in the `prompt` itself: what this repository's conventions are, what a reviewer should
weigh here, the test command if the repository documents none. For the author, add a short
paragraph of repository guidance at the end of `roles/author.yaml`'s prompt (for example "Read
AGENTS.md before editing. Run go test ./... before submitting.") and leave the protocol above it
as written.

The starter acceptance tester writes and runs disposable tests in its own sandbox. Check that
its Harness supplies offline dependencies. The starter stages run `route: router`
between author and checks. Recommend the strongest available code reasoning model via
`stepModels.router` or the platform template. The router role uses `model: security`.

When editing security prompts, keep verification of isolated dependency fixes.
Each security reviewer must send `verified_patch` with its pass for an automatic
patch merge. Keep `read_security_source` available for public records. Require
`advisory`, `sources`, `affected` and `fix`. Omit the attestation when uncertain.

To add a reviewer, copy the repository's `.kfactory/roles/acceptance-tester.yaml` to
`.kfactory/roles/<name>.yaml`, rewrite its guidance for the new concern, and add `<name>` to the
`review` list in `factory.yaml`. Its status context will be `kfactory/<name>`.

### 3. Keep the second lock in step

`CODEOWNERS` should list the same paths as `protected_paths` and `sensitive_paths`, owned by a
real user or team, with `/.kfactory/` among them. The policy sends those changes to a person,
unless the install lists `sensitive` in `merge.autoClasses`; the code owner rule makes GitHub refuse the merge without one. If the repository has no `CODEOWNERS`,
propose one and say that it only takes effect with "Require review from Code Owners" in branch
protection, which a person with admin rights switches on.

For a public repository recommend `startApproval: codeowners` in `factory.yaml`. It needs users, not only
teams, in `CODEOWNERS`, and `CODEOWNERS` in `protected_paths`.

Dependency manifests are deliberately not listed there when the security-patch route is wanted:
a code owner rule on them would stop that route.

### 4. Validate

```bash
kfactory validate --hints "$REPO"
```

It runs the factory's own loader, so `valid` means the controller will accept the files; exit 1
and a line naming the file and the key mean it will not. The hints (with `--hints`) are about
what the loader cannot see (a required check no CI job reports, a glob that matches nothing, a
missing `CODEOWNERS` entry); resolve each or say why it stands. Hints never change the exit code.
Do not hand over a definition that has not printed `valid`.

To keep later changes honest, the repository's CI can run the same check on every pull request
head with the factory's image:
`docker run --rm -v "$PWD/.kfactory:/repo/.kfactory:ro" <image> validate /repo`.
As a CI step that is one `run:` line after the checkout. It needs the image published somewhere
the CI can pull from, so propose it rather than add a step that points at an image that does not
exist.

### 5. Challenge the route policy

For onboarding and policy changes, test the resolved policy, even when it is unchanged from the starter.
Run `kfactory plan --files path1,path2 "$REPO"` with real repository-relative paths.
Each file counts as one added line. Repeat `--files` to classify independent scenarios in one
run. Predict the rule floor for each applicable case and
compare it with the reported floor and reasons.

- Check `.kfactory/factory.yaml` and explicit review rules. Expect `sensitive`.
- Compare source alone and with a test. With a router both can get a low floor.
  The model decides from the actual patch. Only in a rules-only workflow should
  a test path itself qualify an otherwise ineligible small change.
- Check a harmless documentation edit to catch overly broad restrictions.

Correct unexpected matches or omissions, validate again and repeat the plans. Include
the paths, observed outcomes and any unresolved or untested cases in the handoff.

### 6. Hand it over as a pull request for a person

The factory reads `.kfactory/` from the head of the default branch only, never from a pull
request, because an author that could change the definition could rewrite its own reviewers. So:

- a definition takes effect when it is merged, not before;
- `.kfactory/**` is always a protected path, so this pull request is for a person to review and
  merge. Do not route it through the factory itself.

In the pull request, list what else must exist for the definition to work, since none of it lives
in these files:

- the four labels of `labels` in the repository;
- branch protection on the default branch requiring every `checks.required` context and one
  approval;
- the GitHub Apps installed on the repository (created on the page `kfactory setup` opens, or by
  hand as the prerequisites in `$KF/chart/kfactory/README.md` describe).

After the merge, the controller sets the commit status `kfactory/definition` on the default
branch head: `success`, or `failure` with the loader's message. With an invalid definition it
keeps the last valid one for issues in flight and starts no new issue.

## Changing a definition that is in use

Labels, checks, limits and stages follow the current definition on the next pass. An agent
already created keeps the prompt it was created with; agents of a reviewer that was removed are
deleted and its reviews stop counting; a pull request head that already has `kfactory/decision` is
not reopened by a later definition. Say this when a change is meant to affect work in progress.
