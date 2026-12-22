---
title: "Onboard a repository"
weight: 15
---

# Onboard a repository

## Tell your AI to onboard this repo

Open your target repository in a coding assistant and paste this prompt.

```text
Onboard this repository to kfactory using `kfactory llm tasks onboard`.
If unavailable, read https://raw.githubusercontent.com/paurosello/kfactory/main/ONBOARD.md
Prepare a local change, validate it, and tell me what still needs an operator. Leave GitHub and the cluster unchanged.
```

[Read the instructions](https://github.com/paurosello/kfactory/blob/main/ONBOARD.md) or paste the file into an assistant without web access.
For a reproducible setup, replace `main` in the URL with a reviewed commit SHA.

## Set it up yourself

From the target checkout, start with a read-only preview. With the CLI on your PATH, run

```sh
kfactory onboard --local
```

If the repository has no `.kfactory/` yet, run `kfactory init`. It writes the starter
definition: `factory.yaml` (with `checks.required` set to your pull request jobs when it can
tell them apart), `policy.yaml`, `issue-spec.md` (what an issue must contain) and one file per role in `.kfactory/roles/`. From then on the
repository owns these files: edit them to fit, and no kfactory release changes them. Without
`.kfactory/factory.yaml` the factory does not run in the repository.

```sh
kfactory init
```

`init` then asks two questions. The first adds a line to `AGENTS.md` that points agents at the issue
spec. The second installs the kfactory Studio skills, which turn an idea into issues, for everyone
in the project or for your user only. In a script, answer with `--agents-md=yes|no` and
`--studio=project|user|no`. The [CLI reference](../../reference/cli#init) lists the commands it
runs for Claude Code and Codex, and what your teammates still have to do.

The starter's router reads patches in any language. Leave security and dependency
paths unset unless every edit must follow a specific rule. Check detected job names
against a real PR, then run

```sh
kfactory validate --hints
kfactory plan --files docs/greeting.md
kfactory onboard
```

The last command checks GitHub through `gh`. Only `onboard --apply` creates missing
labels. If the definition sets `features`, `validate --hints` also warns when a required check's
workflow does not run for feature branches. See [onboarding](../../reference/cli#onboard) and [the repository definition](../../configuration/definition) for details.
The controller reads the default branch, so merge reviewed configuration there.

Confirm the operator has registered the repository, installed the Apps and provided offline
tools for the acceptance tester through a [tooling image](../../configuration/tooling)
or [acceptance tester sandbox](../../operations/acceptance-tester-sandbox). If the platform is running,
[run your first issue](../first-issue) once `kfactory/definition` is green.
