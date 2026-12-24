---
name: kfactory-setup
description: Guide a person through installing kfactory with the local page that `kfactory setup` opens, which creates the GitHub Apps and shows the next action. Use when someone wants to install kfactory, create its GitHub Apps, or continue a setup that got stuck.
---

# Set up kfactory

1. Ask for the repository (`OWNER/REPO`), the kubeconfig context and the namespace, unless they are
   clear. Never assume the current context is the right cluster.
2. Start `kfactory setup --repo OWNER/REPO --context NAME --namespace NAMESPACE` in the background,
   on the computer where the person's browser is. Give them the address it prints. `--port N` fixes the
   port and `--no-browser` keeps it from opening a browser.
3. The person clicks through the Apps themselves. Do not open the page's links for them.
4. When a step is stuck, ask what it says and help with that one step. If the page says a key is not
   stored yet, do not stop the command: GitHub hands over each key only once.
5. For the later steps the page shows commands, under **Show how** when they are not next. Offer to run them, and wait for a
   yes before anything that changes the cluster or GitHub. For the definition, use the
   `kfactory-definition` skill. For the chart, follow
   [OPERATE.md](https://github.com/paurosello/kfactory/blob/main/OPERATE.md).
   - The Model step accepts the Secret `kfactory-model` or the person's own ModelConfig in the
     namespace. With the key in another Secret it stays open: carry on with the later steps.
   - The page shows the required Helm values. Help the person replace the words in capitals.
   - Installation shows Done once the controller has accepted the definition on the default branch. The
     page cannot check an App whose key was stored by hand, nor branch protection: check those, as
     OPERATE.md describes, before you report success.

Never read, print or ask for an App's private key or the model key.
