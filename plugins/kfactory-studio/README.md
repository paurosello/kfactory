# kfactory Studio

A plugin for Claude Code and Codex that turns an idea into GitHub issues a kfactory factory can
work on. It holds two skills:

| Skill | What it does |
|---|---|
| [blueprint](skills/blueprint/SKILL.md) | Asks a few questions, writes one issue or a feature split into sub-issues, and shows it in the browser. |
| [check](skills/check/SKILL.md) | Checks the blueprint against the repository's `.kfactory/issue-spec.md`, in a fresh agent. |

The skills need the `kfactory` binary on the path, and sending a blueprint needs a signed-in `gh`.
They need no access to the cluster.

## Install

`kfactory init` offers to do this for a new repository. By hand, run the commands from the
repository.

Claude Code, for everyone in the project:

```sh
claude plugin marketplace add paurosello/kfactory --scope project
claude plugin install kfactory-studio@kfactory --scope project
```

This writes `.claude/settings.json`. Commit it. Everyone else still runs the same two commands
once in their own clone.

Claude Code, for your user only:

```sh
claude plugin marketplace add paurosello/kfactory --scope user
claude plugin install kfactory-studio@kfactory --scope user
```

Codex, for your user only:

```sh
codex plugin marketplace add paurosello/kfactory
codex plugin add kfactory-studio@kfactory
```

Codex, for everyone in the project: Codex installs plugins for a user only, but it reads skills
from `.agents/skills/` in a repository. Copy the two folders in [skills/](skills) there and commit
them. Nobody else has to install anything. The copies do not update by themselves. With the plugin
installed for your user as well, Codex lists each skill twice.

## What has been checked

The Claude Code commands were run with version 2.1.355 and the Codex commands with version 0.179.0,
against a local copy of this catalogue and not against the one on GitHub. The tests in `plugins/`
check that the manifests, the catalogues and the skills agree.
