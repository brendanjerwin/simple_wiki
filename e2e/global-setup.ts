import { FullConfig } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import { runBuild } from './build-runner';
import { getTestDataDirPath } from './test-env';

async function globalSetup(_config: FullConfig) {
  console.log('[E2E Setup] Preparing test environment...');

  // Build the application first
  console.log('[E2E Setup] Building application...');
  runBuild(path.join(__dirname, '..'));

  // Ensure the binary exists
  const binaryPath = path.join(__dirname, '..', 'simple_wiki-linux-amd64');
  if (!fs.existsSync(binaryPath)) {
    throw new Error(`Build failed: ${binaryPath} not found`);
  }

  console.log(`[E2E Setup] Binary confirmed at: ${binaryPath}`);

  // Playwright launches webServer BEFORE running globalSetup. Do NOT delete
  // testDataDir here — simple_wiki is already running and writing system pages,
  // Bleve index files, and observability metrics into it, so rmSync both races
  // with active writers (ENOTEMPTY) and deletes files out from under the server.
  // Fresh directory cleanup happens inside webServer.command before exec'ing
  // simple_wiki (see buildWebServerCommand in e2e/test-env.ts).
  const testDataDir = getTestDataDirPath(__dirname);
  fs.mkdirSync(testDataDir, { recursive: true });

  console.log(`[E2E Setup] Test environment ready (data dir: ${testDataDir})`);
}

export default globalSetup;