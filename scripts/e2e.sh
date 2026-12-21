#!/bin/bash
# End-to-end check of the built binary, for the two commands that need no kagent, GitHub or
# model: `kfactory validate` against the sample definition in internal/testdata/demo-repo/ and copies of it, and `kfactory tui --once`
# against a real API server. For the TUI it starts kube-apiserver and etcd with kwokctl (no
# nodes, no containers), applies testdata/e2e/ (a stand-in Agent CRD, two installs, a published
# definition and a few Agents), runs the TUI once per view and checks the frames.
# The controller run test uses the real KFactoryRun API with GitHub and kagent fakes.
#
#   scripts/e2e.sh
#
# Needs kwokctl, kubectl and go. kwokctl downloads etcd and kube-apiserver into ~/.kwok/cache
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
cleanup() {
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

# tui: a cluster of its own, with a kubeconfig of its own. kwokctl would otherwise switch, and
# on deletion unset, the current context of the kubeconfig in use; kubectl's discovery cache
# goes to the temporary folder too.
export KUBECONFIG="$work/kubeconfig"
export KUBECACHEDIR="$work/kube-cache"
export NO_COLOR=1
k() { kubectl --context "$CONTEXT" "$@"; }
tui() { kfactory tui --once --kubeconfig "$KUBECONFIG" --context "$CONTEXT" "$@"; }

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
# The Ready conditions: status, which apply leaves out with a status subresource.
ready() {
  k -n "$NS" patch agent "$1" --subresource=status --type=merge \
    -p "{\"status\":{\"conditions\":[{\"type\":\"Ready\",\"status\":\"$2\",\"reason\":\"E2E\",\"message\":\"$3\"}]}}" >/dev/null
}
ready spec-gate-storefront-21 True "Agent is ready"
ready author-storefront-12 True "Agent is ready"
ready acceptance-tester-storefront-13-a4c9e07 True "Agent is ready"
ready security-storefront-13-a4c9e07 False "model config security not found"
ready author-storefront-8 False "deployment has no available replicas"

# Agents, on the busiest repository (no --repo).
run agents tui --view agents
exits "tui --once --view agents reads the cluster" agents 0
f="$work/agents.out"
check "picks the busiest repository and starts on Agents" "$f" "^$REPO  \[1 Agents\]  2 Configuration"
check "names the context" "$f" "^$CONTEXT "
check "counts the repository's Agents" "$f" '│ 5 agents · .*1 failed'
check "lists the install without Agents" "$f" '^  example-org/handbook +│'
check "groups issue 21 alone" "$f" '│ Issue #21$'
check "groups issue 12 with its pull request and branch" "$f" '│ Issue #12  PR #13  kfactory/issue-12$'
check "groups issue 8 with its pull request and branch" "$f" '│ Issue #8  PR #9  kfactory/issue-8$'
check "shows the gate, Idle and Ready" "$f" '● spec-gate-storefront-21 +spec-gate +Idle +Ready +1 '
check "shows the author, Idle and Ready" "$f" '● author-storefront-12 +author +Idle +Ready +1 '
check "shows the acceptance tester, TurnSent (the long name and role are cut to their columns)" "$f" '● acceptance-tester-storefront-13-a4c[^ ]* +acceptance[^ ]* +TurnSent +Ready +1 '
check "shows the security reviewer (no repository annotation), SessionOpen and not ready" "$f" \
  '● security-storefront-13-a4c9e07 +security +SessionOpen +Not ready +2 '
# Only the row: a --once frame of a cluster never opens an Agent's details, so its last error,
# Ready message, head, session and task are not in the frame.
check "shows the failed author, Failed and not ready" "$f" '● author-storefront-8 +author +Failed +Not ready +3 '
if grep -q helpdesk-assistant "$f"; then fail "lists an Agent without the kfactory label"; fi
echo "ok: leaves out an Agent without the kfactory label"
# Issue 21 is the newest, so its group comes first; issue 8 comes last.
order="$(grep -Eo 'Issue #[0-9]+' "$f" | tr '\n' ' ')"
[ "$order" = "Issue #21 Issue #12 Issue #8 " ] || fail "issue groups are not newest first: $order"
echo "ok: issue groups are newest first"

# Configuration, asked for by name.
run config tui --view configuration --repo "$REPO"
exits "tui --once --view configuration --repo reads the cluster" config 0
f="$work/config.out"
check "starts on Configuration" "$f" "^$REPO +1 Agents  \[2 Configuration\]"
check "shows the definition's source and sha" "$f" 'Loaded from \.kfactory/ on the default branch at 3f2a9c1$'
check "names the namespace that published it" "$f" 'As published by the controller in namespace storefront-factory$'
stages="$(grep -Eo '╭─ [1-6] [A-Z][a-z]+( \(left out\))?' "$f" | sed 's/^╭─ //' | tr '\n' ',')"
[ "$stages" = "1 Gate,2 Author,3 Route (left out),4 Checks,5 Review,6 Decide," ] || fail "the stages are not the six in order: $stages"
echo "ok: shows the six stages in order, route left out"
check "the gate stage runs spec-gate" "$f" '│ [> ] spec-gate +│'
check "the author stage runs author, with its two Agents" "$f" 'model: default · 2 agents'
check "the review stage runs acceptance-tester" "$f" '│ [> ] acceptance-tester +│'
check "the review stage runs security, on its own model" "$f" '│ [> ] security +│'
check "the security role's model and its Agent" "$f" 'model: security · security · 1 agent'
check "shows the required checks" "$f" '│ ci, security-scan +│'

# A repository with an install and no Agents yet, and one the cluster does not have.
run handbook tui --repo example-org/handbook
exits "tui --once --repo takes a repository with only an install" handbook 0
check "and starts on it" "$work/handbook.out" '^example-org/handbook  \[1 Agents\]'
run nowhere tui --repo example-org/nowhere
exits "tui --once exits 1 on a repository the cluster does not have" nowhere 1
check "and says why" "$work/nowhere.err" 'repository "example-org/nowhere" has no Agents and no install on this cluster'

# Keep reads useful before CRD installation and after all Agents disappear.
run noruns tui --view runs
exits "runs explains an unavailable API" noruns 1
check "missing CRD" "$work/noruns.err" "Run history unavailable"
k apply -f chart/kfactory/crds/kfactoryruns.yaml >/dev/null
k wait --for=condition=Established crd/kfactoryruns.kfactory.dev --timeout=60s >/dev/null
go test -tags=e2e -count=1 -run '^TestRunAPI$' ./internal/controller
run history tui --view runs --repo o/r
exits "reads retained run after cleanup" history 0
check "merged second round" "$work/history.out" 'Issue #[0-9]+ +PR #[0-9]+ +Merged .*round 2'

echo "PASS"
