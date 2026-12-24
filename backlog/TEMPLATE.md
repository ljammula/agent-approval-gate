---
id: T-000
title: Short imperative title
type: feature   # feature | bug | chore
status: ready   # ready | in-review | done
# plan: review  # review: waits for you | auto: builds unless it touches .ticket-to-pr/plan-paths | skip; no line: TP_PLAN (.ticket-to-pr/config), review by default
size: medium    # easy | medium | hard: sets gate retries and review fix rounds (.ticket-to-pr/config)
---

## Context
Why this matters and where in the code it lives, if known.

## Acceptance criteria
- [ ] A checkable behavior, ideally an input and the expected output.
- [ ] Error cases that must be handled.

## How we'll know it worked
What you will check after the merge to know the ticket did its job: a behaviour in the running
service, a number that moves, a user who can now do something. Not "the tests pass".

## Out of scope
What not to change.
