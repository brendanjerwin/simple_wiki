---
name: multi-worker-hygiene
description: >-
  Conflict-resolution, rebase, and gate hygiene for concurrent multi-worker
  branches touching shared registries or help docs (especially openui-lang and
  help_page_apps.md). Use when coordinating parallel worker PRs, resolving
  mergiraf or git rebase conflicts, or running multi-branch integration gates.
---

# Multi-Worker Conflict and Rebase Hygiene

Lessons hardened from the `#1320` concurrent worker integration run.

## Append-Only Discipline on Shared Files

When multiple concurrent worker branches modify shared registries or documentation:

- `static/js/openui-lang/library.ts`
- `static/js/openui-lang/library.test.ts`
- `static/js/openui-lang/renderer.test.ts`
- `static/js/openui-lang/page-app-design-system.ts`
- `internal/syspage/embedded/help_page_apps.md`

Enforce **append-only ownership per worker**:

- Each worker adds its own `describe()` block, own component registry line, own CSS banner section, and own help-doc bullet without editing neighbors.
- The coordinator defines an explicit merge order; each subsequent branch rebases onto the updated `main` and **re-runs fast gates before pushing to CI**.

## Resolving `help_page_apps.md` Conflicts

- **Never bulk-union duplicate headings or prose** in `internal/syspage/embedded/help_page_apps.md` — enumerations are shared, and union resolution duplicates the Overview section.
- After every conflict-resolution round, inspect the resolved file and sweep for duplicate `##` headings (every `##` heading must be unique).

## Verifying `mergiraf` Rebases

- Before staging a `mergiraf`-resolved rebase, re-diff the resolved region against `origin/main` with normalized whitespace (`git diff -w`) — apparent deletions are sometimes whitespace realignment rather than real loss.
- Check for silently reshuffled blocks and explicitly verify every intended registry/component block (e.g., `.ref` registry entries) is present on the branch tip before pushing.

## Shell Gates and Tree Cleanliness

- **Fail-fast pipelines:** Always prefix piped verification commands with `set -o pipefail`. Never gate via `cmd | tail -N && echo GREEN` — `tail` masks a failing exit status from `cmd`.
- **Clean tree before push:** Confirm `git status --short` is completely empty before `git push` — uncommitted local fixes do not ride the push and CI evaluates only the committed tree (`#1361` failure class).
- **No colon filenames under `static/`:** Confirm `find static -name '*:*'` returns empty — Go's `//go:embed` walk rejects filenames containing colons (e.g., stray `library.test.ts:530-540` scratch files) and fails compilation.
