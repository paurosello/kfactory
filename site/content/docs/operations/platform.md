---
title: "Managing many repositories"
weight: 60
---

# Managing many repositories

One kfactory installation can watch several repositories of one owner that share one set of
tokens (see [Install](../../getting-started/install)). To keep repositories apart, a platform
team running many factories can
register repositories through Argo CD, share AgentTemplates and Harnesses, and keep a single set
of Helm values.

The platform team manages the shared `kfactoryruns.kfactory.dev` CRD once per cluster.
Apply `chart/kfactory/crds/kfactoryruns.yaml` from the target revision before syncing
the first factory with run tracking enabled, and review and apply CRD changes before
upgrades. Per-repository Applications set `helm.skipCrds: true` to avoid competing
ownership. Each factory stores its run history in its own namespace.

## The platform chart

`chart/kfactory-platform` creates one Argo CD Application per repository. Each renders the
ordinary `kfactory` chart from a pinned Git revision into its own namespace. Keep this
inventory apart from repositories that agents can edit.

1. Prepare a restricted Argo CD project with access to the chart source and the namespaces.
   Prepare each namespace as in [Install](../../getting-started/install): App Secrets, sandbox
   isolation, the Substrate namespace policy. Distribute templates and Harnesses to each
   namespace first, since references resolve locally.
2. Copy `chart/kfactory-platform/values.example.yaml` outside the checkout and set the source,
   revision, image, App metadata and [Substrate's CA](#substrates-ca). Keep credentials in
   Secrets: values in Applications are visible to anyone who can read them.
3. Define shared `defaults` and named `profiles`. Each profile is a set of `kfactory` Helm
   values merged over the defaults. Use a new profile name to roll a change out gradually.
4. Register each repository by namespace:

   ```yaml
   repositories:
     factory-orders: {repository: example-org/orders, profile: standard-v1}
   ```

   The chart rejects duplicate repositories and unknown profiles, and sets `github.repositories` to the one registered repository.

```sh
helm template factories chart/kfactory-platform -n argocd -f ../fleet.yaml
helm upgrade --install factories chart/kfactory-platform -n argocd -f ../fleet.yaml
```

Sync each Application by hand after reviewing its diff, then check it:

```sh
kfactory doctor --cluster --namespace factory-orders --repo example-org/orders
```

The chart enables neither automatic sync nor cascading deletion. Removing a registration
leaves the workloads running: drain active work and uninstall first. Never reuse a namespace
for another repository while the old state remains.

## Substrate's CA

The gateway and the MCP server verify Substrate's identity provider with its CA. A Helm install
copies the CA from the cluster. Argo CD renders without cluster access, so set it as
`substrate.caBundle`, normally in `defaults`. The platform chart refuses a registration whose
defaults and profile set none. Read the PEM from the cluster that runs the factories:

```sh
kubectl get clustertrustbundles.certificates.k8s.io \
  servicedns.podcert.ate.dev:identity:primary-bundle -o jsonpath='{.spec.trustBundle}'
```

The name is the default of `substrate.trustBundle`; use yours if you set another. kubectl picks
the API version the cluster serves (`v1`, else `v1beta1`). Copy the whole output:

```yaml
defaults:
  substrate:
    caBundle: |
      -----BEGIN CERTIFICATE-----
      REPLACE-WITH-THE-CA-OF-YOUR-CLUSTER
      -----END CERTIFICATE-----
```

A CA certificate is public, so it may appear in an Application. Nothing refreshes this copy. When
Substrate rotates its CA, read the bundle again, update `caBundle`, upgrade the platform
release and sync each Application, then restart the MCP server in each namespace:

```sh
kubectl -n factory-orders rollout restart deploy/kfactory-mcp-server
```

Never set `substrate.allowPlaceholderCA` here: it is for checking the kfactory chart offline.

## Shared Harness and models

| Value | Effect |
| --- | --- |
| `existingHarness: <name>` | Use a platform-owned Harness and its worker pool. The chart skips its Harness, WorkerPool and worker ServiceAccount. |
| `model.existingModelConfig: <name>` | Inline roles with `model: default` use this platform-owned ModelConfig; the chart creates no `kfactory-model`. `securityModel.existingModelConfig` does the same for `model: security`, and an empty `securityModel` follows `model`. |
| `stepModels.<step>.existingModelConfig: <name>` | One step uses this platform-owned ModelConfig, optionally on another `harness`. |
| `tooling.allowedImages: [<prefix>]` | The registries repositories may take [tooling images](../../configuration/tooling) from. The controller copies the shared Harness with a repository's image (`kfactory-tools-<hash>`, one per Harness and image); empty, tooling is ignored. Put it in the shared values so every registered repository gets the same list. |
| `createModels: false` | Skip both ModelConfigs. Gate, author and reviewer must then be bound to a template, and the router needs a `router` binding, `stepModels.router.existingModelConfig` or `securityModel.existingModelConfig`; the chart asks this even of a definition without a router. `stepModels` entries must then name an `existingModelConfig`. |

A step bound to a template takes its model from the template, so the chart refuses a
[`stepModels`](../../configuration/helm-values#a-model-per-step) entry for the same key.

## Shared AgentTemplates

Bind kinds to versioned kagent AgentTemplates that already exist in the namespace:

```yaml
controller:
  agentTemplates:
    gate: platform-triage-v1
    author: platform-author-v2
    router: platform-router-v1
    reviewer: platform-review-v1
    reviewer/acceptance-tester: platform-acceptance-tester-v1
    reviewer/security: platform-security-v3
```

- For a match, the controller sets only `spec.template.ref.name`. It still supplies the issue
  and pull request metadata, workspace, Harness and turns. kagent resolves the reference.
- `reviewer/<role>` wins over `reviewer`. Other keys match by kind, even if the repository
  renames a role. Unbound kinds stay inline.
- The template supplies the prompt, description, model and tools. Bind `kfactory-author` for
  gate and author, and `kfactory-review` for router and reviewer. With a gate App, bind
  `kfactory-gate` for gate. Keep the role's tool
  instructions, and write the real gateway URL wherever the inline prompt uses
  `${KFACTORY_GATEWAY}`: the controller cannot substitute inside a template.
- A missing template never falls back to inline. Check with
  `kubectl -n kfactory get agenttemplates.api.kagent.dev` before enabling, and inspect the
  Agent's conditions if it does not become Ready.
- Invalid keys or names fail controller startup. Changes apply when an Agent is created; keep
  old template versions while Agents reference them.
- The repository's role kinds and `security` flags still apply. A repository cannot choose
  template names.
