# Security

## Report a vulnerability

Use **Security → Report a vulnerability** on GitHub if available. Otherwise contact
the repository owner privately to arrange a reporting channel. Keep reports out of
issues, pull requests and CI logs. Include the affected version, what access was
required, the expected behaviour and a minimal reproduction with invented data.
Remove tokens, keys, session identifiers and private repository content.

## Before running a factory

- Treat issues, repository files, CI output and model responses as untrusted. Limit who
  can apply trigger labels and review changes to `.kfactory/` and workflows.
<<<<<<< HEAD
- On a public repository, set
  [`startApproval: codeowners`](site/content/docs/operations/public-repository.md), so that only a code owner
  starts the factory on an issue.
=======
>>>>>>> origin/main
- On a public repository, only the author of an issue and people with at least the triage role can answer the
  gate's questions. The agents still read every comment on an issue, so check the acceptance
  criteria when strangers have commented.
- Use dedicated GitHub Apps scoped to the watched repository. Follow the
  [permissions table](chart/kfactory/README.md#before-you-install) and require branch
  protection without bypass for the Apps. Keep automatic merging off during evaluation.
- Review [sandbox egress by step](site/content/docs/operations/network-isolation.md#sandbox-egress-by-step).
  Every live role can send data to its configured model. Use a dedicated test cluster until
  you verify that the required kagent runtime connection cannot control other sessions.
  See [network isolation](chart/kfactory/README.md#network-isolation).
- Confirm what data the model provider and snapshot store can receive. Keep App keys
  and model credentials in Kubernetes Secrets. Limit access to those Secrets and to
  the gateway, controller and worker namespaces.
- Listing `normal` or `sensitive` in `merge.autoClasses` lets the factory merge features and changes to
  permissions, secrets or dependencies with no person looking at them. Once `sensitive` is listed,
  `protected_paths` and `sensitive_paths` no longer bring in a person. Only changes to `.kfactory/**`
  on the default branch always need one.
- Automatic security patch merges trust the security reviewers to verify the fix.
  The controller checks their attestations without independently validating the sources.
  Reviewers can ask the MCP server to read public advisory and upstream records even
  in shadow mode. Requests carry no App credentials, but the provider sees the requested
  identifiers. Keep private details out of lookups. Treat returned content as untrusted
  and review your model and network policy before enabling automatic merges.
- If credentials may have leaked, pause processing, revoke the affected credentials,
  inspect repository and cluster activity and replace the Secrets before resuming.
  [Uninstalling the chart](chart/kfactory/README.md#upgrade-and-uninstall) leaves
  controller-managed token Secrets in the namespace.
