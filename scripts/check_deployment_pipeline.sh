#!/usr/bin/env bash
# Guard the two home-server deployment paths against silent drift.
#
# Both `.github/workflows/release.yml` (release: created) and
# `.github/workflows/deploy.yml` (workflow_dispatch) render
# `deployment/simple_wiki.service` before upload. v3.182.0 added ten
# SIMPLE_WIKI_SEMANTIC_* placeholders to the unit template and updated only
# deploy.yml, so the release path shipped a literal
# `${SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED}` to the host, the binary rejected
# "invalid boolean value", and production crash-looped.
#
# This check fails a PR/push run when:
#   1. the unit template no longer renders cleanly with nothing configured, or
#   2. the two workflows declare different environment keys for that step.
#
# Run from the repository root. Exits 0 when both properties hold.
set -euo pipefail

renderer=deployment/render-service.sh
release_workflow=.github/workflows/release.yml
dispatch_workflow=.github/workflows/deploy.yml
rendered="$(mktemp -d)/simple_wiki.service"
trap 'rm -rf "$(dirname "$rendered")"' EXIT

# Empty environment: booleans must fall back to the renderer's defaults, the
# rest may render empty ("not configured").
env -u SIMPLE_WIKI_GOOGLE_TASKS_CLIENT_ID \
  -u SIMPLE_WIKI_GOOGLE_TASKS_CLIENT_SECRET \
  -u SIMPLE_WIKI_GOOGLE_TASKS_REDIRECT_URI \
  -u SIMPLE_WIKI_TRUSTED_PROXY_SECRET \
  -u SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED \
  -u SIMPLE_WIKI_OMNIROUTE_BASE_URL \
  -u SIMPLE_WIKI_OMNIROUTE_API_KEY \
  -u SIMPLE_WIKI_EMBED_MODEL \
  -u SIMPLE_WIKI_QDRANT_ADDR \
  -u SIMPLE_WIKI_QDRANT_API_KEY \
  -u SIMPLE_WIKI_QDRANT_USE_TLS \
  -u SIMPLE_WIKI_QDRANT_COLLECTION \
  -u SIMPLE_WIKI_EMBED_MODE \
  -u SIMPLE_WIKI_EMBED_SCORE_THRESHOLD \
  bash "$renderer" deployment/simple_wiki.service "$rendered"

# The verifier is what deploy.sh runs on the host before stopping the service;
# exercise it against exactly what CI would upload (binary content is
# irrelevant to the checks, so a stand-in keeps the check fast).
printf 'stand-in binary\n' >"$(dirname "$rendered")/simple_wiki-linux-amd64"
bash deployment/verify-deployment-package.sh "$(dirname "$rendered")"

env_keys() {
  awk '
    /^      - name: Prepare deployment files$/ { in_step = 1; next }
    in_step && /^        run: / { exit }
    in_step && /^          [A-Za-z_][A-Za-z0-9_]*:/ {
      key = $0
      sub(/^ +/, "", key)
      sub(/:.*/, "", key)
      print key
    }
  ' "$1" | sort
}

release_keys=$(env_keys "$release_workflow")
dispatch_keys=$(env_keys "$dispatch_workflow")

if [[ -z "$release_keys" || -z "$dispatch_keys" ]]; then
  echo "ERROR: no environment keys found in a Prepare deployment files step" >&2
  echo "release.yml: [${release_keys//$'\n'/ }] deploy.yml: [${dispatch_keys//$'\n'/ }]" >&2
  exit 1
fi

if ! diff <(echo "$release_keys") <(echo "$dispatch_keys") >/dev/null; then
  echo "ERROR: deployment env keys differ between $release_workflow and $dispatch_workflow:" >&2
  diff <(echo "$release_keys") <(echo "$dispatch_keys") >&2 || true
  exit 1
fi

echo "deployment pipeline checks passed ($(echo "$release_keys" | wc -l | tr -d ' ') shared env keys)"
