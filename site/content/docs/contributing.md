---
title: "Contributing"
weight: 80
---

# Contributing

Start with [How it works](../concepts/how-it-works). Report vulnerabilities
[privately](../security#report-a-vulnerability).

## Repository layout

| Path | What it is |
| --- | --- |
| `main.go` | Entry point; dispatches subcommands |
| `guide.go`, `internal/catalog/` | `kfactory llm`, the embedded documentation index read from `llms.txt` |
| `internal/controller/` | `kfactory controller`, the reconciler |
| `internal/server/` | `kfactory mcp-server`; embeds `submit.sh` |
| `internal/writepath/` | One submitted change to one commit through GitHub's API; `fakegithub/` for tests |
| `internal/merge/` | The merge decision and the merge |
| `internal/policy/` | Route rules and the security patch check |
| `internal/definition/` | The `.kfactory/` loader; `starter/` is the starter definition `kfactory init` writes |
| `internal/validate/` | `kfactory validate` |
| `internal/onboard/` | `kfactory setup`, `init`, `doctor`, `plan` and `onboard` |
| `internal/blueprint/` | `kfactory blueprint` |
| `internal/dependency/` | The check for circular issue dependencies |
| `internal/runs/` | The `KFactoryRun` types and their reader |
| `internal/configcmd/` | `kfactory config resolve` |
| `internal/cluster/` | The cluster reader and model behind `kfactory web` |
| `internal/web/` | `kfactory web` |
| `internal/charttest/` | The tests of both Helm charts and `scripts/install.sh` |
| `chart/kfactory/`, `chart/kfactory-platform/` | Helm charts |
| `tooling/` | Sandbox images with project tools |
| `plugins/kfactory-studio/` | The Studio plugin for Claude Code and Codex |
| `skills/` | Skills for agents: writing a repository's `.kfactory/`, and guiding a setup |
| `docs/CONTRACT.md` | The contract for names and interfaces |
| `site/` | This documentation site |

## Checks

Use Go 1.27.5 or later. Install Helm for the chart tests, and a POSIX shell, Git, tar and curl
or wget for the `submit.sh` tests; missing tools make those tests skip.

```sh
gofmt -l .          # must print nothing
go vet ./...
go test ./...
go test -race ./...
```

After changing the links in `llms.txt`, run `go generate .`; CI fails when
`sources_gen.go` or `.dockerignore` is out of date.

For changes to validation or to what `kfactory web` reads from the cluster, also run
`scripts/e2e.sh` (needs kwokctl, kubectl, Go, curl and jq). It starts a throwaway API server; it runs no
models and contacts no GitHub App.

## Guidelines

- Keep changes focused, and add a regression test with invented fixtures.
- Update `docs/CONTRACT.md`, the relevant READMEs and this site with any change to behaviour,
  names or interfaces, in the same commit.
- Keep `internal/server/submit.sh` POSIX `sh` needing only `sh`, `git`, `tar`, `base64` and
  `wget` or `curl`.
- Never commit credentials or data from real repositories.
- List the checks you ran, and any skips, in the pull request.

## Commit messages

[Conventional Commits](https://www.conventionalcommits.org/) for commit subjects and pull
request titles, with a body explaining the change. `feat` and `fix` subjects become the release
notes, so write them for someone who runs kfactory. release-please generates the changelog;
never edit it by hand.

## This site

The site is built with [Hugo](https://gohugo.io/) (extended) and the hugo-book theme, pulled in
as a Hugo module pinned in `site/go.mod`.

```sh
cd site
hugo server          # http://localhost:1313/
hugo --minify        # output in site/public/
```

Pages live in `site/content/docs/`, except the CLI reference and the CLI install page, which
`site/hugo.toml` mounts from `docs/cli.md` and `docs/install-cli.md`. Mermaid diagrams go in
fenced `mermaid` blocks.
