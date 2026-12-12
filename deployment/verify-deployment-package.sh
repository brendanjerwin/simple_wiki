#!/usr/bin/env bash
# Pre-flight an uploaded deployment package before the host service is touched.
#
# Runs in CI right after `render-service.sh` (so a broken unit fails the build
# instead of the deployment) and again on the host at the top of `deploy.sh`
# (so nothing is stopped until the package proves usable).
#
# Usage: verify-deployment-package.sh [package-dir]
set -euo pipefail

package_dir="${1:-/tmp/deployment-package}"
unit="$package_dir/simple_wiki.service"
binary="$package_dir/simple_wiki-linux-amd64"
placeholder_re='\$\{[A-Za-z_][A-Za-z0-9_]*\}'

if [[ ! -f "$unit" ]]; then
  echo "ERROR: missing unit file: $unit" >&2
  exit 1
fi
if [[ ! -s "$binary" ]]; then
  echo "ERROR: missing or empty binary: $binary" >&2
  exit 1
fi

# systemd does not expand ${VAR}; a leftover placeholder means the render step
# never substituted it. v3.182.0 shipped exactly this and crash-looped the
# service on "invalid boolean value".
if unrendered=$(grep -nE "$placeholder_re" "$unit"); then
  echo "ERROR: $unit contains unrendered placeholders:" >&2
  echo "$unrendered" >&2
  echo "Render the unit with deployment/render-service.sh" >&2
  exit 1
fi
exec_start_path=$(sed -n 's/^ExecStart=\([^ ]*\).*/\1/p' "$unit" | head -n 1)
if command -v systemd-analyze >/dev/null 2>&1 && [[ -x "$exec_start_path" ]]; then
  # --man=no keeps the check offline. Verify only where the target binary is
  # installed: CI renders the unit before upload and has no /srv/wiki tree.
  if ! systemd-analyze verify --man=no "$unit" >&2; then
    echo "ERROR: systemd rejects $unit" >&2
    exit 1
  fi
fi

echo "Deployment package verified: $package_dir"
