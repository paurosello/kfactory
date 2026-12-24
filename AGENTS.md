# Working on kfactory

For user questions start with [llms.txt](llms.txt). For repository setup use [ONBOARD.md](ONBOARD.md).
For installation, registration and upgrades use [OPERATE.md](OPERATE.md).

kfactory is a proof-of-concept software factory on kagent OSS, built as one Go binary, `kfactory`,
with the subcommands `controller`, `mcp-server`, `validate`, `web`, `config resolve`,
`version`, `llm`, `setup`, `init`, `doctor`, `plan`, `onboard` and `blueprint`. Where each part lives:

- `main.go`: the binary's entry point; it parses the subcommand and calls the package that runs it.
- `guide.go`: `kfactory llm`, the offline reader of the documents that `llms.txt` indexes and of
  the command reference. `sources_gen.go` embeds those documents; `go generate .` writes it and
  `.dockerignore` from `llms.txt`.
- `internal/catalog/`: reads the `llms.txt` index and splits documents into sections; `generate/`
  is the generator behind `go generate .`.
- `internal/controller/`: `kfactory controller`, the reconciler that takes labelled issues through
  the stages of the definition by driving kagent Agents.
- `internal/server/`: `kfactory mcp-server`, the agents' MCP tools and the author's write path;
  `submit.sh`, the helper the author runs in its sandbox, is embedded and served by it.
- `internal/ghclient/`: the HTTP transport for calls to GitHub, which replaces dead connections.
- `internal/writepath/`: turns one submitted change into one commit through GitHub's API;
  `fakegithub/` is the in-memory GitHub its tests use.
- `internal/merge/`: the merge step (which route a pull request takes, and the merge itself).
- `internal/policy/`: the route rules and the Security patch check.
- `internal/definition/`: the loader of a repository's `.kfactory/` files; `starter/` is the
  starter definition, embedded in the binary, that `kfactory init` copies into a repository.
- `internal/validate/`: `kfactory validate`, the check of a repository's `.kfactory/` files.
- `internal/configcmd/`: `kfactory config resolve`, the resolved local definition.
- `internal/onboard/`: `kfactory setup` (the local page that creates the GitHub Apps), `init`,
  `doctor`, `plan` and `onboard`, including the
  `onboard --json` report for coding agents and its schema.
- `internal/blueprint/`: `kfactory blueprint`, which shows planned issues in the terminal
  and creates them with the user's own `gh`.
- `internal/dependency/`: cycle detection for blueprints and feature plans.
- `internal/cluster/`: the cluster model `kfactory web` shows: reading and watching Agents,
  installs, published definitions and KFactoryRuns, and parsing them into a snapshot.
- `internal/runs/`: the KFactoryRun types and their reader, shared by the controller and `kfactory web`.
- `internal/web/`: `kfactory web`, the read-only browser dashboard (see its `README.md`); the page
  it serves is embedded from `static/`.
- `internal/charttest/`: the chart tests of both charts (`helm template` and `helm lint`).
- `internal/testdata/golden/`: golden files that several packages' tests compare against.
- `internal/testdata/demo-repo/.kfactory/`: the definition of the example repository, kept as a
  test fixture. The example repository itself is a separate repository.
- `chart/kfactory/`: the Helm chart; its `README.md` covers installation and values.
- `chart/kfactory-platform/`: the Argo CD platform chart, one Application per registered
  repository.
- `tooling/`: the Go, Python and Node sandbox tooling images for the acceptance tester.
- `scripts/`: `install.sh` (checks and installs the local chart), `e2e.sh`, and `release.sh` and
  `checksums.sh` for the release archives.
- `skills/`: skills for an agent setting up a repository or an installation.
- `plugins/kfactory-studio/`: the Studio plugin for Claude Code and Codex.
  `.claude-plugin/marketplace.json` and `.agents/plugins/marketplace.json` list it.
- `testdata/e2e/`: the cluster objects `scripts/e2e.sh` applies.
- `ONBOARD.md`, `OPERATE.md`, `llms.txt`: the entry points for coding agents (repository setup,
  cluster operation, questions); `kfactory llm` serves them offline.
- `docs/`: `CONTRACT.md`, the CLI reference (`cli.md`), the CLI install, onboarding,
  controller and release readiness guides, and images.
- `site/`: the documentation site (Hugo, its own `go.mod` for the theme). Pages are in
  `site/content/docs/`; `cd site && hugo server` previews it.

`docs/CONTRACT.md` is the contract for names and interfaces. Keep it in step with any change to
behaviour, names or interfaces, in the same commit, and the same for the READMEs (the root one,
the chart's, `internal/web/README.md`, `skills/`),
the CLI reference `docs/cli.md` (a test requires a section for every subcommand) and the pages of `site/`
that describe it (Helm values, environment variables, the definition format, the CLI). `CHANGELOG.md` is written
by release-please from the commit messages: never edit it by hand, write the commit message instead.

## Commit messages

Every commit follows [Conventional Commits](https://www.conventionalcommits.org/): a subject line
`type(scope)!: summary`, a blank line, a body. The scope is optional.

| Type | Use for | In the changelog | Next version (before 1.0) |
| --- | --- | --- | --- |
| `feat` | Something a user can now do or see | Features | minor |
| `fix` | A user-visible bug fixed, dependency updates | Bug Fixes | patch |
| `perf` | Faster or smaller, same behaviour | Performance Improvements | patch |
| `refactor`, `test`, `docs`, `build`, `ci`, `chore`, `style` | Everything else | not listed | none |

A `!` after the type, or a `BREAKING CHANGE:` footer, marks a breaking change; before 1.0 it bumps
the minor version. The `feat` and `fix` subjects are the release notes, so write them for someone
who installs or runs kfactory, not for someone who reads the code: "fix: keep the issue branch when
the author declines", not "fix: check err in reconcile.go". One change per commit, so that each line
of the changelog is one change.

## Checks

```sh
gofmt -l .         # must print nothing
go vet ./...
go test ./...      # unit tests against in-memory fakes; nothing runs against a cluster
scripts/e2e.sh     # starts a throwaway API server with kwokctl and runs the built binary's
                   # validate and web against it (needs kwokctl, kubectl, go, jq and curl)
```

Run the first three before every commit. After changing the links in `llms.txt`, run
`go generate .` and commit `sources_gen.go` and `.dockerignore`; CI fails when they are stale.
Some tests skip rather than fail when a tool is missing:
the chart test (`internal/charttest`) needs `helm` on the path, the `submit.sh` tests
(`internal/server`) need a POSIX shell, `git`, `tar`, and `curl` or `wget`, the acceptance tester's
checkout test (`internal/definition`) needs `sh`, `git` and `mktemp`, and one test of
`internal/blueprint` needs `ps`. A skipped test checked
nothing, so install the tools when the change touches the chart or `submit.sh`.

Run `scripts/e2e.sh` as well when the change touches what `kfactory web` reads from the cluster, or
`validate`.

## Rules

- The starter definition lives in `internal/definition/starter/` and is embedded in the binary.
  `kfactory init` copies it into a repository once; from then on the repository owns its files.
  There is no default definition at run time: a repository without `.kfactory/factory.yaml` is
  not run. Changing the starter changes only what `kfactory init` writes next.
- `internal/server/submit.sh` runs in the author's sandbox. Keep it POSIX `sh` that needs only
  `sh`, `git`, `tar`, `base64`, and `wget` or `curl`.
- Test fixtures use invented names, repositories and keys.
- No keys, tokens or real repository data in the repository, in issues or in pull requests.
- Commit locally on the current branch. Do not push, tag, or open or merge pull requests (the
  release pull request included) unless the owner asked for it.

## Dependency updates

Renovate opens them weekly (`renovate.json`). The `k8s.io` modules move together in one pull
request.

## Releasing

Releases are cut by release-please (`release-please-config.json`, `.release-please-manifest.json`).
It opens the release pull request, which sets the version in the manifest and adds that version's
section to `CHANGELOG.md`. The `feat`, `fix` and `perf` commits since the last release decide the
version and the text. Through its extra files, release-please also bumps `version` and
`appVersion` in `chart/kfactory/Chart.yaml`, and `version` in both `plugin.json` files of
`plugins/kfactory-studio/`.

Merging the release pull request is the release, so only the owner merges it. Merging it tags
`vX.Y.Z`; the `release` workflow then runs the tests, builds the binary archives with
`scripts/release.sh`, publishes them with `SHA256SUMS` on the GitHub release, pushes the chart
to `oci://ghcr.io/<owner>/kfactory/charts`, and builds and pushes the image
`ghcr.io/<owner>/kfactory/runtime:<version>`.

- Never edit `CHANGELOG.md` or `.release-please-manifest.json` by hand, and never push a release
  tag yourself. To change what a release says, change the release pull request or the commit
  messages, not the files.

Check the Actions runs on GitHub for the current CI and release status.
