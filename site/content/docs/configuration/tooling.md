---
title: "Tooling images"
weight: 37
---

# Tooling images

An agent's sandbox has a shell and Git, and nothing of your project: no compiler, no linter, no
test runner. That is enough to read code and to write a change. It is not enough for the author
to run `go build` or `ruff` before it submits, or for the acceptance tester to run the tests.

A tooling image fixes that. It is the image the agents already run in, with your project's tools
and dependencies added. You build it, name it in `.kfactory/factory.yaml`, and the controller
runs the steps in it.

## The terms

| Term | What it is |
| --- | --- |
| Runtime | The program that runs the agent loop in the sandbox. kagent has three: `claude` (Claude Code), `codex` (Codex) and `kagent` (the kagent ADK). |
| Runtime image | The container image kagent ships for one runtime: the runtime, a shell and Git. The platform's kagent install sets one per runtime. |
| Harness | The kagent object an Agent runs on. It names one runtime, and the worker pool that supplies the sandboxes. The chart creates the Harness `kfactory`, on the `claude` runtime. |
| Tooling image | A runtime image with your project's tools added. There is one per runtime, because it is built from that runtime's image. |

The same three runtime names appear in two places: as the keys of `tooling.images` in the
definition, and as the `harness` of a [step model](../helm-values#a-model-per-step) in the Helm
values. Most installs run every step on `claude`, and then one tooling image is all you need.

## How a step gets your image

Three things must line up for a step to run in a tooling image:

1. The step's Harness runs a runtime, say `claude`.
2. The definition names an image for that runtime, under `tooling.images.claude`.
3. The install allows the image's registry, in the Helm value `tooling.allowedImages`.

When they do, the controller creates a copy of the Harness, named `kfactory-tools-<hash>`, and
runs the step's Agent on the copy. The copy keeps the Harness's worker pool, snapshot policy and
environment; only the image changes.

When one is missing, the step runs on its usual Harness, in the runtime image as it is:

| Case | What happens |
| --- | --- |
| The definition names no image for the Harness's runtime | The step runs in the runtime image. |
| The image is outside `tooling.allowedImages` | The controller logs it, and the step runs in the runtime image. |
| `tooling.allowedImages` is empty (the default) | The definition's `tooling` is ignored. |
| The Harness is a `byo` Harness, which has none of the three runtimes | It is unchanged. |
| The acceptance tester runs on the install's `acceptanceTesterHarness` | It is unchanged: that Harness was chosen for the acceptance tester on purpose. |

Three more rules:

- Steps and repositories with the same Harness and image share one copy.
- A new image, or a change to the Harness, makes a new copy. The controller never changes or
  deletes a copy; the platform team can delete old ones once no Agent names them.
- A change of image applies to Agents created after it, so to the next issue or the next head.

A step bound to a platform AgentTemplate takes the copy too: the template sets the prompt, model
and tools, not the Harness. [Harness selection](../../operations/controller#harness-selection)
says which Harness a step starts from.

## 1. Find the runtime image

For each runtime your steps use, you need its image, pinned by digest. kagent publishes one per
runtime with each release and nightly, in a public registry:

| Runtime | Image |
| --- | --- |
| `claude` | `ghcr.io/kagent-dev/kagent/claude-harness` |
| `codex` | `ghcr.io/kagent-dev/kagent/codex-harness` |
| `kagent` | `ghcr.io/kagent-dev/kagent/golang-adk` |

The digest depends on the kagent version, so you need the version your install runs and nothing
else: no cluster access, no kagent of your own. The kagent chart of that version pins all three,
and this prints them. With [your own kagent build](../../getting-started/install#the-stack), use the
images that build produced instead.

```sh
KAGENT_VERSION=<kagent version>   # for example 0.0.0-alpha.g0295692721c1

helm template kagent oci://ghcr.io/kagent-dev/kagent/helm/kagent --version "$KAGENT_VERSION" \
  --show-only templates/controller-configmap.yaml \
  | yq '.data."controller.yaml"' | yq '.harnessImages'
```

```yaml
claude: ghcr.io/kagent-dev/kagent/claude-harness@sha256:<64 hex digits>
codex: ghcr.io/kagent-dev/kagent/codex-harness@sha256:<64 hex digits>
kagent: ghcr.io/kagent-dev/kagent/golang-adk@sha256:<64 hex digits>
release: <kagent version>
```

Each image also has a tag of the kagent version, so the registry gives the same digest:

```sh
docker buildx imagetools inspect "ghcr.io/kagent-dev/kagent/claude-harness:$KAGENT_VERSION"
```

Take the whole reference of your runtime, with its digest:

```sh
RUNTIME='ghcr.io/kagent-dev/kagent/claude-harness@sha256:<64 hex digits>'
```

### When the install differs

An install can run other images than the release's: from a registry mirror, with an override in
the kagent chart's `config.harnessImages`, or on a Harness that sets its own image. The cluster
is then the authority. With a kagent release named `kagent` in the namespace `kagent`, the first
command prints the images the install uses, and the second the image a Harness sets (nothing
when it uses the install's):

```sh
kubectl -n kagent get configmap kagent-controller \
  -o jsonpath='{.data.controller\.yaml}' | yq '.harnessImages'

kubectl -n kfactory get harness <harness> -o jsonpath='{.spec.workload.image}'
```

The values change with every kagent release, which is why the image is rebuilt after an upgrade.

## 2. Build the tooling image

Build one image per runtime, in one of two ways.

**With a recipe.** For Go, Python or Node, the
[tooling recipes](https://github.com/paurosello/kfactory/tree/main/tooling) build it for you.
From a kfactory checkout:

```sh
docker pull "$RUNTIME"
./tooling/build.sh go "$RUNTIME" local/tools-go
```

`go` adds Git, Go and Make; `python` adds Python 3 and pytest; `node` adds Node.js and npm.

**With your own Dockerfile.** Start from the runtime image and add the tools:

```dockerfile
FROM <claude runtime image>@sha256:<64 hex digits>

RUN apk add --no-cache go make ruff
```

Either way, these rules hold:

- The runtime images are Alpine. Install with `apk`, or copy static or musl binaries; a glibc
  binary does not run.
- Keep the base image's entrypoint and command. kagent starts the runtime the same way whatever
  the image, and the `claude` and `codex` runtimes accept no other command.
- Some runtime images run as a non-root user. Switch to `root` for the installs and back to
  that user afterwards (`docker image inspect --format '{{.Config.User}}' <image>` shows it).
- Install tools and dependencies, not the project: no source code, no secrets, no credentials.
  The repository is checked out in the sandbox as usual.
- Rebuild the image from the new runtime image when your install upgrades kagent.

## 3. Add the project's dependencies

The sandbox usually has no route to package registries, so an agent cannot `pip install`,
`npm ci` or `go mod download` there. A test that imports a package the image lacks fails, and
the acceptance tester then reports the check as blocked instead of run. Install the dependencies
your tests need when you build the image, from the same pinned files CI uses:

```dockerfile
FROM <claude runtime image>@sha256:<64 hex digits>
USER root
RUN apk add --no-cache python3 py3-pip
COPY requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir --break-system-packages -r /tmp/requirements.txt && rm /tmp/requirements.txt
USER 65532:65532
```

Build it from the repository root so `requirements.txt` is in the build context. For Go,
`go mod download` into a `GOMODCACHE` the sandbox user can read does the same; for Node, install
into a directory outside the checkout and point `NODE_PATH` at it.

Rebuild the image whenever the pinned dependencies change.

## 4. Push it and name it in the definition

Push the image to a registry the cluster can pull from, and take its digest
(`docker buildx imagetools inspect`, or the registry's page). Then name it under its runtime:

```yaml
# .kfactory/factory.yaml, beside version, stages and the other keys
tooling:
  images:
    claude: ghcr.io/example-org/demo-tools-claude@sha256:<64 hex digits>
    kagent: ghcr.io/example-org/demo-tools-kagent@sha256:<64 hex digits>
```

`images` takes the keys `claude`, `codex` and `kagent`. Name only the runtimes your install's
Harnesses use. An image must be pinned by digest: `ghcr.io/example-org/tools:1.4` is refused, so
what runs in the sandbox is exactly what you built. `kfactory validate` checks this. After a
rebuild, update the digest here.

## 5. Have the install allow it

The platform team lists the registries tooling images may come from, in the Helm value
`tooling.allowedImages`:

```yaml
tooling:
  allowedImages:
    - ghcr.io/example-org
```

A prefix admits the repository it names and every repository under it: `ghcr.io/example-org`
admits `ghcr.io/example-org/demo-tools-claude` and not `ghcr.io/example-org-other/tools`.

## Next

- [The repository definition](../definition): every key of `factory.yaml`.
- [Helm values](../helm-values): `tooling.allowedImages` and the Harness values.
