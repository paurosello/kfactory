# Preview cluster

The default router can request a preview in addition to those required by policy.
The controller adds the `preview` label only after every security reviewer passed the head, and
takes it off a new head until that head's security review passed. It also takes the label off
before it sends the author a further round, so the preview is removed for that round and comes
back once the new head passed its security review.
A preview context that never reports by the checks deadline now causes a human
handoff. Check the preview label and notification context against the resolved definition.

What runs on the preview cluster: Argo CD, deploying each labelled pull request of the demo
repository (and of any other repository set up as in "A second repository" below) to itself,
and reporting back to the pull request as the commit status `argocd/preview`. An earlier trial
ran these manifests on one lab cluster; changes made since have not run: the Degraded trigger in
`notifications.yaml`, namespace removal (`managedNamespaceMetadata` in `applicationset.yaml`) and
the names with the repository in them.

| File | What it is |
|---|---|
| `applicationset.yaml` | pull request generator (GitHub, label `preview`, polling every 60 s); one per repository; one Application `<repo>-pr-<n>` per pull request: the repository's chart `deploy/` at the head sha, `image.tag` = head sha, host `pr-<n>-<repo>.preview.example`, namespace `pr-<repo>-<n>`, created by Argo CD and owned by the Application so it is deleted with it |
| `appproject.yaml` | project `kfactory-previews`: the repositories in `sourceRepos` only, namespaces `pr-*` on the in-cluster server only, no cluster-scoped kinds but Namespaces named `pr-*`, a short list of namespaced kinds |
| `notifications.yaml` | `argocd-notifications-cm`: GitHub service as a GitHub App, two templates (status `success` / `failure`, context `argocd/preview`, target URL the preview host; `success` also comments on the pull request that the preview is deployed or updated), three triggers |
| `policy/preview-pods.yaml` | ValidatingAdmissionPolicy and binding: no privileged containers, no hostPath, no host network for Pods in `pr-*` namespaces |

## What a person creates by hand

1. **A Kubernetes cluster, 1.30 or later** (ValidatingAdmissionPolicy v1).
2. **A Gateway API implementation and one Gateway** whose name and namespace are the ones the
   demo repository's chart names in `deploy/values.yaml`, under `gateway.name` and
   `gateway.namespace`. Previews set only `image.tag` and `host`, so every preview's HTTPRoute
   attaches to that Gateway. The demo repositories name `lab-gateway` in `agentgateway-system`
   today; read the file rather than assume it. The Gateway needs a listener for your preview
   domain (`*.preview.example` in these manifests) and `allowedRoutes.namespaces.from: All`
   (or a selector matching the `pr-*` namespaces).
3. **Wildcard DNS**: `*.preview.example` (your real preview domain) to that Gateway's address.
   For TLS, a wildcard certificate on the listener; the target URL in `notifications.yaml` is
   built as `https://pr-<n>-<repo>.<domain>`.
4. **The preview GitHub App**, installed on the previewed repositories only. Repository permissions:
   contents read, pull requests write (for the deployed comment), commit statuses write
   (metadata read comes with them). An App installed with pull requests read: raise it to write
   in the App's settings, and accept the new permission on each installation (GitHub asks the
   installation's owner). Until then the comment fails; the service sends the status before the
   comment, so the status is still set.
   Note its App ID and installation ID and download a private key.
5. **Two Secrets in `argocd`** holding that key (create them from the key file, so the key
   never appears in a command line or in Git):

   ```
   kubectl -n argocd create secret generic kfactory-preview-github-app \
     --from-literal=type=git \
     --from-literal=url=https://github.com/OWNER \
     --from-literal=githubAppID=<app-id> \
     --from-literal=githubAppInstallationID=<installation-id> \
     --from-file=githubAppPrivateKey=<path-to-key.pem>
   kubectl -n argocd label secret kfactory-preview-github-app argocd.argoproj.io/secret-type=repo-creds

   kubectl -n argocd create secret generic argocd-notifications-secret \
     --from-file=github-privateKey=<path-to-key.pem> --dry-run=client -o yaml | kubectl apply -f -
   ```

   The first Secret is used twice: by the pull request generator (`appSecretName`, which the
   docs say takes a Secret "in repo-creds format") and, through its `repo-creds` label and URL
   prefix, by the repository server to check out the chart. The second is the one the
   notifications GitHub service reads `$github-privateKey` from. With a public demo repository
   the checkout would work without credentials; the generator and notifications still need
   the App.
6. **Placeholders**: `OWNER`, `REPO` and `preview.example` in `applicationset.yaml` and
   `appproject.yaml`; `<preview-app-id>` and `<preview-app-installation-id>` in
   `notifications.yaml`. In the demo repository, `image.repository` in `deploy/values.yaml`
   (previews set only `image.tag` and `host`, so they pull from that default).
7. **An image the preview cluster can run and pull.** Both were missed in that trial:
   - It must be built for the preview cluster's CPU architecture. An image built for
     `linux/amd64` only fails on an arm64 cluster with "not found". The simple answer is a
     multi-arch build in the demo repository's CI (`platforms: linux/amd64,linux/arm64`).
   - It must be pullable without credentials, because the project lets no preview create a
     Secret and no pull secret is configured. A new package on GitHub's container registry
     starts private, and its visibility can only be changed in the web interface: make it public
     once, after CI first pushes it. Until then every preview pod waits in ImagePullBackOff.

## Install order

```
kubectl create namespace argocd
kubectl apply -n argocd --server-side --force-conflicts \
  -f https://raw.githubusercontent.com/argoproj/argo-cd/v3.6.6/manifests/install.yaml
kubectl apply -f policy/preview-pods.yaml      # before any preview exists
# the two Secrets from step 5
kubectl apply -f appproject.yaml
kubectl apply -f notifications.yaml
kubectl apply -f applicationset.yaml           # last: it starts creating Applications
```

Argo CD v3.6.6 is the latest release on its releases page on 14 December 2026; the install
command is the one in its getting-started page, with the version pinned.

**Names.** Every name carries the repository name, so that several repositories can share the
cluster: ApplicationSet `<repo>-previews`, Application `<repo>-pr-<n>`, namespace
`pr-<repo>-<n>`, host `pr-<n>-<repo>.<domain>`. `REPO` in those names must be a valid
Kubernetes name and DNS label: lowercase letters, digits and `-`, at most 50 characters. For a
repository name with uppercase letters, dots or underscores, write a lowercase form with `-` there
(not in `owner`, `repo` and `repoURL`); kfactory's `{repo}` is the name as written in
`github.repositories`, so
set `checks.previewUrl` without `{repo}` or accept that its link misses for that repository
(host names ignore case, so uppercase alone is fine).

## A second repository

One ApplicationSet per repository, all in the one project (the ApplicationSet security page
advises against templating `project`):

1. Copy `applicationset.yaml` (for example to `applicationset-<repo>.yaml`) and replace `OWNER`
   and `REPO` with the second repository's; keep the preview domain.
2. Add `https://github.com/OWNER/<repo>.git` to `sourceRepos` in `appproject.yaml` and apply it.
3. Install the preview GitHub App on the second repository too (the App's installation settings,
   "Only select repositories"). It must be the same owner, so the installation, its ID in
   `notifications.yaml` and the `repo-creds` Secret (URL prefix `https://github.com/OWNER`) stay
   as they are.
4. Apply the copy.
5. In kfactory's Helm values, put `{repo}` in `checks.previewUrl`, for example
   `https://pr-{number}-{repo}.preview.example`, so that the proof bundle of each repository
   links its own preview. With `{number}` alone, pull request 1 of both repositories links the
   same host.

The fence is shared: a chart from one repository can write into another repository's `pr-*`
namespaces, as it can into another pull request's (see "Other pull requests' namespaces" below).
Use a separate preview cluster when the repositories must not reach each other's previews.

## How to check it once installed

- `kubectl -n argocd get applicationset <repo>-previews -o yaml`: no error conditions
  (a wrong App ID or key shows here first). A condition with `404 Not Found` for
  `https://api.github.com/repos/OWNER/<repo>/pulls` means the preview App is not installed on
  that repository. After installing it, the error clears by itself at a later poll, which
  can take a few minutes; to read the pull requests now, refresh the ApplicationSet:
  `kubectl -n argocd annotate applicationset <repo>-previews argocd.argoproj.io/application-set-refresh=true --overwrite`
  (the annotation Argo CD's webhook sets, `common/common.go` at v3.6.6; the ApplicationSet
  controller removes it after the reconcile).
- Add the label `preview` to an open pull request; within about a minute
  `kubectl -n argocd get applications` lists `<repo>-pr-<n>`, and `kubectl -n pr-<repo>-<n> get pods`
  shows the service. If the image is not pushed yet, the pod waits in ImagePullBackOff.
- On the pull request, the head commit gets the status `argocd/preview` (success, linking to
  `https://pr-<n>-<repo>.preview.example`) once the Application is synced and healthy, and the
  preview App comments on the pull request: `Preview deployed: <url>` for the first head,
  `Preview updated: <url>` for each later one, with the commit and namespace. One new comment per
  head; a failure posts no comment, only the `failure` status.
  `curl https://pr-<n>-<repo>.preview.example/healthz` answers `{"status": "ok"}`.
- The policy (server-side dry run goes through admission, creates nothing):
  `kubectl -n pr-<repo>-<n> run probe --image=busybox --dry-run=server --overrides='{"spec":{"hostNetwork":true}}'`
  must be denied by `kfactory-preview-pods`; so must a Pod with
  `securityContext.privileged: true` or a `hostPath` volume.
- The project fence: a pull request whose chart adds a ClusterRole, ServiceAccount, Role or
  Secret must fail to sync with "is not permitted in project". Such a sync sets **no commit
  status**: in that trial it kept retrying and never reached Failed, so `on-preview-sync-failed`
  never fired. Look for the message in the Application's conditions and operation state; the
  controller learns of it only through its time limit.
- Removal: remove the label or close the pull request; the Application is deleted and, through
  the resources finalizer the ApplicationSet controller adds, its resources and the `pr-<repo>-<n>`
  Namespace (see "Namespace removal" below). `kubectl get namespace pr-<repo>-<n>` then shows
  `Terminating` and soon `NotFound` (expected; not run yet).

## Decisions and what is not verified

- **Go templates** (`goTemplate: true`, `missingkey=error`) in the ApplicationSet, as in every
  example on the generator page; parameters are `{{.number}}` and `{{.head_sha}}`.
- **Namespace in `clusterResourceWhitelist`**: the Argo CD docs do not say whether
  CreateNamespace=true needs it. The v3.6.6 source shows an empty whitelist permits no
  cluster-scoped kind, and its sync code runs the project check on every task, the namespace
  included, so it is listed, restricted by name to `pr-*` (the projects page, "Restrict
  Cluster-Scoped Resources by Name"). The trial created `pr-3` with this entry.
- **Namespace removal**: in the trial the Application and its resources were deleted on close,
  but `pr-3` stayed, empty and `Active`. Argo CD does not track a namespace made by
  CreateNamespace, so neither pruning nor the resources finalizer deletes it. The v3.6.6 sync
  options page ("Namespace Metadata") documents one way to make it owned: a tracking annotation
  set through `managedNamespaceMetadata`. `applicationset.yaml` sets
  `argocd.argoproj.io/tracking-id: <repo>-pr-<n>:/Namespace:/pr-<repo>-<n>`. Then:
  - On deletion, the finalizer deletes every live object that carries the Application's tracking
    annotation and that the project permits; `Namespace` `pr-*` is permitted, so `pr-<repo>-<n>` goes,
    and with it anything left inside.
  - While the Application lives, the v3.6.6 controller (`controller/state.go`, comments on
    `isManagedNamespace`) adds the managed namespace to the desired state for comparison, so it
    is neither shown OutOfSync nor pruned although no manifest declares it.
  - The project is unchanged: the whitelist entry was already there. No second source, no new
    repository, nothing a chart controls.
  - The docs call manual tracking metadata on a namespace a workaround at the user's own risk,
    because a namespace may be shared by several Applications. Here each `pr-<repo>-<n>` belongs to one
    Application, named from the same repository and pull request number.
  - Assumes the default tracking method `annotation` (the resource tracking page: the default in
    3.x), no `installationID` in `argocd-cm` (with one, Argo CD also expects the annotation
    `argocd.argoproj.io/installation-id`), and Applications in the `argocd` namespace, so the
    instance name is the bare Application name.
  - Not run on a cluster. A namespace created before this change has no annotation and is not
    adopted once its pull request is closed; remove those by hand, one per closed pull request:
    `kubectl delete namespace pr-<n>`.
  - Rejected: a Namespace manifest in the chart (the author writes the chart and its head is what
    is deployed), and a second source holding a Namespace manifest (a second repository in
    `sourceRepos`, and the notification templates read `.app.spec.source`, which Argo CD
    ignores once `sources` is set, per the multiple sources page).
  - Source read for this, at v3.6.6: gitops-engine `sync_context.go` adds the namespace task
    before the permission check loop; `controller/cache/cache.go` gives a top-level object with
    the tracking annotation its Application's name, and `GetManagedLiveObjs` matches on that
    name; `controller/sort_delete.go` only orders deletion by sync wave.
- **`pr-*` as a destination namespace**: not shown on the projects page; the v3.6.6 source
  matches destination namespaces as globs.
- **Admission policy engine**: ValidatingAdmissionPolicy, built in, so nothing extra to run.
  Pod Security Admission labels were not chosen because the chart may declare its own
  Namespace and override labels (the sync options page says manifest values overwrite
  `managedNamespaceMetadata`). The CEL expressions have not been evaluated by an API server.
- **Triggers**: conditions copied verbatim from the v3.6.6 catalog; names and templates are
  ours. `revisionPath` uses `.app.spec.source.targetRevision` (the head sha) instead of the
  docs' `syncResult.revision`, because a failed sync may have no sync result. When a sync fails
  before any sync result exists, `oncePer` evaluates to empty; whether the trigger then fires
  once or repeatedly is not verified.
- **Deployed comment**: the `success` template's `pullRequestComment` (GitHub service page,
  v3.6.6). The service posts it on every pull request that contains the revision
  (`ListPullRequestsWithCommit` in notifications-engine `pkg/services/github.go`, at the version
  v3.6.6 pins). A new comment per head rather than one comment edited in place (`commentTag`):
  an edit sends no notification, and the service looks for the tagged comment on the first page
  of comments only (30), so on a long pull request it would post a new one anyway. "deployed" or
  "updated" comes from the length of `.app.status.history` (one entry per sync, so the first
  sync of a new Application has one). The template was rendered with Go's `text/template`, not
  on a cluster. The controller does not read the comment.
- **Degraded means failure**: built as asked, but a Deployment whose image is not yet pushed
  becomes Degraded only after its progress deadline (600 s by default) and then turns healthy
  when the image arrives. Both statuses can be posted for one sha; GitHub shows the latest.
  The design treats "not ready in time" as the failure, so the controller should not act on the
  first `failure` alone.
- **HTTPRoute health**: Argo CD v3.6.6 ships a health check for HTTPRoute
  (`resource_customizations/gateway.networking.k8s.io/HTTPRoute/health.lua`), so a route the
  Gateway does not accept (wrong Gateway name, namespace not allowed) probably keeps the preview
  from becoming Healthy, and no `success` is posted. Not verified.
- **Other pull requests' namespaces**: every `pr-*` namespace is a permitted destination, so a
  chart that sets `metadata.namespace` explicitly can write into another preview's namespace.
  Likewise the `Namespace` `pr-*` entry lets a chart declare the Namespace of another pull
  request, of the same or another repository. Expected, not tried: Argo CD writes the chart's Application into that
  namespace's tracking annotation (with a SharedResourceWarning), the two Applications contend
  for it, and whichever holds it when its pull request closes deletes the namespace.
  Both gaps come from one shared project, which cannot tell one `pr-*` namespace from another.
  The project is not templated per pull request (the
  ApplicationSet security page advises against it).
- **The image is public**: no pull secret is configured (see step 7). A private package needs
  one, and the project does not let a preview create a Secret.
- **Previews are read-only**: the chart's `apiKeySecret` is empty, so `POST /items` answers 403.
