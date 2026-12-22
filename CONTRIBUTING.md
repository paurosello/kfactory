# Contributing to kfactory

Start with the [README](README.md). See [AGENTS.md](AGENTS.md)
for the repository layout and commit conventions. Report vulnerabilities
[privately](SECURITY.md).

Use Go 1.27.5 or later. Install Helm for chart tests and a POSIX shell, Git, tar and
curl or wget for the submission helper tests. Missing tools can cause skips.

```sh
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```

Expect no output from the formatter. After changing the links in `llms.txt`, run
`go generate .` and commit the regenerated `sources_gen.go` and `.dockerignore`.
For changes to validation or cluster data read by
`kfactory web`, also run `scripts/e2e.sh` with kwokctl, kubectl, jq and curl installed. It creates a
temporary API server and etcd. It does not run models or contact GitHub Apps.

Keep changes focused. Add a regression test with invented fixtures, update the
[contract](docs/CONTRACT.md) and relevant READMEs alongside behaviour changes, and
list checks run and any skips in the pull request. Never commit credentials or data
from real repositories.

Use Conventional Commits for commit subjects and PR titles. Include a body explaining
the change in each commit. Release Please generates the changelog and manifest.
Only the owner merges the release PR.
