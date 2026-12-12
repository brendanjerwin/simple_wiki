#!/usr/bin/env bash
# Render deployment/simple_wiki.service into a host-installable unit file.
#
# systemd does NOT expand ${VAR} inside Environment= directives, so every
# placeholder must be interpolated in CI before the unit is uploaded. Both
# deployment paths (release.yml for `release: created`, deploy.yml for
# workflow_dispatch) call THIS script so the substitution set can never drift
# between them: v3.182.0 added ten SIMPLE_WIKI_SEMANTIC_* placeholders to the
# template and updated only deploy.yml, so the release path shipped literal
# `${SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED}` to the host and crash-looped
# production on "invalid boolean value".
#
# Usage: render-service.sh [template] [output]
#   template  defaults to deployment/simple_wiki.service
#   output    defaults to deployment-package/simple_wiki.service
#
# Values come from the caller's environment (CI injects repo secrets there).
# Unset optional values render as empty, which the server treats as "not
# configured"; booleans must never render empty or as a placeholder because the
# parser rejects both, so they get an explicit default below.
set -euo pipefail

template="${1:-deployment/simple_wiki.service}"
output="${2:-deployment-package/simple_wiki.service}"

if [[ ! -f "$template" ]]; then
  echo "ERROR: unit template not found: $template" >&2
  exit 1
fi

# A braced placeholder is `$` immediately followed by `{`; a bare one is `$`
# immediately followed by an identifier character. Only the braced form is
# supported because it keeps the leftover scan precise: a bare $NAME would be
# indistinguishable from a literal dollar sign inside a rendered secret.
if bare_usage=$(grep -nE '\$[A-Za-z_]' "$template"); then
  echo "ERROR: $template uses bare \$NAME placeholders; use \${NAME} instead:" >&2
  echo "$bare_usage" >&2
  exit 1
fi

placeholder_re='\$\{[A-Za-z_][A-Za-z0-9_]*\}'
mapfile -t vars < <(grep -oE "$placeholder_re" "$template" | tr -d '${}' | sort -u)

# Empty is not a valid boolean for the server's strict parser.
declare -A defaults=([SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED]=false)
for name in "${vars[@]}"; do
  if [[ -z "${!name:-}" && -n "${defaults[$name]:-}" ]]; then
    printf -v "$name" '%s' "${defaults[$name]}"
    export "$name"
  fi
done

substitution_list=''
for name in "${vars[@]}"; do
  substitution_list+="\${$name} "
done

mkdir -p "$(dirname "$output")"
envsubst "$substitution_list" <"$template" >"$output"

if leftover=$(grep -nE "$placeholder_re" "$output"); then
  echo "ERROR: $output still contains unrendered placeholders:" >&2
  echo "$leftover" >&2
  exit 1
fi

echo "Rendered $output (${#vars[@]} variables)"
