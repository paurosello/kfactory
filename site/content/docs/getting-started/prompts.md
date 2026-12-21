---
title: "AI prompts"
weight: 5
---

# Start with your AI agent

Paste one prompt into a coding agent. Open the target repo for onboarding.
For cluster tasks, give the agent access to your deployment configuration.
It will check the target and show a plan before making live changes.

### Install the CLI locally

```text
Install the prebuilt kfactory CLI locally from paurosello/kfactory GitHub Releases.
Match my controller version if known, otherwise use the latest stable release.
Detect my OS and CPU. Verify the archive against SHA256SUMS from the same release
before extracting it. Install in ~/.local/bin, check PATH, and run kfactory version.
Stop if assets are missing or verification fails. Do not build from source or change
my cluster.
```

[Download and verify the binary yourself](../install-cli) on macOS or Linux.

### Prepare this repo for kfactory

```text
Onboard this repository to kfactory using `kfactory llm tasks onboard`.
If unavailable, read https://raw.githubusercontent.com/paurosello/kfactory/main/ONBOARD.md
Prepare a local change, validate it, and tell me what still needs an operator. Leave GitHub and the cluster unchanged.
```

### Install kfactory on a cluster

```text
Install kfactory on my Kubernetes cluster for a first repository. Follow “Install” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Check prerequisites and confirm the context and repo with me.
Wait for my approval of the plan, then install and verify.
```

### Add a repo to an existing installation

```text
Register this GitHub repo with my existing kfactory installation. Follow “Add a repository” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Confirm the repo and cluster. Preserve existing repos and versions.
Wait for my approval of the diff, then apply and verify all watched repos.
```

### Update kfactory to the latest stable release

```text
Upgrade my kfactory installation to the latest stable release. Follow “Upgrade” in
https://raw.githubusercontent.com/paurosello/kfactory/main/OPERATE.md
Show current and target versions, breaking changes and rollback steps.
Wait for my approval, then upgrade and verify.
```

### Ask a question

```text
Run kfactory llm to find the relevant documentation for the installed version.
If unavailable, use https://raw.githubusercontent.com/paurosello/kfactory/main/llms.txt.
Answer my question in plain language, cite the source and flag version differences. Make no changes.
My question is [your question].
```

If your agent cannot fetch URLs, give it a kfactory checkout and point it to the named file.
To pin the instructions, replace `main` with a reviewed commit SHA.
