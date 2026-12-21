#!/bin/sh
# Exercise the build command without a Docker daemon or registry.
set -eu
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/docker" <<'STUB'
#!/bin/sh
set -eu
case "$1" in
    image)
        [ "$2" = inspect ] && [ "$5" = "$base" ] || exit 1
        printf '%s\n' "$runtime_user"
        ;;
    build)
        [ "$*" = "build --target $target --build-arg RUNTIME=$base --build-arg RUNTIME_USER=${runtime_user:-0} --tag local/test -" ] || exit 1
        cmp - Dockerfile
        ;;
    *) exit 1 ;;
esac
STUB
chmod +x "$tmp/docker"
export PATH="$tmp:$PATH"
digest=$(printf '%064d' 1)
export base="registry.example:5000/team/runtime@sha256:$digest"
export target runtime_user
for target in go python node; do
    grep -qx "FROM runtime AS $target" Dockerfile
    for runtime_user in '' '65532:65532' 'agent'; do
        ./build.sh "$target" "$base" local/test
    done
done
bad_args() {
    status=0
    ./build.sh "$@" 2>/dev/null || status=$?
    [ "$status" -eq 2 ]
}
bad_args
bad_args ruby "$base" local/test
bad_args go registry.example/team/runtime:latest local/test
bad_args go "registry.example/team/runtime:latest@sha256:$digest" local/test
bad_args go "registry.example/team/runtime@sha256:abcd" local/test
