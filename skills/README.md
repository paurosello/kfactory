# Skills for agents setting up kfactory

For a one-time setup, paste this prompt into a coding assistant in the target checkout.

```text
Onboard this repository to kfactory using https://raw.githubusercontent.com/paurosello/kfactory/main/ONBOARD.md
Prepare a local change, validate it, and tell me what still needs an operator. Leave GitHub and the cluster unchanged.
```

To turn ideas into issues for a factory, install the
[kfactory Studio plugin](../plugins/kfactory-studio/README.md) instead.

The [standalone guide](../ONBOARD.md) also works without the CLI. For repeated use,
install the skills below.

Two skills an agent can follow to put a repository under the factory. Each is a folder with a
`SKILL.md` (when to use it, and the workflow) and any reference it reads.

| Skill | What it does |
|---|---|
| [kfactory-definition](kfactory-definition/SKILL.md) | Writes the starter `.kfactory/` files with `kfactory init`, edits them to fit the repository (`factory.yaml`, `policy.yaml`, `roles/*.yaml`) and checks them with the factory's own loader (`kfactory validate --hints REPO_ROOT`). |
| [kfactory-setup](kfactory-setup/SKILL.md) | Starts `kfactory setup`, the local page where a person creates the GitHub Apps, and helps with the step they are on. |

To make one available to an agent, copy or link its folder into the place its harness reads
skills from (for Claude Code, `.claude/skills/` in a project or in the home directory). The
skills need the `kfactory` binary on the path ([install it](../docs/install-cli.md)). `kfactory-setup`
also needs a signed-in `gh`, and `kubectl` with access to the cluster.

Platform AgentTemplate bindings are [installation settings](../chart/kfactory/README.md#platform-managed-agents);
they apply on top of any repository's definition.

The skills never handle App keys: a person creates the GitHub Apps on the page that `kfactory setup`
opens, or by hand as the prerequisites in [the chart README](../chart/kfactory/README.md) describe.

A repository without `.kfactory/factory.yaml` is not run by the factory. Begin with
`kfactory init` and `kfactory doctor --local`. `init` writes the starter definition once; from
then on the repository owns and maintains every file, and kfactory never changes them.

## What has been checked

- The definition skill's check is `kfactory validate --hints REPO_ROOT`: the same loader as the
  CI check (`kfactory validate /repo` in the image), plus the hints an agent needs while writing
  the files. The unit tests of `internal/validate` run it on the example definition
  (`internal/testdata/demo-repo/.kfactory/`), on a copy with a role file removed, on a folder
  without `.kfactory/` (which fails), and with `--hints` on a few small made-up trees that
  trigger some of the hints.
