---
name: check
description: Check a kfactory blueprint against the repository's issue spec before it is sent.
---

Do this in a fresh agent that has not seen the conversation. Give it only the blueprint file and
the repository.

1. Read `.kfactory/issue-spec.md`, the blueprint and the code it touches.
2. For each issue, list every rule it breaks and quote the text. Do not rewrite anything.
3. For a feature, also say if:
   - the sub-issues together miss part of the parent's result
   - one cannot be tested in isolation, or looks too big for a single coding session
   - one relies on something that no sub-issue it waits for provides
4. Record it with `kfactory blueprint checked --finding "TEXT" FILE`, one `--finding` per problem.
   Leave the flag out only when there are none.
