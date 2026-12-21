---
title: "Install the CLI locally"
weight: 7
---

# Install the CLI locally

Download the prebuilt binary for macOS or Linux. You don't need Go, a cluster or admin rights.
Use the controller's release if you're connecting to an existing installation.

## Ask your agent

```text
Install the prebuilt kfactory CLI locally from paurosello/kfactory GitHub Releases.
Match my controller version if known, otherwise use the latest stable release.
Detect my OS and CPU. Verify the archive against SHA256SUMS from the same release
before extracting it. Install in ~/.local/bin, check PATH, and run kfactory version.
Stop if assets are missing or verification fails. Do not build from source or change
my cluster.
```

## Download and verify

Use Bash or Zsh with GitHub CLI (`gh`) signed in to an account with repository access.
The block selects the latest stable release once. To pin a version, replace the
`tag=$(...)` line with the exact release tag, including its leading `v`.

```sh
(
  set -eu
  repo=paurosello/kfactory
  tag=$(gh release view -R "$repo" --json tagName --jq .tagName)
  case "$(uname -s)/$(uname -m)" in
    Darwin/arm64) platform=darwin_arm64 ;;
    Darwin/x86_64) platform=darwin_amd64 ;;
    Linux/aarch64|Linux/arm64) platform=linux_arm64 ;;
    Linux/x86_64) platform=linux_amd64 ;;
    *) echo "Unsupported platform" >&2; exit 1 ;;
  esac
  archive="kfactory_${platform}.tar.gz"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  cd "$tmp"
  echo "Downloading $archive from $tag"
  gh release download "$tag" -R "$repo" -p "$archive" -p SHA256SUMS
  expected=$(awk -v file="$archive" '$2 == file {print $1}' SHA256SUMS)
  if command -v sha256sum >/dev/null; then
    actual=$(sha256sum "$archive")
  else
    actual=$(shasum -a 256 "$archive")
  fi
  if [ -z "$expected" ] || [ "${actual%% *}" != "$expected" ]; then
    echo "Missing or incorrect SHA-256 checksum" >&2
    exit 1
  fi
  tar -xzf "$archive" kfactory
  [ "$(./kfactory version)" = "$tag" ]
  mkdir -p "$HOME/.local/bin"
  install -m 755 kfactory "$HOME/.local/bin/kfactory"
)
```

This replaces any existing `~/.local/bin/kfactory`. If an asset is missing, check the
[release assets](https://github.com/paurosello/kfactory/releases) and wait for publication
or choose a complete release compatible with your controller. Stop on a checksum mismatch.

## Check the installation

After the download succeeds, run these commands in the same terminal.

```sh
export PATH="$HOME/.local/bin:$PATH"
command -v kfactory
kfactory version
```

Confirm the path points to the installed binary and the version matches the selected tag.
To keep the command available in new
terminals, add the export line once to `~/.zshrc` for Zsh or `~/.bashrc` for interactive
Bash if the directory isn't already on your PATH. Restart your coding agent if it inherited
an older PATH.
