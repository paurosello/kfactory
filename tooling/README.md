# Sandbox tooling images

Build one [Dockerfile](Dockerfile) target per language and Harness runtime.
Each starts from the Alpine runtime your kagent installation already uses.
It keeps the runtime's entrypoint and command, adds Git and the tools below,
and checks their versions as the original runtime user.

| Target | Tools | Suitable starting point |
| --- | --- | --- |
| `go` | Go and Make | Pure Go with standard library or vendored dependencies |
| `python` | Python 3 and pytest | Python tests with no other dependencies |
| `node` | Node.js and npm | JavaScript using Node's built-in test runner |

## Build locally

kagent publishes the Alpine runtimes as
`ghcr.io/kagent-dev/kagent/claude-harness`, `codex-harness` and `golang-adk`
(the `kagent` runtime). The kagent chart of your install's version pins their
digests, and this prints them without a cluster:

```sh
helm template kagent oci://ghcr.io/kagent-dev/kagent/helm/kagent --version <kagent version> \
  --show-only templates/controller-configmap.yaml \
  | yq '.data."controller.yaml"' | yq '.harnessImages'
```

An install with a registry mirror or its own `config.harnessImages` differs.
Read what it uses from the cluster, with a kagent release named `kagent` in
the namespace `kagent`:

```sh
kubectl -n kagent get configmap kagent-controller \
  -o jsonpath='{.data.controller\.yaml}' | yq '.harnessImages'
```

Set `RUNTIME` to the full reference of your runtime's line, including
`@sha256:` and 64 lowercase hex digits. Use a digest without a tag.
Have that image available locally for the target architecture. The build
host needs Docker with BuildKit and access to the base image's Alpine package
repositories. Check that the available versions match your CI environment.

From the kfactory checkout, choose one command.

```sh
./tooling/build.sh go     "$RUNTIME" local/tools-go
./tooling/build.sh python "$RUNTIME" local/tools-python
./tooling/build.sh node   "$RUNTIME" local/tools-node
```

The [helper](build.sh) reads the base image user with `docker image inspect`.
It passes only the Dockerfile to Docker. No checkout files enter the build
context. The output is a local tag. The script does not publish images.

Check your selected toolchain without network access. These commands override
the entrypoint for this check only.

```sh
docker run --rm --network none --entrypoint go local/tools-go version
docker run --rm --network none --entrypoint python3 local/tools-python -m pytest --version
docker run --rm --network none --entrypoint node local/tools-node --version
```

## Prepare for offline tests

The acceptance tester runs in a detached worktree and cannot install dependencies.
Run the project's actual tests offline as the runtime user before deploying.
Check that scratch directories and compiler caches are writable.

- **Go** — Commit a consistent `vendor/` and test with `go test -mod=vendor ./...`,
  or prefill a readable `GOMODCACHE` from `go.mod` and `go.sum` during the
  image build. Set `GOTOOLCHAIN=local` and `GOPROXY=off` for the offline check.
  Add C headers and a compiler if the project needs cgo.
- **Python** — Add the project's locked wheels at build time, for example in
  a virtual environment under `/opt`. Put its executable directory on `PATH`
  and include pytest in that environment. Check wheel compatibility with musl.
- **Node** — Install locked packages with `npm ci` at build time from reviewed
  manifests. Make the resulting modules available to each test worktree.
  For example, link its `node_modules` to the prepared directory in a
  disposable worktree. Check native addons against the runtime architecture.

For custom dependencies, adapt the build to supply only reviewed manifests
and dependency files as context. Keep project source and credentials out of
the image. Rebuild when locks or the base runtime change. Alpine package
versions can also change between builds.

## Use the image

After testing, publish through your normal release process. Put the **output
image digest** under the matching runtime key in `.kfactory/factory.yaml`,
for example `tooling.images.kagent` for the kagent ADK. Run `kfactory validate`.
The operator must allow its repository in Helm's `tooling.allowedImages`.
See [tooling configuration](../site/content/docs/configuration/tooling.md)
for examples and the dedicated acceptance tester Harness exception.

## Check the helper

Run `./tooling/test.sh` without Docker or network access. It uses a stand-in
for Docker to exercise the targets, input validation and user selection.
An image build is still needed to verify Alpine packages and runtime startup.
