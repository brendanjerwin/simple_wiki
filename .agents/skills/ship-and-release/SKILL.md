---
name: ship-and-release
description: >-
  End-to-end PR, green CI, merge, and GitHub release + home-server deploy
  runbook for simple_wiki. Use after implementation is verified locally to
  rebase, open the PR, monitor CI to green, merge, and cut the next release.
---

# Ship and Release (`simple_wiki`)

## Steps

1. **Pre-flight sync & verification**:
   - Run `git fetch origin main` and rebase onto `origin/main`.
   - If a new E2E spec was added under `e2e/tests/`, register it in `tools/nx-plugin/slices.ts` and verify `devbox run -- bun test tools/nx-plugin`.
   - Run `devbox run affected:lint`, `devbox run affected:typecheck`, and `devbox run affected:test`.
   - Run affected Playwright E2E specs on an isolated port so concurrent worktrees on `:8090` never collide:
     `SW_E2E_PORT=8195 SW_E2E_DATA_DIR=test-data-<branch> devbox run e2e:test -- tests/<spec>.spec.ts`
   - Self-review `git diff origin/main...HEAD` and confirm `git status --short` is clean and `find static -name '*:*'` is empty.
2. **Push & open PR**:
   - `git push -u origin HEAD`
   - `gh pr create` with a concise summary, `Closes #<issue>`, and verification receipts.
3. **Monitor CI & SonarCloud to green**:
   - Watch checks with `gh pr checks <pr> --watch --interval 15` until every workflow (`Go`, `Frontend`, `End-to-End`, `CodeQL`, `SonarCloud`, `Release`) passes.
   - Check SonarCloud issues (`curl -s "https://sonarcloud.io/api/issues/search?componentKeys=brendanjerwin_simple_wiki&pullRequest=<pr>&statuses=OPEN,CONFIRMED"`) and PR reviews/comments via REST API; fix any issue before merging.
4. **Merge PR**:
   - `gh pr merge <pr> --squash --delete-branch` (only after all checks are green).
5. **Cut GitHub release & verify deploy**:
   - Check recent tags via `gh release list --limit 5` and choose the next semver tag (`v3.<minor+1>.0` for `feat`, `v3.<minor>.<patch+1>` for `fix`).
   - Run `gh release create <tag> --target main --generate-notes` (triggers `.github/workflows/release.yml`, which builds all 4 OS/arch binaries + extensions and deploys to the home server).
   - Monitor the triggered `Release` workflow run with `gh run list --workflow=release.yml --limit 3` and `gh run watch <run-id>` until every build leg and `Deploy to Home Server` pass.
