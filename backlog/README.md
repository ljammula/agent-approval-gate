# Backlog

One markdown file per ticket, named `T-<number>-<short-name>.md`; start from `TEMPLATE.md`.

- **Status:** `ready`, then `in-review` (set by the PR), then `done` (you set it on merge). Only `ready` tickets run.
- **Plan:** every ticket is planned first and the plan waits in the repo's `.ticket-to-pr/plans/<ticket id>/` (gitignored: a PR carries code, never a plan) for you to read and edit; the run prints how to build it. `plan: auto` builds without waiting; `plan: skip` is for trivial changes. A plan that changes a protected path (`.github/`, `scripts/`, `AGENTS.md`...) is never built: the run stops `NOT DONE` and a person makes that change. After a build, `built.md` in the folder names the PR.
- **Run one:** `ticket-to-pr T-001`, or on Actions **Actions > Ticket to PR > Run workflow** (`gh workflow run ticket.yml -f ticket=backlog/T-001-example.md -f agent=claude`).
- **Project board:** open an issue for the ticket and put `Closes #<issue>` in it; the merge moves the card to Done.
