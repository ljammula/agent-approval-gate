---
name: before-done
description: Run before claiming a ticket is complete. Do not infer success from intent or a narrow check.
---

# Before done

1. Run `./scripts/check.sh` and read its output to the end. It must print `ALL CHECKS PASSED`.
   If it fails because of your change, fix the cause and run it again. If it fails on something
   your change did not touch (for example a vulnerability in a module you did not add or bump),
   do not work around it: say so in the summary.
2. Re-read the ticket. For every acceptance criterion, name the test that proves it, and confirm
   the test would fail without your change.
3. Self-review the diff (`git diff`) against `docs/engineering-standards.md` and the design guide,
   for the code you added:
   - New functions are small and do one thing; no new branches in a function already over the limit.
   - New handlers stay thin; dependencies are passed in; no new package-level state.
   - Every returned error is wrapped; no error discarded with `_` (except `Close` on a read).
   - Input is validated before use, queries are parameterised, a new endpoint is authorised like
     its neighbours, no secret or personal data reaches logs, code or client errors.
   - Every `//nolint` or `#nosec` you added names the rule and gives a reason.
   - Nothing beyond what the ticket needs.
   Fix what fails before you continue.
4. Check neighbours of what you changed: other callers of the same function or interface, the API
   spec or README for API changes, configuration or allowlists the change needs.
5. `git status` and `git diff --stat`: only files the ticket needs; nothing under the protected
   paths listed in `AGENTS.md`; no tests deleted or skipped.
6. Write the summary file, at most 8 lines and no headings: what changed and why, the test for each
   acceptance criterion, and any assumption or open question. Not the ticket or the gate result:
   the PR shows both.
