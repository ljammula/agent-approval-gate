---
name: tdd
description: Test-driven development for a ticket or bug fix in this repo. Use before writing production code for any acceptance criterion.
---

# TDD

For each acceptance criterion in the ticket:

1. **Red.** Write the smallest test that states the criterion. For a bug, the test reproduces the bug.
   Run only that test and confirm it fails for the expected reason (not a compile error or a typo).
2. **Green.** Write the least production code that makes it pass. Run the focused package tests.
3. **Refactor.** Only code you wrote in this cycle, and only where it breaks
   `docs/engineering-standards.md`. Often there is nothing to do. Run the tests again after each step.

Rules:
- Every acceptance criterion maps to at least one test you can name.
- Use a table of named cases with `t.Run` when two or more cases share setup and assertions;
  otherwise plain subtests. In an existing test file, follow its style.
- Unit tests use fakes or the repository's existing test helpers, never live services.
- Cover the error paths the ticket mentions (bad input, not found), not only the happy path.
- Never change an existing test's expectation to make it pass unless the ticket explicitly changes
  that behaviour; say so in the summary when it does.
