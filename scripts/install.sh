#!/usr/bin/env bash
# Check the local chart and the destination cluster before installing kfactory.
set -euo pipefail

usage() {
  cat <<'HELP'
Usage: scripts/install.sh -f VALUES [-n NAMESPACE] [--context NAME] [--offline | --apply]

  -f, --values FILE      Existing Helm values file (required)
  -n, --namespace NAME   Existing namespace (default kfactory)
      --context NAME     Kubernetes context (default kubectl current-context)
      --offline          Only lint and render the chart locally
      --apply            Run helm upgrade --install after all checks pass
  -h, --help             Show this help

The default checks the cluster without installing or upgrading the release.
HELP
}
fail() { echo "install.sh: $*" >&2; exit 1; }
values=
namespace=kfactory
context=
offline=false
apply=false
while (($#)); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --apply) apply=true ;;
    --offline) offline=true ;;
    -f|--values|-n|--namespace|--context)
      [[ -n ${2:-} && $2 != -* ]] || fail "$1 needs a value"
      case "$1" in
        -f|--values) values=$2 ;;
        -n|--namespace) namespace=$2 ;;
        --context) context=$2 ;;
      esac
      shift ;;
    *) fail "unknown argument $1 (see --help)" ;;
  esac
  shift
done
[[ $offline != true || $apply != true ]] || fail "--offline and --apply cannot be combined"
[[ -f $values && -r $values ]] || fail "provide a readable values file with -f (see --help)"
command -v helm >/dev/null || fail "helm is required"
chart=$(cd "$(dirname "$0")/../chart/kfactory" && pwd)
args=(kfactory "$chart" -n "$namespace" -f "$values")
helm lint "$chart" -n "$namespace" -f "$values"
# Without the cluster the chart cannot copy Substrate's CA. This output is discarded, so let it
# render a placeholder. Do not add the setting to args: the later calls reach the cluster.
helm template "${args[@]}" --set substrate.allowPlaceholderCA=true >/dev/null
if [[ $offline == true ]]; then
  echo "Local checks passed. Cluster checks skipped."
  exit 0
fi

command -v kubectl >/dev/null || fail "kubectl is required for cluster checks"
if [[ -z $context ]]; then
  context=$(kubectl config current-context)
fi
[[ -n $context ]] || fail "choose a Kubernetes context with --context"
echo "Checking context $context, namespace $namespace"
kube=(kubectl --context "$context" -n "$namespace")
"${kube[@]}" get namespace "$namespace" -o name
# Server rendering runs the chart's trust bundle lookup. Do not print manifests.
args+=(--kube-context "$context")
rendered=$(helm template "${args[@]}" --dry-run=server)
resources=$("${kube[@]}" api-resources -o name)
required=(agents.api.kagent.dev harnesses.api.kagent.dev modelconfigs.api.kagent.dev
  remotemcpservers.api.kagent.dev gateways.gateway.networking.k8s.io
  httproutes.gateway.networking.k8s.io agentgatewaybackends.agentgateway.dev
  agentgatewayparameters.agentgateway.dev agentgatewaypolicies.agentgateway.dev)
if grep -qx 'kind: WorkerPool' <<<"$rendered"; then
  required+=(workerpools.ate.dev)
fi
for resource in "${required[@]}"; do
  grep -Fxq "$resource" <<<"$resources" || fail "missing Kubernetes API resource $resource"
done
# These scalar fields come from the chart's gateway, controller and model templates.
# The gateway token Secrets are created later by the controller.
gateway=$(awk '$1 == "gatewayClassName:" {print $2; exit}' <<<"$rendered")
[[ -n $gateway ]] || fail "missing gateway class in rendered chart"
"${kube[@]}" get gatewayclass "$gateway" -o name
secrets=$(awk '$1 == "secretName:" || $1 == "apiKeySecret:" {print $2}' <<<"$rendered" | sort -u)
[[ -n $secrets ]] || fail "missing App Secret references in rendered chart"
while IFS= read -r secret; do
  "${kube[@]}" get secret "$secret" -o name
done <<<"$secrets"

if [[ $apply == true ]]; then
  exec helm upgrade --install "${args[@]}"
fi
echo "Preflight passed. No changes made. Run again with --apply to install or upgrade."
