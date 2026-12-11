import { FullConfig } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import { runBuild } from './build-runner';
import { getTestDataDirPath } from './test-env';

async function globalSetup(config: FullConfig) {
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
  
  // Clean up this slice's test data directory to prevent cross-contamination
  // without interfering with other parallel E2E slices.
  const testDataDir = getTestDataDirPath(__dirname);

  console.log(`[E2E Setup] Cleaning up test data directory to prevent cross-contamination...`);

  if (fs.existsSync(testDataDir)) {
    console.log(`[E2E Setup] Removing existing test data: ${testDataDir}`);
    fs.rmSync(testDataDir, { recursive: true, force: true });
  }

  console.log(`[E2E Setup] Setting up clean test data directory: ${testDataDir}`);
  fs.mkdirSync(testDataDir, { recursive: true });
  
  console.log('[E2E Setup] Test environment ready!');
}

export default globalSetup;