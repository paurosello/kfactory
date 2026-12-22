#!/bin/bash
# End-to-end check of the built binary, for the two commands that need no kagent, GitHub or
# model: `kfactory validate` against the sample definition in internal/testdata/demo-repo/ and copies of it, and `kfactory web`
# against a real API server. For the dashboard it starts kube-apiserver and etcd with kwokctl (no
# nodes, no containers), applies testdata/e2e/ (a stand-in Agent CRD, two installs, a published
# definition and a few Agents), runs the dashboard on a port of 127.0.0.1 and checks the state it
# sends on /events.
# The controller run test uses the real KFactoryRun API with GitHub and kagent fakes.
#
#   scripts/e2e.sh
#
# Needs kwokctl, kubectl, go, curl and jq. kwokctl downloads etcd and kube-apiserver into ~/.kwok/cache
# the first time. The cluster has a kubeconfig of its own in a temporary folder, so the one in
# use and its current context are never touched. The cluster is deleted at the end; set
# KEEP_CLUSTER=1 to keep it.
set -euo pipefail

CLUSTER=kfactory-e2e
CONTEXT="kwok-${CLUSTER}"
NS=storefront-factory
REPO=example-org/storefront

cd "$(dirname "$0")/.."
work="$(mktemp -d)"
web_pid=""
stop_web() {
  [ -n "$web_pid" ] || return 0
  kill "$web_pid" 2>/dev/null || true
  wait "$web_pid" 2>/dev/null || true
  web_pid=""
}
cleanup() {
  stop_web
  if [ -n "${KEEP_CLUSTER:-}" ]; then
    echo "kept: cluster $CLUSTER, kubeconfig $work/kubeconfig (context $CONTEXT), outputs in $work"
    return
  fi
  kwokctl delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
# check <description> <file> <extended regular expression that some line of the file matches>
check() {
  grep -Eq -- "$3" "$2" || fail "$1 (no line matches: $3)"
  echo "ok: $1"
}
# run <name> <command...>: runs the command, keeps its output in $work/<name>.out and
# $work/<name>.err and its exit code in $work/<name>.code. Never fails by itself.
run() {
  local name="$1"; shift
  local code=0
  "$@" >"$work/$name.out" 2>"$work/$name.err" || code=$?
  echo "$code" >"$work/$name.code"
}
# exits <description> <name> <code>
exits() {
  local got
  got="$(cat "$work/$2.code")"
  [ "$got" = "$3" ] || { cat "$work/$2.err" >&2; fail "$1 (exit $got, wanted $3)"; }
  echo "ok: $1"
}

GOFLAGS=-mod=readonly go build -o "$work/kfactory" .
kfactory() { "$work/kfactory" "$@"; }

# validate: the demo repository, with --hints, a broken copy and a folder without .kfactory/.
run valid kfactory validate internal/testdata/demo-repo
exits "validate passes on the sample definition" valid 0
check "validate names the files and roles" "$work/valid.out" \
  '^valid: \.kfactory/ \(factory\.yaml, policy\.yaml, roles: acceptance-tester, author, router, security, spec-gate\)$'

run hints kfactory validate --hints internal/testdata/demo-repo
exits "validate --hints passes on the sample definition" hints 0
check "validate --hints summarizes the stages" "$work/hints.out" \
  '^  stages: +gate=spec-gate author=author route=router review=\[acceptance-tester, security\]$'
check "validate --hints lists the limits" "$work/hints.out" '^  limits: +rounds=3 checksTimeoutSeconds=1800 replyWaitSeconds=60$'

mkdir -p "$work/broken" "$work/empty"
cp -R internal/testdata/demo-repo/.kfactory "$work/broken/"
sed 's/^  rounds: 3$/  rounds: many/' internal/testdata/demo-repo/.kfactory/factory.yaml >"$work/broken/.kfactory/factory.yaml"
cmp -s internal/testdata/demo-repo/.kfactory/factory.yaml "$work/broken/.kfactory/factory.yaml" && fail "the broken copy is not broken"
run broken kfactory validate "$work/broken"
exits "validate fails on a broken factory.yaml" broken 1
check "the error names the file and the key" "$work/broken.err" '^\.kfactory/factory\.yaml: limits\.rounds '

run empty kfactory validate "$work/empty"
exits "validate fails on a folder without .kfactory/" empty 1
check "and says to run kfactory init" "$work/empty.err" \
  '^\.kfactory/factory\.yaml: missing; run kfactory init to create the definition$'

# web: a cluster of its own, with a kubeconfig of its own. kwokctl would otherwise switch, and
# on deletion unset, the current context of the kubeconfig in use; kubectl's discovery cache
# goes to the temporary folder too.
export KUBECONFIG="$work/kubeconfig"
export KUBECACHEDIR="$work/kube-cache"
k() { kubectl --context "$CONTEXT" "$@"; }
# start_web <namespace>: replaces the running dashboard with one for the namespace, on a free
# port, and sets web_url. It tries another port when the dashboard does not start.
start_web() {
  local attempt=0 tries port
  stop_web
  while [ "$attempt" -lt 5 ]; do
    attempt=$((attempt + 1))
    port=$((20000 + RANDOM % 20000))
    # The binary itself, not the kfactory function, so that $! is the dashboard's process.
    "$work/kfactory" web --kubeconfig "$KUBECONFIG" --context "$CONTEXT" --namespace "$1" \
      --port "$port" >"$work/web.log" 2>&1 &
    web_pid=$!
    tries=0
    # It prints its address once it listens, so nothing else on the port is ever asked.
    while kill -0 "$web_pid" 2>/dev/null && [ "$tries" -lt 30 ]; do
      if grep -q '^kfactory web: http://' "$work/web.log"; then
        web_url="http://127.0.0.1:$port"
        return
      fi
      tries=$((tries + 1))
      sleep 1
    done
    stop_web
  done
  cat "$work/web.log" >&2
  fail "kfactory web did not start for namespace $1"
}
# state <name> <jq filter>: reads the dashboard's state from /events until the filter holds, and
# keeps it in $work/<name>.json. The stream does not end, so curl always stops at --max-time.
state() {
  local tries=0
  while [ "$tries" -lt 30 ]; do
    run "$1" curl -sN --noproxy '*' --max-time 2 "$web_url/events"
    sed -n 's/^data: //p' "$work/$1.out" | tail -n 1 >"$work/$1.json"
    # -s first: jq 1.6 succeeds on an empty file.
    if [ -s "$work/$1.json" ] && jq -e "$2" "$work/$1.json" >/dev/null 2>&1; then
      return
    fi
    tries=$((tries + 1))
    sleep 1
  done
  cat "$work/web.log" "$work/$1.json" >&2
  fail "no state from /events where $2"
}
# holds <description> <name> <jq filter that is true for $work/<name>.json>
holds() {
  jq -e "$3" "$work/$2.json" >/dev/null || { cat "$work/$2.json" >&2; fail "$1 (not true: $3)"; }
  echo "ok: $1"
}

# Only the API server: nothing here schedules or runs a pod.
kwokctl create cluster --name "$CLUSTER" --runtime binary --components etcd,kube-apiserver
tries=0
until k get --raw /readyz >/dev/null 2>&1; do
  tries=$((tries + 1))
  [ "$tries" -le 60 ] || fail "the API server is not ready after 60 tries"
  sleep 2
done
k apply -f testdata/e2e/00-crd.yaml >/dev/null
k wait --for=condition=Established crd/agents.api.kagent.dev --timeout=60s >/dev/null
k apply -f testdata/e2e/ >/dev/null

# The namespace with an install and no Agents.
start_web handbook-factory
state handbook '.status == "live"'
holds "lists the install without Agents" handbook \
  '[.repos[] | [.name, (.issues | length)]] == [["example-org/handbook", 0]]'

# The namespace with the Agents and the published definition, before the run CRD exists.
start_web "$NS"
state agents '.status == "live"'
holds "names the context and the namespace" agents \
  ".context == \"$CONTEXT\" and .namespace == \"$NS\""
holds "lists the namespace's repository only" agents "[.repos[].name] == [\"$REPO\"]"
holds "groups the Agents by issue, newest first, with their pull requests" agents \
  '[.repos[0].issues[] | [.number, .pr]] == [[21, 0], [12, 13], [8, 9]]'
holds "shows the authors' rounds" agents '[.repos[0].issues[] | .round] == ["", "2", "1"]'
# Issue, role, kind, phase and attempt. The security reviewer has no repository annotation and is
# found through its repo-key.
holds "shows each Agent with its role, phase and attempt" agents \
  '[.repos[0].issues[] | .number as $n | .agents[] | [$n, .name, .role, .kind, .phase, .attempt]] == [
    [21, "spec-gate-storefront-21", "spec-gate", "gate", "Idle", "1"],
    [12, "acceptance-tester-storefront-13-a4c9e07", "acceptance-tester", "reviewer", "TurnSent", "1"],
    [12, "author-storefront-12", "author", "author", "Idle", "1"],
    [12, "security-storefront-13-a4c9e07", "security", "reviewer", "SessionOpen", "2"],
    [8, "author-storefront-8", "author", "author", "Failed", "3"]]'
holds "shows the definition's roles, with no router" agents \
  '[.repos[0].roles[] | [.role, .kind]] == [["spec-gate", "gate"], ["author", "author"],
    ["acceptance-tester", "reviewer"], ["security", "reviewer"]]'
if grep -q helpdesk-assistant "$work/agents.json"; then fail "lists an Agent without the kfactory label"; fi
echo "ok: leaves out an Agent without the kfactory label"
error="$(k -n "$NS" get agent author-storefront-8 -o 'jsonpath={.metadata.annotations.kfactory\.dev/last-error}')"
[ -n "$error" ] || fail "the failed author has no error to withhold"
if grep -qF -- "$error" "$work/agents.json"; then fail "sends an Agent's error to the browser"; fi
echo "ok: keeps an Agent's error out of the feed"
holds "says run history is unavailable without the CRD" agents \
  '.runsUnavailable and ([.repos[].runs // [] | .[]] == [])'

# Keep reads useful after all Agents disappear. The dashboard finds the new CRD when it next
# lists, which is within half a minute.
k apply -f chart/kfactory/crds/kfactoryruns.yaml >/dev/null
k wait --for=condition=Established crd/kfactoryruns.kfactory.dev --timeout=60s >/dev/null
go test -tags=e2e -count=1 -run '^TestRunAPI$' ./internal/controller
state history '.status == "live" and (.runsUnavailable | not) and any(.repos[]; .name == "o/r")'
holds "reads the retained merged run of the second round after cleanup" history \
  '.repos[] | select(.name == "o/r") | .runs | length == 1 and
    (.[0] | .phase == "Merged" and .round == 2 and .issue > 0 and .pullRequest > 0)'

echo "PASS"
