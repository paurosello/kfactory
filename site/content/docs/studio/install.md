---
title: "Install the plugin"
weight: 10
---

# Install the Studio

You need:

- **Claude Code or Codex**;
- the **`kfactory` command** on your PATH ([install it](../../getting-started/install-cli));
- **GitHub CLI** (`gh`), signed in to an account that may open issues and set labels in the
  repository.

You do not need access to the cluster.

## While you set up a repository

`kfactory init` asks whether to install the Studio skills, and where:

- **project** (the default): for everyone who works on the repository. Commit the files it writes.
- **user**: for you, on this computer, in all your projects. Nothing is added to the repository.

It also asks whether to add a line to `AGENTS.md` that points agents at the issue spec, for agents
that open issues without the Studio. To answer both without being asked:

```sh
kfactory init --agents-md=yes --studio=project    # or --studio=user, --studio=no
```

## In a repository that is already set up

Claude Code, for your user:

```sh
claude plugin marketplace add paurosello/kfactory --scope user
claude plugin install kfactory-studio@kfactory --scope user
```

Codex, for your user:

```sh
codex plugin marketplace add paurosello/kfactory
codex plugin add kfactory-studio@kfactory
```

For the whole project:

- **Claude Code**: run the same two commands in the repository with `--scope project` and commit
  `.claude/settings.json`. Everyone else runs the commands once in their own clone.
- **Codex** has no project install of a plugin. Copy the two folders in
  [`plugins/kfactory-studio/skills`](https://github.com/paurosello/kfactory/tree/main/plugins/kfactory-studio/skills)
  to `.agents/skills/` and commit them.

## What you get

| Skill | For |
| --- | --- |
| `blueprint` | Any idea, small or large. This is the only one you need to know. |
| `check` | Checking a blueprint in a fresh agent before it is sent. `blueprint` runs it by itself. |

To change what an issue must contain, edit `.kfactory/issue-spec.md` in your repository, not the
skills: the Studio and the factory's gate both follow that file.

Next, [draw your first blueprint](../first-blueprint).
