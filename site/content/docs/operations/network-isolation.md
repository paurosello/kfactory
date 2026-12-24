---
title: "Network isolation"
weight: 50
---

# Network isolation

## Sandbox egress by step

**All five default agents can send data to their model provider.** With the chart's Claude
Harness and default Anthropic endpoint, the only public origin granted during a live turn
is `https://api.anthropic.com:443`. No step requests general web access, package registries,
or direct GitHub access during the turn. Even the acceptance tester can reach the model
while running untrusted code.

This is a source review of the starter definition, inline Agents and kagent OSS
`v1.1.0-beta2` with the workspace depth change (`aa008511b`). Verify the effective policy
on your installation. kfactory sets no `spec.egressPolicyRefs`. kagent derives HTTP(S)
access from each Agent's integrations and runtime.

| Step and role | Checkout before the turn | Model | Gateway operations during the turn |
| --- | --- | --- | --- |
| Gate · `spec-gate` | Default branch | `default` | `/author/mcp`, or `/gate/mcp` with a gate App, to read the issue, ask questions or accept it |
| Author · `author` | Default branch, then issue head on revision | `default` | `/author/mcp` for task, feedback and decline. The shell downloads `GET /author/submit.sh` and submits `POST /author/change`. |
| Route · `router` | None | `security` | `/review/mcp` to read the diff and set the route |
| Review · `acceptance-tester` | PR head through merge base | `default` | `/review/mcp` to read the PR and post a review. Tests use local dependencies. |
| Review · `security` | PR head through merge base | `security` | `/review/mcp` to read the PR, request public records and post a review |

The controller handles `checks` and `decide` without an agent sandbox. CI workloads have their own network policies. For `read_security_source`, the **MCP server**
contacts `api.osv.dev`, `cveawg.mitre.org` or `api.github.com` for
[allowed records](../../reference/mcp-tools). The provider sees the requested identifier.
The reviewer gets no extra network grant.

### What the sandbox can reach

- **Preparation.** kagent grants bootstrap access to the control plane and, for rows with
  a checkout, HTTPS to `github.com:443`. Substrate injects the private repository read
  credential at egress. The checkout grant expires with preparation. The live sandbox
  inherits the files without the read token.
- **Model.** The `security` model inherits unset settings from `default`. Check the resolved
  ModelConfig for each step, including base URL overrides. A private endpoint can remove
  the need for public model traffic.
- **Gateway.** All MCP routes share `http://kfactory-gw.<namespace>.svc.cluster.local:8080`
  by default. Egress matches scheme, host and port. **Every path on that origin is
  reachable by every role.** The table describes authorized operations. The MCP server
  checks session identity and role. Keep unrelated services off this origin.
  Changing `gateway.url` in the submit command alone grants no access to a new origin.
- **Runtime.** All roles need kagent's control-plane origin. The reviewed kagent chart
  uses the controller Service on TCP 8083 by default. Isolate administrative and
  cross-session operations from guest traffic. Blocking the whole port can break
  bootstrap and live turns. Use a dedicated test installation until isolation is verified.

Substrate replaces placeholders with the model key or an Actor JWT outside the guest.
The kfactory gateway adds GitHub App tokens downstream. Code running in the sandbox
can still make authenticated calls to allowed origins without reading a secret.
Never put credentials in prompts, repository files, tooling images or Harness environment
values. Review platform templates, shared agents, telemetry, skills and additional
egress policies for extra destinations.

## Verify the deployed sandboxes

1. On a disposable issue, inspect each Agent's template, Harness, model, MCP servers
   and `spec.egressPolicyRefs`. Compare the compiled bootstrap and live Substrate rules
   with the table. Record origins and header names only.
2. Check egress logs for each role during preparation and a live turn. Verify model and
   gateway calls succeed, including author submission. Confirm advisory requests originate
   at MCP. Use a controlled test destination to verify unrelated HTTPS is denied from
   inside each guest. A failure to resolve DNS alone does not prove a policy denial.
3. Check that the guest cannot reach the MCP backend directly, cloud metadata, the
   Kubernetes API or privileged controller operations. Check for unexpected mounts,
   credential helpers and secret environment values without printing them. Repeat for
   each custom Harness and after upgrades.

## Worker network policies

The chart has two opt-in NetworkPolicies, both off by default. They need a network plugin that
enforces [Kubernetes NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/).
Rules from all policies add together, so another policy can grant more access. Restrict who
can create or relabel pods in the namespace.

### Enable the policies

1. Before labelling any issue, look at the real pod labels:

   ```sh
   kubectl -n kfactory get pods --show-labels
   ```

   The labels in the example values are placeholders.

2. **MCP ingress.** Set `networkPolicy.enabled: true` and `networkPolicy.gatewayPodLabels` to a
   non-empty map matching only this gateway's pods. Only those pods may reach the MCP server on
   TCP 3000. Keep the gateway internal: it carries session traffic over plain HTTP.

3. **Worker egress.** Also set `networkPolicy.workerEgress.enabled: true` and
   `networkPolicy.workerEgress.podLabels` to a non-empty map matching only this pool's pods.
   They may then reach the gateway on `gateway.port`, plus whatever
   `networkPolicy.workerEgress.extraRules` allows: DNS, Substrate services, snapshot storage,
   model and repository access as needed. Prefer a restricted egress proxy for external
   services and avoid broad rules such as `{}`. Allow the runtime endpoint only where
   required. A pod policy cannot distinguish HTTP paths on one port.

   ```yaml
   networkPolicy:
     enabled: true
     gatewayPodLabels: {example.org/gateway: kfactory-gw}     # placeholder: use your real labels
     workerEgress:
       enabled: true
       podLabels: {example.org/worker: kfactory-pool}         # placeholder
       extraRules:
         # DNS only. Adapt to your cluster and add the runtime dependencies.
         - to:
             - namespaceSelector:
                 matchLabels: {kubernetes.io/metadata.name: kube-system}
               podSelector:
                 matchLabels: {k8s-app: kube-dns}
           ports:
             - {protocol: UDP, port: 53}
   ```

4. Upgrade, then check. For an install from a release, use the
   [release upgrade command](../upgrade#upgrade) instead:

   ```sh
   helm upgrade kfactory chart/kfactory -n kfactory -f ../my-values.yaml
   kubectl -n kfactory describe networkpolicy
   ```

   On a test install, verify that a sandbox can use the gateway and complete a turn, and cannot
   reach the MCP server directly or control another session. Repeat after upgrading the gateway or
   workers.

## Limits

- The worker policy covers only traffic the network plugin attributes to the selected pods. If
  sandbox traffic leaves through another path, restrict it there.
- Controller networking, webhook ingress and MCP egress are left to the operator.
- The chart tests check rendering only. A successful install does not prove enforcement.
