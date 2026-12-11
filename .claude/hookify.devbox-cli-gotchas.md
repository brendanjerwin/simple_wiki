---
name: devbox-cli-gotchas
enabled: true
event: bash
action: warn
conditions:
  - field: command
    operator: regex_match
    pattern: devbox\s+shell\s+--|devbox\s+run\s+(go:test|fe:test|fe:lint:fix|e2e:test|e2e:test:headed|lint:md|nx|affected(:plan|:test|:lint|:typecheck|:e2e)?)\s+(?!--(\s|$))[^&|;>\s]
---

# Devbox CLI Syntax Warning

Two common Devbox mistakes either fail outright or silently run the entire test/lint suite:

1. **Never use `devbox shell -- <cmd>`.** `devbox shell` is interactive-only and errors with `unknown command`. Use **`devbox run -- <cmd> [args...]`** instead:

   ```bash
   devbox run -- markdownlint AGENTS.md
   devbox run -- bun test tools/nx-plugin/
   ```

2. **Always put `--` before arguments passed to a Devbox script.** Without `--`, Devbox drops or rejects your arguments and can silently run the full suite:

   ```bash
   # Wrong (drops arg and runs all 63 Go packages!):
   devbox run go:test ./internal/syspage/...

   # Right:
   devbox run go:test -- ./internal/syspage/...
   devbox run fe:test -- web-components/error-display.test.ts
   devbox run e2e:test -- tests/page-chat-panel.spec.ts
   devbox run lint:md -- AGENTS.md
   devbox run affected:plan -- --json
   ```

Prefer `devbox run affected:plan` and `devbox run affected` (or `./scripts/verify_before_push.sh`) so Nx automatically runs only the checks affected by your diff.
