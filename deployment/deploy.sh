#!/bin/bash
set -e

# This script runs on the remote server after files are uploaded
# It combines the pre-deploy and post-deploy logic into a single script

VERSION="$1"

# Validate version argument
if [[ -z "$VERSION" ]]; then
  echo "❌ ERROR: Version argument is required" >&2
  echo "Usage: $0 <version>" >&2
  exit 1
fi

echo "=== Starting deployment of $VERSION ==="

# Verify deployment directory exists
if [[ ! -d "/srv/wiki" ]]; then
  echo "❌ ERROR: Deployment directory /srv/wiki does not exist" >&2
  exit 1
fi

# Refuse to touch the running service when the uploaded package is broken.
# v3.182.0 shipped a unit with a literal ${SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED}
# placeholder (release.yml never rendered it), the binary refused to start on
# "invalid boolean value", and the rollback put back a binary that read the same
# broken unit — a 4-minute outage. Fail here instead, before stopping anything.
if [[ ! -f /tmp/deployment-package/verify-deployment-package.sh ]]; then
  echo "❌ ERROR: Missing /tmp/deployment-package/verify-deployment-package.sh; refusing to stop the service" >&2
  exit 1
fi
if ! bash /tmp/deployment-package/verify-deployment-package.sh /tmp/deployment-package; then
  echo "❌ ERROR: Deployment package failed pre-flight; refusing to stop the service" >&2
  exit 1
fi

# Create new data backup with timestamp before pruning older backups.
# Use rsync --link-dest against the previous backup snapshot (NOT live data/)
# when available so unchanged uploaded blobs/pages are hard-linked in seconds
# while live data/ remains completely isolated. Fall back to reflink-aware cp.
cd /srv/wiki
PREV_BAK="$(sudo bash -c 'ls -1td data_bak_* 2>/dev/null | head -n 1 || true')"
TIMESTAMP=$(date +%Y%m%d_%H%M%S)
echo "Creating data backup: data_bak_$TIMESTAMP"
if command -v rsync >/dev/null 2>&1 && [[ -n "$PREV_BAK" && -d "/srv/wiki/$PREV_BAK" ]]; then
  echo "Using incremental snapshot against $PREV_BAK"
  # The wiki-deploy sudoers allowlist grants NOPASSWD for /bin/bash, /bin/cp,
  # /bin/chown, /bin/chmod, /bin/mkdir, /bin/systemctl and /usr/bin/xargs only:
  # a bare `sudo rsync` fails with "a password is required" and aborts the
  # deploy. Run rsync through the allowed shell and pass the paths as
  # positional args so no path data is interpolated into the command string.
  sudo bash -c 'rsync -a --link-dest="$1" /srv/wiki/data/ "$2"' _ "/srv/wiki/$PREV_BAK" "/srv/wiki/data_bak_$TIMESTAMP/"
else
  sudo cp -a --reflink=auto data "data_bak_$TIMESTAMP"
fi

# Clean up old data backups, keeping only the 2 most recent
sudo bash -c 'ls -1td data_bak_* 2>/dev/null | tail -n +3 | xargs -r rm -rf || true'
# Back up current binary and unit so a rollback reverts BOTH halves of the
# deployment: restoring only the binary leaves the failed unit installed, which
# is what kept production down after v3.182.0.
echo "Backing up current binary and systemd unit"
sudo cp /srv/wiki/bin/simple_wiki /srv/wiki/bin/simple_wiki.backup || true
sudo cp /etc/systemd/system/simple_wiki.service /srv/wiki/simple_wiki.service.backup || true

# Stop the service
echo "Stopping simple_wiki service"
sudo systemctl stop simple_wiki

# Install/update systemd service
echo "Installing systemd service"
sudo cp /tmp/deployment-package/simple_wiki.service /etc/systemd/system/simple_wiki.service
sudo chown root:root /etc/systemd/system/simple_wiki.service
sudo chmod 600 /etc/systemd/system/simple_wiki.service
sudo systemctl daemon-reload
sudo systemctl enable simple_wiki

# Move new binary to final location
echo "Installing new binary"
sudo cp /tmp/deployment-package/simple_wiki-linux-amd64 /srv/wiki/bin/simple_wiki
sudo chown root:root /srv/wiki/bin/simple_wiki
sudo chmod 755 /srv/wiki/bin/simple_wiki

# Ensure directories exist
sudo mkdir -p /srv/wiki/bin /srv/wiki/data
sudo chmod 755 /srv/wiki/bin
sudo chmod 777 /srv/wiki

# Start the service
echo "Starting simple_wiki service"
sudo systemctl start simple_wiki

# Wait for service to become ready (with retry loop)
echo "Waiting for service to become ready..."
HEALTH_CHECK_PASSED=false
for i in $(seq 1 30); do
  sleep 2
  if sudo systemctl is-active --quiet simple_wiki && curl -s -f -L -k --connect-timeout 5 --max-time 10 http://localhost:80/ >/dev/null 2>&1; then
    HEALTH_CHECK_PASSED=true
    break
  fi
  echo "  attempt $i/30: service not ready yet..."
done

if $HEALTH_CHECK_PASSED; then
  echo "✅ Service is running"
  echo "✅ HTTP health check passed"
  echo "🎉 Deployment of $VERSION completed successfully!"
else
  if ! sudo systemctl is-active --quiet simple_wiki; then
    echo "❌ Service failed to start" >&2
  else
    echo "❌ HTTP health check failed after 30 attempts" >&2
  fi
  echo "Service status:" >&2
  sudo systemctl status simple_wiki --no-pager >&2 || true

  echo "Attempting rollback..." >&2
  if [[ -f /srv/wiki/bin/simple_wiki.backup && -f /srv/wiki/simple_wiki.service.backup ]]; then
    echo "Restoring binary and systemd unit from backup"
    sudo cp /srv/wiki/bin/simple_wiki.backup /srv/wiki/bin/simple_wiki
    sudo cp /srv/wiki/simple_wiki.service.backup /etc/systemd/system/simple_wiki.service
    sudo chown root:root /etc/systemd/system/simple_wiki.service
    sudo chmod 600 /etc/systemd/system/simple_wiki.service
    sudo systemctl daemon-reload
    sudo systemctl restart simple_wiki
    echo "Rollback completed - previous binary and unit restored"
  else
    echo "❌ ERROR: No backup binary at /srv/wiki/bin/simple_wiki.backup or no unit backup at /srv/wiki/simple_wiki.service.backup" >&2
    echo "Manual intervention required to restore service" >&2
  fi
  exit 1
fi

echo "=== Deployment completed successfully ==="
