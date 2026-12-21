---
title: "Tooling images"
weight: 37
---

# Tooling images

Each agent runs in a kagent sandbox whose image is the runtime: Claude Code, Codex, or the kagent
ADK. It has a shell and Git, and nothing of your project: no compiler, no linter, no test runner.
That is enough to read code and to write a change. It is not enough for the author to run
`go build` or `ruff` before it submits, or for the acceptance tester to run the tests.

A tooling image fixes that. You build it from the runtime image, add what your project needs, and
name it in `.kfactory/factory.yaml`. The controller then runs the steps in it.

## Build the image

For Go, Python or Node, start with the [tooling recipes](https://github.com/paurosello/kfactory/tree/main/tooling).
Use your installation's Alpine runtime digest. For example, from a kfactory checkout,
`./tooling/build.sh go "$RUNTIME" local/tools-go` builds a local image with Git, Go and Make
(`python` adds Python 3 and pytest, `node` Node.js and npm).
Add any project dependencies before running offline tests.

Start from the runtime image of the Harness your steps run on, and add the tools:

```dockerfile
# The runtime image your install's kagent uses for this runtime, by digest: the kagent chart's
# config.harnessImages, or ask the platform team.
FROM <claude runtime image>@sha256:<64 hex digits>

RUN apk add --no-cache go make ruff
```

- The runtime images are Alpine. Install with `apk`, or copy static or musl binaries; a glibc
  binary does not run.
- Keep the base image's entrypoint and command. kagent starts the runtime the same way, whatever
  the image; the Claude and Codex runtimes accept no other command.
- Some runtime images run as a non-root user. Switch to `root` for the installs and back to
  that user afterwards (`docker image inspect --format '{{.Config.User}}' <image>` shows it).
- Install tools and dependencies, not the project: no source code, no secrets, no credentials.
  The repository is checked out in the sandbox as usual.
- Rebuild the image when your install upgrades kagent, from the new runtime image.

## Install the project's dependencies too

The sandbox usually has no route to package registries, so an agent cannot `pip install`,
`npm ci` or `go mod download` there. A test that imports a package the image lacks fails, and
the acceptance tester then reports the check as blocked instead of run. Install the dependencies your
tests need when you build the image, from the same pinned files CI uses:

```dockerfile
FROM <kagent runtime image>@sha256:<64 hex digits>
USER root
RUN apk add --no-cache python3 py3-pip
COPY requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir --break-system-packages -r /tmp/requirements.txt && rm /tmp/requirements.txt
USER 65532:65532
```

Build it from the repository root so `requirements.txt` is in the build context, and rebuild it
(then update the digest in `factory.yaml`) whenever the pinned dependencies change. For Go,
`go mod download` into a `GOMODCACHE` the sandbox user can read does the same; for Node, install
into a directory outside the checkout and point `NODE_PATH` at it.

Push it, and take its digest (`docker buildx imagetools inspect`, or the registry's page).

## Name it in the definition

```yaml
# .kfactory/factory.yaml, beside version, stages and the other keys
tooling:
  images:
    claude: ghcr.io/example-org/demo-tools-claude@sha256:<64 hex digits>
    kagent: ghcr.io/example-org/demo-tools-kagent@sha256:<64 hex digits>
```

`images` takes a key per runtime: `claude`, `codex` and `kagent`. Name only the runtimes your
install's Harnesses use; a step on a runtime with no image runs in the runtime image as it is.
An image must be pinned by digest: `ghcr.io/example-org/tools:1.4` is refused, so what runs in
the sandbox is exactly what you built. `kfactory validate` checks this.

## What the install allows

The platform team lists the registries tooling images may come from, in the Helm value
`tooling.allowedImages`:

```yaml
tooling:
  allowedImages:
    - ghcr.io/example-org
```

A prefix admits the repository it names and every repository under it: `ghcr.io/example-org`
admits `ghcr.io/example-org/demo-tools-claude` and not `ghcr.io/example-org-other/tools`. With
the list empty (the default) the definition's `tooling` is ignored. An image outside the list is
logged by the controller, and that step runs in the runtime image.

## How it runs

kagent runs an Agent on a Harness, and a Harness names its runtime image. For each step, the
controller takes the Harness the step would run on, reads which runtime it runs, and when the
definition has an allowed image for that runtime, creates a copy of the Harness with your image:
`kfactory-tools-<hash>`. The copy keeps the Harness's worker pool, snapshot policy and
environment; only the image changes. The step's Agent runs on the copy.

- Steps and repositories with the same Harness and image share one copy.
- A new image, or a change to the Harness it copies, makes a new copy. The controller never
  changes or deletes these Harnesses; the platform team can delete old ones once no Agent names
  them.
- The acceptance tester keeps the install's `acceptanceTesterHarness` when one is set: that Harness was chosen for
  the acceptance tester on purpose.
- A step bound to a platform AgentTemplate takes the copy too: the template sets the prompt,
  model and tools, not the Harness. A `byo` Harness is unchanged.
- A change of image applies to Agents created after it, so to the next issue or the next head.

## Next

- [The repository definition](../definition): every key of `factory.yaml`.
- [Helm values](../helm-values): `tooling.allowedImages` and the Harness values.
