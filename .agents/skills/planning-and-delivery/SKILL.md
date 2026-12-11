---
name: planning-and-delivery
description: >-
  Workflow for planning non-trivial changes, per-capability TDD todos, mandatory
  end-of-work review subagents, embedded help documentation updates, ADRs,
  README updates, and edit-time/pre-commit lint enforcement. Use when planning a
  feature or refactor, preparing a PR, updating embedded help pages or README,
  or deciding whether to write an ADR.
---

# Planning, Documentation, and Delivery

## Planning Non-Trivial Changes

For any change larger than a typo or single-line fix, write a plan before coding:

- **Plan file first:** Write the plan to a plan file (e.g., `/plan` -> `ExitPlanMode`). The plan file is the authoritative task list, not chat memory.
- **Audit at plan time:** Resolve function names, file paths, error APIs, and framework conventions via `grep`/file reads before locking the plan — do not defer 30-second lookups to implementation time.
- **Per-capability TDD todos:** For each new function, method, or component, emit four discrete todos: **Skeleton -> Red -> Green -> Refactor**.
- **Mirror in harness tasks:** Keep the harness task list (`TaskCreate`/`TaskUpdate`) synced in real time — mark each todo `in_progress` when starting and `completed` immediately when its tests pass (no batching).
- **No off-the-books state mutations:** Every concrete action that mutates state (branching, issue updates, follow-up filings, adjacent refactors, doc updates, lint runs, smoke tests, review subagents, commits, pushes, PRs, deploys) must have a todo before it happens. If you drift, stop and amend the plan.
- **Surface parallelism:** Group todos by dependency; flag independent items with no shared files as parallelizable, and explicitly declare what waiting items depend on.
- **Help docs ride along:** Include the corresponding `internal/syspage/embedded/help_*.md` update inside each feature todo group.
- **Mandatory end-of-work review subagents (before shipping substantive diffs):**
  1. **Plan-vs-code review:** Fresh subagent comparing the plan file against `git diff main...HEAD` to flag unbacked code changes, missing todos, or unapproved design deviations. Block until resolved or explicitly waived.
  2. **Plan-vs-transcript review:** Fresh subagent comparing the plan file against the session transcript (`~/.claude/projects/<project-slug>/<session-id>.jsonl`) to flag off-plan tool calls, skipped todos, or unilateral design changes.
  - Do not skip these reviews because *"the diff looks fine"* — the operator who wrote the code is the wrong person to judge whether they stuck to the plan.

This applies to both human contributors and agents: if you find yourself implementing without a plan, stop and write one.

## Embedded Help Documentation (Part of "Done")

The wiki bundles its help corpus from `internal/syspage/embedded/` and syncs it to the page store on startup (`internal/syspage/loader.go`). Any PR that adds, changes, or removes user- or agent-facing behavior **must** update help in the same PR (never punt to a follow-up):

- New macros, template functions, or page conventions -> update or add `internal/syspage/embedded/help_*.md`.
- New or changed gRPC/MCP tools -> update the relevant help page's **"For Agents"** section.
- New search or tagging behavior -> update `help_search.md` and `help_hashtags.md`.
- New top-level features -> add an entry to `help.md` and a dedicated help page if warranted.

Reviewers should reject feature PRs that omit the corresponding help update.

## Architecture Decision Records (ADRs)

ADRs live in `docs/adrs/`.

- **Write an ADR for:** significant architectural or tech-stack choices, architectural patterns (event sourcing, CQRS, storage primitives), cross-cutting concerns (observability, security, auth), trade-offs with lasting consequences, or decisions future maintainers will question (e.g., *"Choose gRPC-Web over REST for frontend-backend communication"*).
- **Do NOT write an ADR for:** simple component implementations, UI styling, routine feature additions, standard library usage, or minor refactors (e.g., *"Add a version display component in the bottom-right corner"*).

## README Voice

When updating `README.md`, match the tone and marketing voice of the rest of the file — it is the public face of the project.

## Linters, Edit-Time Hooks, and Commit Checklist

- **Edit-time enforcement (Claude Code):** `.claude/settings.json` runs `.claude/hooks/run-opengrep-on-write.sh` and `.claude/hooks/check-lint-suppressions.sh` on `Edit|Write|NotebookEdit` against changed files using `.semgrep/rules.yml` (shared with CI's `opengrep` job).
- **Justified rule bypass:** For a genuine single-line exception, add `// nosemgrep:<rule-id>` with a brief justification comment on the offending line. Never disable hooks or rules globally.
- **Before committing and pushing:**
  1. Run `./scripts/verify_before_push.sh [base_ref]` (Nx-powered affected lint, typecheck, unit tests, and E2E slices with caching).
  2. Start the application (`devbox services start`) and verify interactive behavior for UI/server changes.
  3. Audit newly written tests against `testing-conventions`.
  4. Follow `ship-and-release` (and `.agents/rules/delivery-sop.md`) for rebasing, PR creation, CI/SonarCloud verification, merging, and release.
