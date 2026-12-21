#!/bin/bash
# Run after packaging. Include optional release assets such as the chart and SBOM.
set -euo pipefail
cd "$(dirname "$0")/../dist"
shopt -s nullglob
assets=(kfactory_*.tar.gz kfactory-*.tgz *.spdx.json)
(( ${#assets[@]} >= 4 ))
if command -v sha256sum >/dev/null; then
  digest=(sha256sum)
else
  digest=(shasum -a 256)
fi
"${digest[@]}" "${assets[@]}" > SHA256SUMS
"${digest[@]}" -c SHA256SUMS
