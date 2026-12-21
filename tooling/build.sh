#!/bin/sh
# Use a locally available runtime so we can restore its original user.
set -eu

usage() {
    echo 'usage: tooling/build.sh go|python|node REGISTRY/IMAGE@sha256:DIGEST LOCAL_TAG' >&2
    exit 2
}

[ "$#" -eq 3 ] || usage
case "$1" in go|python|node) ;; *) usage ;; esac
# Match the factory's image format, including registry ports but excluding tags.
case "$2" in *[!a-z0-9._:/@-]*) usage ;; esac
printf '%s\n' "$2" | LC_ALL=C grep -Eq '^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+@sha256:[0-9a-f]{64}$' || usage

user=$(docker image inspect --format '{{.Config.User}}' "$2")
# Docker's empty user means root.
docker build --target "$1" --build-arg "RUNTIME=$2" --build-arg "RUNTIME_USER=${user:-0}" \
    --tag "$3" - < "$(dirname "$0")/Dockerfile"
