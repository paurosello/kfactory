# What an issue must contain

- **Problem**: what is wrong or missing, as the user sees it, and where it happens.
- **Desired behaviour**: what should be true afterwards, as the user would see it.
- **Acceptance criteria**: a checklist anyone can verify without reading code, including anything
  that must stay as it is.
- **Related issues and pull requests**: links, if there are any. Only from the same repository, unless
  one from another repository is directly relevant to this issue.

Keep it short. A developer with a different solution in mind should still find every line true.

# What an issue must not contain

- **Technical decisions**: files, lines or functions to change, proposed code or design, or names for
  new APIs, fields, flags or settings.
- **Root-cause theories**: why the code behaves this way.
- **Estimates and ownership**: how long it takes, or which team or component should do it.

These are fine:

- What the user saw or ran: exact error output, versions, commands and steps to reproduce, even when
  they contain file or function names.
- Existing features and resources, by name, when the problem cannot be described without them.
- A real constraint with its reason: "must work without network access, because of air-gapped installs".

# When an issue breaks these rules

Do not accept the issue. Say what is missing or does not belong. For a technical decision, ask the
author to describe the behaviour they want instead. Suggest the kfactory Studio plugin for writing it.
