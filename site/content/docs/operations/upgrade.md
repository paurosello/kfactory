---
title: "Upgrade and uninstall"
weight: 70
---

# Upgrade and uninstall

> [!WARNING]
> Before 1.0 there is no cross-version compatibility guarantee. Read the release notes and
> rehearse every upgrade and rollback on a disposable install.

## Before upgrading

- Finish active work, and keep the previous chart, image digest and values somewhere safe.
- Validate the repository definition with the candidate binary: `kfactory validate --hints`.
- Afterwards, check both workloads, the published definition and one person-reviewed pull
  request.
- Rolling back Helm does not undo GitHub writes or restore external sessions.

## Upgrade

Helm installs missing CRDs on fresh installs only. For an existing cluster, have the
platform administrator review and apply the shared run CRD from the target revision
before upgrading, including when enabling tracking for the first time.

```sh
kubectl apply -f chart/kfactory/crds/kfactoryruns.yaml
kubectl wait --for=condition=Established crd/kfactoryruns.kfactory.dev
```

Helm uninstall leaves the CRD and any run history in a retained namespace. Deleting
the CRD erases run history in every namespace.

```sh
helm upgrade kfactory chart/kfactory -n kfactory -f ../my-values.yaml
```

An upgrade restarts a workload only when its image or settings changed. Push a new build under
a new tag and set `image.tag`. A rebuilt image under the same tag is not picked up: run
`kubectl -n kfactory rollout restart` on both Deployments, with `image.pullPolicy: Always` if
the tag is pulled from a registry.

The token Secrets and `kfactory-definition` are not part of the release, so they are left as
they are.

If Substrate rotates its CA, run `helm upgrade` again, then:

```sh
kubectl -n kfactory rollout restart deploy/kfactory-mcp-server
```

With `substrate.caBundle` set, as every [Argo CD](../platform#substrates-ca) install needs, `helm
upgrade` alone does not refresh the CA: put the new PEM in the values first.

## Uninstall

1. Scale the controller to 0.
2. Delete each Agent's kagent session (ids in the label `kfactory.dev/session-id`) as the
   controller's ServiceAccount.
3. Delete the Agents: `kubectl -n kfactory delete agents -l app.kubernetes.io/name=kfactory`.
4. `helm uninstall kfactory -n kfactory`.
5. Delete the namespace, which removes the token Secrets, `kfactory-definition`, the
   `kfactory-tools-` Harnesses and the Secrets you created.

`helm uninstall` alone leaves the controller-managed token Secrets in the namespace, and the
Harnesses it made for [tooling images](../../configuration/tooling)
(`kubectl -n kfactory delete harnesses -l kfactory.dev/tooling-base`, once no Agent names them).
