---
name: blueprint
description: Turn an idea into one clear GitHub issue, or a plan of several, for kfactory. Use when someone wants to request a change, fix or feature of any size.
---

Help the user describe what they want. Do not design or write the solution.

1. Read `.kfactory/issue-spec.md` if it exists, and the code the idea touches.
2. Ask what you still need to know, at most four short questions. Skip anything the code answers.
3. For small gaps, pick the sensible answer and list it under "Assumptions".
4. Decide if this is one issue or several, with the rules below. Do not ask the user to choose. Say
   what you chose and why in one sentence, and change it if they disagree.
5. Write the blueprint file and run the `check` skill on it. Fix what it finds, and ask
   the user when only they can answer. `kfactory llm commands blueprint` shows the file format.
6. Run `kfactory blueprint show FILE`. Show the user the exact issues, dependencies, trigger label,
   warnings and assumptions. Revise and repeat the check and preview after any change.
7. Only run `kfactory blueprint send FILE` when the user explicitly asks to send the reviewed plan.
   Report the issue links. If interrupted, use the same file to resume.

# One issue or several

If the work fits in a single coding session, write one issue. If not, write a parent and split the
work into sub-issues. Each one must:

- **Be testable in isolation.** Its acceptance criteria can be checked before any later sub-issue
  exists. This matters most: if a part cannot be tested alone, join it to the part it needs.
- **Have a contract with the others.** Say what it provides, and what it relies on from each
  sub-issue it waits for. Describe behaviour and data, not function, field or file names.
- **Fit in a single coding session.** One agent can build and test it in one go. If not, split it
  again where there is a clear contract.
