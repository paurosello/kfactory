# kfactory Studio

A plugin for Claude Code and Codex that turns an idea into GitHub issues a kfactory factory can
work on. It holds two skills:

| Skill | What it does |
|---|---|
| [blueprint](skills/blueprint/SKILL.md) | Asks a few questions, writes one issue or a feature split into sub-issues, and shows it in the terminal. |
| [check](skills/check/SKILL.md) | Checks the blueprint against the repository's `.kfactory/issue-spec.md`, in a fresh agent. |

The skills need the `kfactory` binary on the path, and sending a blueprint needs a signed-in `gh`.
They need no access to the cluster.

[Install the plugin for your user or project](../../site/content/docs/studio/install.md).
