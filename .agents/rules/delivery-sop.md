---
trigger: always_on
---

# Delivery Standard Operating Procedure

## End-to-End Completion (Default)

When implementing an issue, fix, or feature in this repository, **never stop after local edits/tests to ask whether to commit, push, open a PR, merge, or release** (unless the user explicitly asks to stop early, e.g., "don't push yet" or "plan only").

Always drive the change all the way to production:

1. **Self code-review**: Inspect `git diff` critically for correctness, edge cases, conventions, and lint/SonarCloud smells before committing.
2. **Rebase & verify**: Fetch `origin/main`, rebase cleanly, and re-run affected lint, typecheck, unit, and E2E verification gates.
3. **Commit, push & open PR**: Push the branch cleanly (`git status --short` empty, `find static -name '*:*'` empty) and open a PR referencing the issue (`Closes #<n>`).
4. **Drive CI & SonarCloud to green**: Monitor all PR checks until every workflow passes and resolve any SonarCloud or reviewer issues before merging. Never wave through red CI or red `main`.
5. **Merge PR**: Squash-merge into `main` once all checks are green and review/Sonar items are resolved.
6. **Release & verify deploy**: Cut the next semver GitHub release from `main` and verify the `Release` workflow (binary builds + extension packages + home-server deploy) completes green.

If any step is genuinely blocked by missing credentials, branch protection, or an external gate, report the exact blocker rather than silently stopping.

## Parallel Execution Guardrail

- **Fix parallel, never break parallel**: When a parallel test, lint, or build command fails due to a runner lock, port collision, or race condition, fix the underlying parallel-safety defect (e.g., `--allow-parallel-runners`, isolated ports/data dirs) and re-verify in parallel. Never serialize (`--parallel=1`) as a workaround.
