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

An older CRD drops the fields it does not know. Until the current one is applied, runs lack
their parent issue and the issues they wait for, and the dashboard cannot group or explain them.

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

## Feature branches and issue specs in existing repositories

`kfactory init` writes the prompts of a new repository. An existing repository owns its role files,
so an upgrade does not touch them: until you copy the new lines, its agents work as before and do
not know about the issue spec or the feature a sub-issue belongs to.

1. Compare your files under `.kfactory/roles/` with the
   [starter role files](https://github.com/paurosello/kfactory/tree/main/internal/definition/starter/roles)
   of the release you upgrade to, and copy the lines about the issue spec into the gate and the
   lines about the parent issue into the gate, the author and the reviewers. Keep your own rules.
2. If you want an issue spec, add `.kfactory/issue-spec.md`. The gate checks an issue against it,
   and [the Studio](../../studio) shows it while a person plans.
3. For [feature branches](../../studio/plan-a-feature), add `features: {parallel: 1}` to
   `.kfactory/factory.yaml` and check that CI also runs on pull requests that do not target the
   default branch.
4. Run `kfactory validate --hints`, then merge the change to the default branch.

The operator then sets `features.enabled: true` and, in webhook mode, adds the events
[Sub issues and Issue dependencies](../controller#webhook-mode) to each repository's webhook. The
GitHub Apps need no new permission; this was read from GitHub's API description and not tested on
GitHub.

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
