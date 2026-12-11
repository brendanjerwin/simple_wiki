#!/usr/bin/env bash
# Finds a free localhost TCP port (whose TLS companion port + 10002 is also free),
# starting at the optional preferred port (default 8200). Prevents concurrent
# agents in sibling git worktrees from colliding on the same E2E port.
set -euo pipefail

START_PORT="${1:-8200}"
node -e '
const net = require("node:net");
const start = Number(process.argv[1]) || 8200;
function checkPort(port) {
  return new Promise((resolve) => {
    const srv = net.createServer();
    srv.once("error", () => resolve(false));
    srv.once("listening", () => srv.close(() => resolve(true)));
    srv.listen(port, "127.0.0.1");
  });
}
(async () => {
  for (let p = start; p < start + 500; p++) {
    if ((await checkPort(p)) && (await checkPort(p + 10002))) {
      process.stdout.write(String(p));
      return;
    }
  }
  process.stderr.write("No free port pair found starting at " + start + "\n");
  process.exit(1);
})();
' "$START_PORT"
