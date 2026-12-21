#!/bin/bash
# Run from the module root with the same target environment as go build.
set -euo pipefail
export LC_ALL=C

printf 'Go standard library and runtime\n\n'
cat "$(go env GOROOT)/LICENSE"

go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . |
  sort -u |
  while read -r module version dir; do
    [ -n "$module" ] || continue
    if [ ! -s "$dir/LICENSE" ] && [ ! -s "$dir/LICENSE.txt" ]; then
      echo "Missing license for $module $version" >&2
      exit 1
    fi
    for file in "$dir"/LICENSE* "$dir"/NOTICE* "$dir"/COPYING*; do
      [ -f "$file" ] || continue
      printf '\n\n%s %s — %s\n\n' "$module" "$version" "${file##*/}"
      cat "$file"
    done
  done
