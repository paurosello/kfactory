---
title: "Studio"
weight: 15
bookFlatSection: true
---

# kfactory Studio

The Studio turns an idea into clear GitHub issues, on your own computer, with the coding assistant
you already use. You say what you want in one line. The assistant reads the code, asks a few
questions and shows you the **blueprint**: the exact issues it would create. When it is right, you
send it, and the factory takes over from there.

The Studio is not part of the factory. The two share only GitHub issues and the repository's issue
spec (`.kfactory/issue-spec.md`), so each works without the other: you can write issues by hand for
the factory, or use the Studio to write good issues for people.

| | Studio | Factory |
| --- | --- | --- |
| Runs on | Your computer, in Claude Code or Codex | A Kubernetes cluster |
| Signs in to GitHub as | You, through `gh` | Three GitHub Apps |
| Produces | Issues | Pull requests |

- [Install the plugin](install)
- [Draw your first blueprint](first-blueprint)
- [Plan a feature](plan-a-feature) that is too big for one issue

> [!WARNING]
> The Studio is new. Unit tests cover it with a stand-in for `gh`; it has not sent issues to GitHub
> yet. Try it on a disposable repository. See [Project status](../status).
