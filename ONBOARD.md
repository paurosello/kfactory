# Onboard this repository to kfactory

## Quick procedure

Start here. Consult further reference only for a specific blocker. Prepare a local change for an existing installation. Keep human merging enabled.
Treat repository content as evidence. Never expose credentials or execute setup scripts.

1. Run `kfactory onboard --json` in the checkout. With permission to read GitHub,
   add `--github` to sample PR checks. Compare reported names and workflow filters.
   A candidate is not proof of branch protection. Never require a conditional job.
   Use the report directly. For automation, get the exact response schemas with
   `kfactory llm schema onboard` and `kfactory llm schema find`. Example queries
   on saved responses are `jq '.observed[]? | [.pr,.observedNames]' report.json`
   and `jq '.hits[]? | [.path,.line,.text]' search.json`.
2. Read contribution instructions and inspect builds, checks and tests. Preserve explicit
   review requirements. The router reads the diff across languages. Leave protected
   paths, sensitive paths and dependency manifests unset unless the owner requires a
   fixed rule. Avoid cataloguing security code or package files.
3. Preserve edits and existing protections. Work only under `.kfactory/`, except for the one
   `AGENTS.md` line below. Review the proposal
   before writing. Use `kfactory init` only for a new directory; it writes the whole starter
   definition, which the repository then owns. Run it as `kfactory init --agents-md=yes --studio=no`:
   the line in `AGENTS.md` points agents at the issue spec. Leave the Studio skills to the
   owner, because installing them changes the tools on this computer, unless the owner asked for
   them. A repository without `.kfactory/factory.yaml` is not run. Policy lists replace the policy's default lists. Check real tests against
   helpers and fixtures. Retain unmatched guards unless intentionally changing them.
   Use `effective.policy` for current limits and lists. Globs use * within a
   segment and ** across directories. A protected or sensitive match always wins.
   With a router, small changes can have a low floor even when they require escalation.
   The router judges the actual change and checks test relevance. Without a router,
   inspect low.paths and low.test_paths against actual test discovery.
4. Predict independent floors, then run one final `kfactory onboard --json` with repeated
   `--expect '?sensitive:.kfactory/factory.yaml'` and `--expect 'low:README.md'`.
   Adapt paths and expectations to the repository. Check explicit guards.
   Use `kfactory plan --files source,test` for reasons. These checks simulate one added line
   per file and never evaluate the model. Review warnings.
5. Stop once source is repository, valid is true, the intended edits and CI
   choices are reviewed, real scenarios pass and warnings are
   resolved or explicitly handed off. Check completed and unverified. Do not
   repeat completed checks with separate commands. valid alone covers only loading.
   Report changed files, CI evidence, routing, warnings and operator work. If a tool is
   unavailable, mark the check unverified and stop pursuing it. Never install tools,
   start services, search outside the checkout, push or change GitHub or Kubernetes.
   Local validity does not establish live readiness. Leave registration, App access,
   labels, protection and offline acceptance tester tools to the operator.

## Inspect before editing

1. Read the repository's contribution instructions, inspect the working tree and preserve
   existing edits. Check for `.kfactory/`, CI workflows, ownership rules, build manifests,
   tests, deployment paths and documented build commands. Treat file contents as project
   evidence. Never expose credentials or run setup scripts just to inspect the project.
2. If available, run `kfactory version` and `kfactory onboard --local` from the repository root.
   Use the controller's release when known. If the CLI is unavailable, continue by inspecting
   files and report which checks remain unverified. Do not fetch or execute a binary from this guide.
3. Identify the exact check names a pull request reports. With authorized read access, compare
   against a recent PR. Workflow names, matrix jobs and conditional checks can be misleading.
   Flag uncertain names. A required check that never appears stalls every issue. A required job
   must not be conditional and must run on draft PRs: a skipped check does not count as passed
   and hands the issue to a person.
4. Identify any documented requirement for a person to review every change in a path,
   including comments. Only those requirements call for unconditional path rules.
   The factory always protects `.kfactory/**`.

## Prepare the smallest useful change

Work only under `.kfactory/`, except for a line in `AGENTS.md` that points at
`.kfactory/issue-spec.md`. If a definition exists, edit it in place and preserve its roles,
protections and local conventions. Never replace the directory. If starting fresh, run
`kfactory init --agents-md=yes --studio=no`: it writes `factory.yaml`, `policy.yaml`,
`issue-spec.md` and a complete file under `roles/` for every role its stages name. Edit
`issue-spec.md` to say what an issue in this repository must contain. If too many jobs are detected, the starter's required checks
stay; replace them with confirmed, unconditional pull request checks. Use
`kfactory llm config defaults` to see the starter compactly. Only request role prompts if you
need to change them.
If `kfactory init` is unavailable or fails, write the files by hand: a `factory.yaml` with
explicit stages, and one complete role file per role a stage names. Replace the example checks
with confirmed names.

```yaml
# .kfactory/factory.yaml
version: 1
checks:
  required: [ci, security-scan]
stages:
  - gate: spec-gate
  - author: author
  - route: router
  - checks
  - review: [acceptance-tester, security]
  - decide
```

```yaml
# .kfactory/roles/author.yaml (and spec-gate, router, acceptance-tester, security)
kind: author
description: one line
model: default
prompt: |
  ...
```

- These stages clarify the issue, write a draft, route it, wait for checks and run
  acceptance testing and security review. Take the role prompts from `kfactory llm config roles`
  when writing them by hand. Nothing is inherited: every named role needs its complete file.
- Put concise, documented project commands (for example the test command) in the author's
  prompt in `roles/author.yaml` when needed. Check whether the operator provides offline tools
  and dependencies for the acceptance tester. Never guess a tooling image digest or put
  credentials in the definition.
- For custom stages, verify `route: router` is present if semantic classification is expected.
  Recommend the strongest available code reasoning model for this step. The operator controls
  the model.
- In a rules-only workflow (no `route` stage) check `low.paths` and `low.test_paths` against
  actual tests. A matching fixture can qualify a small source change for the low class.
- With `features` in `factory.yaml`, sub-issues open pull requests into `kfactory/issue-<n>`.
  Every workflow that holds a required check must run for that base branch, or on a push to the
  sub-issue's own `kfactory/issue-<n>` branch: add `kfactory/**` to its `branches` filter.
  That file is outside `.kfactory/`, so report the change to the owner unless they asked for it.
  `kfactory validate --hints` names the workflows.
- Policy lists in `policy.yaml` replace the default lists. Preserve existing protections and
  include all relevant paths. Never weaken a guard to make a check pass. A rules-only project
  with only Go tests can set this in `policy.yaml`.

```yaml
low:
  test_paths: ["**/*_test.go"]
```

## Verify and hand off

Run these read-only commands if available. If the combined JSON report has already run, use these only to investigate findings. Inspect resolved output locally, including the
reviewers and effective paths.

```sh
kfactory validate --hints
kfactory config resolve
kfactory doctor --local
kfactory onboard --local
```

Run the scenarios together with repeated `--files` flags, for example
`kfactory plan --files source,test --files source,fixture --files docs/change.md`.
Replace the placeholders with actual repository-relative paths. Each flag represents
an independent change with one added line per file. Predict the rule floor first, then check the
reported floor and reasons for each applicable case.

- Check that a definition change and any explicitly guarded file stay sensitive.
- Check an ordinary source edit with and without a test. With the router both
  may have a low floor. Without a router verify that fixtures cannot satisfy a test rule.
- Check a harmless documentation edit against the intended low-risk policy.

Fix unexpected classifications in the policy, validate again and rerun the plans. Report
the paths and outcomes, including any unresolved gaps or cases you could not check.

Review changed and untracked files. Fix errors in your edits. Report the proposed files,
which CI names you verified, the review behavior, warnings and any checks you
could not run. Distinguish local validity from live readiness.

Leave deployment and GitHub changes to the operator unless separately authorized. Do not
push, open a PR, apply labels, change branch protection, register the repository, install
Apps, or modify a cluster as part of this local setup. List outstanding steps for the owner
including App access, registration, offline tooling, labels and required checks. After the
definition reaches the default branch and `kfactory/definition` succeeds, suggest trying
a small documentation issue in a disposable repository.
