import { FullConfig } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

const REMOVE_MAX_RETRIES = 5;
const REMOVE_RETRY_DELAY_MS = 100;

/**
 * Removes a directory tree, tolerating transient races.
 *
 * fs.rmSync is not atomic: a concurrent writer (dev server indexer, metrics
 * writer, in-flight request) can recreate an entry mid-walk, making the final
 * rmdir fail with ENOTEMPTY. `force` only suppresses ENOENT, so we use Node's
 * built-in retries (see issue #1553). If cleanup still fails, emit a CI
 * warning instead of failing the job: teardown cleanliness is not a test
 * result, and the next run starts from a fresh checkout.
 */
export function removeDirectoryTolerantly(
  dirPath: string,
  remove: typeof fs.rmSync = fs.rmSync,
): void {
  if (!dirPath) {
    throw new Error('removeDirectoryTolerantly: dirPath is required');
  }

  try {
    remove(dirPath, {
      recursive: true,
      force: true,
      maxRetries: REMOVE_MAX_RETRIES,
      retryDelay: REMOVE_RETRY_DELAY_MS,
    });
  } catch (err: unknown) {
    const code = (err as NodeJS.ErrnoException).code ?? 'UNKNOWN';
    console.warn(`::warning::[E2E Teardown] Failed to remove ${dirPath} (${code}): ${String(err)}`);
  }
}

async function globalTeardown(_config: FullConfig) {
  console.log('[E2E Teardown] Cleaning up test environment...');

  // Clean up all test data directories
  const testDataDir = path.join(__dirname, 'test-data');
  const rootTestDataDir = path.join(__dirname, '..', 'e2e-test-data');

  if (fs.existsSync(testDataDir)) {
    console.log(`[E2E Teardown] Removing test data directory: ${testDataDir}`);
    removeDirectoryTolerantly(testDataDir);
  }

  if (fs.existsSync(rootTestDataDir)) {
    console.log(`[E2E Teardown] Removing root test data directory: ${rootTestDataDir}`);
    removeDirectoryTolerantly(rootTestDataDir);
  }

  console.log('[E2E Teardown] Cleanup complete!');
}

export default globalTeardown;
