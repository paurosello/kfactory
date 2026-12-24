---
title: "Examples"
weight: 12
---

# Examples

Each example below is a real issue that kfactory worked on in the
[kfactory-demo](https://github.com/paurosello/kfactory-demo) repository, a small Python
inventory service. Open the issue and its pull request to see what the agents wrote at each
stage: the gate's acceptance criteria, the author's commits, the CI results, the reviews, the
proof bundle and the hand-off to a person.

The demo runs with automatic merging off, so every example ends with a person's review
request or a hand-off. None of the pull requests was merged by kfactory.

A pull request's description is written in round 1. Where a run took more rounds, read the
commits and reviews for what changed after that.

## A clear issue, done in one round

**Issue:** [Sort GET /items by quantity](https://github.com/paurosello/kfactory-demo/issues/54) ·
**PR:** [#55](https://github.com/paurosello/kfactory-demo/pull/55)

The smooth path. The gate turns the issue into acceptance criteria, the author opens a draft
pull request, CI passes and both reviewers pass it. kfactory posts the proof bundle and asks a
person to review.

What to look for: the gate's criteria on the issue, the acceptance tester's review that goes
through each criterion, and the proof comment that lists the rounds, verdicts and check results.

## CI fails, the next round fixes it

**Issue:** [#68](https://github.com/paurosello/kfactory-demo/issues/68) ·
**PR:** [#70](https://github.com/paurosello/kfactory-demo/pull/70)

The issue adds a new chart resource, and CI requires a setting on it that the issue never
mentions. In round 1 kube-linter
[failed the `security-scan` check](https://github.com/paurosello/kfactory-demo/actions/runs/51572746526/job/159395179695)
because its `pdb-unhealthy-pod-eviction-policy` check found the setting missing.
kfactory sent the failure back to the author before any reviewer ran. In round 2 the author
added the missing line and a test, and CI and both reviewers passed the new head.

What to look for: the failed check on the first commit, and the proof that names the second.

## A reviewer finds a bug, the author fixes it

**Issue:** [Read GET /items one page at a time](https://github.com/paurosello/kfactory-demo/issues/58) ·
**PR:** [#59](https://github.com/paurosello/kfactory-demo/pull/59)

CI was green and the unit tests passed, but the acceptance tester sent its own requests to the
running service and found that a very long `limit` value closed the connection instead of
answering 400. It asked for changes on the line at fault. The author fixed it on the same
branch in round 2, added regression tests, and both reviewers passed the new commit.

What to look for: the
[review that asks for changes](https://github.com/paurosello/kfactory-demo/pull/59#pullrequestreview-6494381784),
the [comment on the code line](https://github.com/paurosello/kfactory-demo/pull/59#discussion_r5044763136),
and the second round's reviews judging the new head.

## The author declines and hands off

**Issue:** [#69](https://github.com/paurosello/kfactory-demo/issues/69) ·
**PR:** [#71](https://github.com/paurosello/kfactory-demo/pull/71)

The issue needs a one-line docs fix and a change to a workflow file, which agents may not
make. The author fixed what it could. When the acceptance tester asked for the workflow change,
the author had nothing left that it was allowed to change, so in round 2 it
[declined](https://github.com/paurosello/kfactory-demo/pull/71#issuecomment-8031230949) and
handed the issue to a person with the exact lines to add.

What to look for: the decline comment, and the `kfactory:needs-human` label on the issue.

## The round limit sends the work to a person

**Issue:** [Add a smoke test command and run it in CI](https://github.com/paurosello/kfactory-demo/issues/60) ·
**PR:** [#61](https://github.com/paurosello/kfactory-demo/pull/61)

The issue asks for a new command and a CI step that runs it. Agents may not change workflow
files, so the author can't finish the CI part. Over three rounds the reviewers caught an open
network port, then a side effect of that fix, and the author fixed both. The missing CI step
remained, so after the third round kfactory stopped, labelled the issue `kfactory:needs-human`
and explained why in a comment.

What to look for: the reviews in each round, and the
[hand-off comment](https://github.com/paurosello/kfactory-demo/pull/61#issuecomment-8029693686).

## The gate asks before any code is written

**Issue:** [Warn when stock is low](https://github.com/paurosello/kfactory-demo/issues/62)

The issue leaves the important decisions open. Instead of guessing, the gate
[asks four questions](https://github.com/paurosello/kfactory-demo/issues/62#issuecomment-8029769377)
and labels the issue `kfactory:needs-info`. No branch or pull request exists yet. Once a person
answered in a comment, the gate posted criteria and the work continued to
[PR #67](https://github.com/paurosello/kfactory-demo/pull/67) without anyone touching labels.

What to look for: the gate's questions, the person's answer, and the criteria the gate posts
after it.

## Two issues at once

**Issues:** [#63](https://github.com/paurosello/kfactory-demo/issues/63) and
[#64](https://github.com/paurosello/kfactory-demo/issues/64) ·
**PRs:** [#66](https://github.com/paurosello/kfactory-demo/pull/66) and
[#65](https://github.com/paurosello/kfactory-demo/pull/65)

Two independent issues labelled within seconds of each other. Each gets its own branch,
agents, reviews and proof, and neither depends on the other. In #63 both reviewers found, on
their own, that an item code ending in a line break broke the `Location` header, and the author
[fixed it in round 2](https://github.com/paurosello/kfactory-demo/pull/66#pullrequestreview-6495425314).

## Try it yourself

[Run your first issue](../getting-started/first-issue/) walks through the same flow on your own
repository.
