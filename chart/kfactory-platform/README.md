# Register repositories with Argo CD

The platform chart creates an Argo CD Application per repository. Each Application renders
the ordinary kfactory chart from a pinned Git revision into a dedicated namespace. The
platform owns this inventory. Keep it separate from repositories that agents can edit.

The platform team manages the shared `kfactoryruns.kfactory.dev` CRD once per cluster.
Apply `chart/kfactory/crds/kfactoryruns.yaml` from the target revision before syncing
the first factory with run tracking enabled, and review and apply CRD changes before
upgrades. Per-repository Applications set `helm.skipCrds: true` to avoid competing
ownership. Each factory stores its run history in its own namespace.

1. Prepare a restricted Argo CD project with access to the chart source and the intended
   namespaces. Prepare each namespace with the prerequisites in the [install guide](../kfactory/README.md),
   including App Secrets, sandbox isolation and Substrate namespace policy. Install the Apps
   on each repository. Templates and Harness references resolve locally, so distribute those
   resources to each namespace first.
2. Copy [values.example.yaml](values.example.yaml) outside this checkout. Replace the source,
   revision, image, App metadata and [Substrate's CA](#substrates-ca). Set a matching image tag
   for an unreleased checkout. Keep credentials in Secrets. Values in Applications are visible to
   readers of the Application.
3. Choose shared `defaults` and named `profiles`. Each profile is a set of kfactory Helm
   values merged over defaults. Use a fresh profile name to roll changes out incrementally.
   Put merge policy, Harness and template choices here. These Helm profiles are unrelated to
   the repository's definition: each repository's own `.kfactory/` files (written once by
   `kfactory init`) select its stages, role prompts and routing rules.
4. Register a repository by namespace. The chart rejects duplicate repositories and unknown
   profiles. The registration supplies the final `github.repositories`, its one repository.

```yaml
repositories:
  factory-orders: {repository: example-org/orders, profile: standard-v1}
```

Render and inspect the Applications first. Install the platform chart in the Argo CD namespace.

```sh
helm template factories chart/kfactory-platform -n argocd -f ../fleet.yaml
helm upgrade --install factories chart/kfactory-platform -n argocd -f ../fleet.yaml
```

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

## Sync and retire

Sync each Application manually in Argo CD after reviewing its diff. Run
`kfactory doctor --cluster --namespace factory-orders --repo example-org/orders` from the
checkout. This chart enables neither automatic sync nor cascading deletion. Removing a
registration leaves workloads running. Before retiring a registration, drain active work,
remove the installation and clean up credentials following the install guide. Never reuse
a namespace for another repository while the old installation's state remains.
