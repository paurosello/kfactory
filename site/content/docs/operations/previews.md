---
title: "Preview environments"
weight: 30
---

# Preview environments

When the route asks for a preview, the controller adds the `preview` label to the pull request
once the required checks passed and every security reviewer passed the head. It then waits for
the preview's status (`argocd/preview` by default) before the merge decision. A new head loses
the label until its own security review passed, so agent code reaches the preview cluster only
after a security review. The label also comes off before the author gets a further round, which
removes the preview until the new head passed its security review.
kfactory does not deploy previews itself: an Argo CD on a preview cluster does, from the
manifests in [`preview/`](https://github.com/paurosello/kfactory/tree/main/preview).

> [!WARNING]
> Previews are experimental. An earlier trial ran these manifests on one lab cluster; the
> `Degraded` trigger and namespace removal have not run since they were added.

## When a preview is needed

- The class is `normal` or `sensitive`, or the diff touches `preview_paths`.
- A [router](../../concepts/routing#the-router) asked for one.

`preview_paths` defaults to `deploy/**` only. For a web app, add the templates, static files and
rendering code (for example `web/**`) so a small change to a page still gets a preview; see
[Route policy](../../configuration/policy).

The preview's deadline is `limits.checksTimeoutSeconds` after the security verdict. A preview
context that never reports by then hands the issue to a person. A preview failure waits until
the deadline, since the status may still turn green, and then starts another author round.

Argo CD polls for labelled pull requests every 60 seconds. If the author pushes while the label
is on, Argo CD can pick up the new head in the seconds before the controller removes the label.

## The manifests

| File | What it is |
| --- | --- |
| `applicationset.yaml` | Pull request generator (label `preview`, polling every 60 s), one per repository: ApplicationSet `<repo>-previews`. One Application `<repo>-pr-<n>` per pull request: the repository's chart in `deploy/` at the head SHA, host `pr-<n>-<repo>.<domain>`, namespace `pr-<repo>-<n>`. |
| `appproject.yaml` | Project `kfactory-previews`: the repositories in `sourceRepos` only, namespaces `pr-*` only, no cluster-scoped kinds except Namespaces named `pr-*`. |
| `notifications.yaml` | Argo CD Notifications as a GitHub App: the status `argocd/preview`, linking to the preview host, and a comment on the pull request each time a head is deployed. |
| `policy/preview-pods.yaml` | A ValidatingAdmissionPolicy: no privileged containers, `hostPath` or host network in `pr-*`. |

If your definition changes `labels.preview` or `checks.preview`, change the same names in
`applicationset.yaml` and `notifications.yaml`.

## Set it up

You need a Kubernetes 1.30+ cluster, a Gateway API implementation with a Gateway for
`*.<preview domain>`, wildcard DNS (and a wildcard certificate for TLS), and the **preview
GitHub App** (contents read, pull requests write, commit statuses write) installed on the
previewed repositories only. Pull requests write is for the deployed comment; an App set up with
read needs the permission raised and accepted on its installation, or the comment fails (the
status is still set).

The Gateway is the one the demo repository's chart names in `deploy/values.yaml`, under
`gateway.name` and `gateway.namespace`: previews set only the image tag and the host, so the
preview's route attaches to that Gateway. The demo repositories name `lab-gateway` in
`agentgateway-system` today.

1. Create two Secrets in `argocd` from the App's key file: a `repo-creds` Secret for the
   generator and repository server, and `argocd-notifications-secret` for notifications. The
   commands are in [`preview/README.md`](https://github.com/paurosello/kfactory/blob/main/preview/README.md).
2. Replace the placeholders `OWNER`, `REPO`, the preview domain and the App and installation IDs.
   `REPO` is also part of the names, namespace and host, so there it must be lowercase letters,
   digits and `-`, at most 50 characters; for a name with uppercase letters, dots or underscores,
   write a lowercase form with `-` in those places.
3. Install in this order:

   ```sh
   kubectl create namespace argocd
   kubectl apply -n argocd --server-side --force-conflicts \
     -f https://raw.githubusercontent.com/argoproj/argo-cd/<version>/manifests/install.yaml
   kubectl apply -f policy/preview-pods.yaml   # before any preview exists
   kubectl apply -f appproject.yaml
   kubectl apply -f notifications.yaml
   kubectl apply -f applicationset.yaml        # last: it starts creating Applications
   ```

4. Make sure the image the chart deploys is built for the preview cluster's architecture and
   pullable without credentials: no preview may create a pull Secret.

Set `checks.previewUrl` in the Helm values, for example
`https://pr-{number}-{repo}.preview.example`, to put the link in the proof bundle. `{number}` is
replaced by the pull request number, `{owner}` and `{repo}` by its repository (`{repo}` without the
owner, as written in `github.repositories`). A template with `{number}` alone works for one
repository; with several, pull request 1 of each would link the same preview.

## A second repository

Each repository gets its own ApplicationSet; all share the one project, which is not templated
(the Argo CD ApplicationSet security page advises against templating `project`).

1. Copy `applicationset.yaml` with the second repository's `OWNER` and `REPO`, same preview domain.
2. Add `https://github.com/OWNER/<repo>.git` to `sourceRepos` in `appproject.yaml` and apply it.
3. Install the preview GitHub App on the second repository too. With the same owner, the
   installation ID in `notifications.yaml` and the `repo-creds` Secret stay as they are.
4. Apply the copy.
5. Put `{repo}` in `checks.previewUrl`, for example `https://pr-{number}-{repo}.preview.example`,
   so that each repository's proof bundle links its own preview.

The fence is shared: one repository's chart can write into another repository's `pr-*`
namespaces, as it can into another pull request's. Use a separate preview cluster when the
repositories must not reach each other's previews.

## Check it

- `kubectl -n argocd get applicationset <repo>-previews -o yaml` shows no error conditions. A
  condition with `404 Not Found` for `.../repos/OWNER/<repo>/pulls` means the preview App is not
  installed on that repository. Once it is, the error clears at a later poll, which can take a
  few minutes, or at once after
  `kubectl -n argocd annotate applicationset <repo>-previews argocd.argoproj.io/application-set-refresh=true --overwrite`.
- Label an open pull request `preview`. Within about a minute `<repo>-pr-<n>` appears in
  `kubectl -n argocd get applications`, and the head gets `argocd/preview`. Once the preview is
  synced and healthy, the preview App comments on the pull request: `Preview deployed: <url>` for
  the first head, `Preview updated: <url>` for each later one. A failure posts no comment.
- A chart that adds cluster-scoped or RBAC objects fails to sync with "is not permitted in
  project". That sets no status; the controller sees it only through its timeout.
- Closing the pull request (or removing the label) deletes the Application and its resources.
  The `pr-<repo>-<n>` namespace should go with it through its tracking annotation, but that has not
  run yet; namespaces from before that change must be deleted by hand.

## Limits

- Reviewers do not reach the preview.
- Every `pr-*` namespace is a permitted destination, so one preview's chart can write into
  another's namespace. The project cannot tell them apart.
