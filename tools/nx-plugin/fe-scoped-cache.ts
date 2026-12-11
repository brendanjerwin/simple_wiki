import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { sortAlphabetically } from './graph-analyzer.ts';

const GLOBAL_FE_INPUTS = [
  'bun.lock',
  'static/js/package.json',
  'static/js/tsconfig.json',
  'static/js/web-test-runner.config.mjs',
  'static/js/setup.js',
];

const SKIP_DIRS = new Set([
  'node_modules',
  'dist',
  'coverage',
  '.storybook',
  'storybook-static',
  'eslint-rules',
]);

function collectTsInputs(dir: string, workspaceRoot: string, out: string[]): void {
  if (!fs.existsSync(dir)) {
    return;
  }
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (!SKIP_DIRS.has(entry.name)) {
        collectTsInputs(full, workspaceRoot, out);
      }
    } else if (entry.isFile() && (entry.name.endsWith('.ts') || entry.name.endsWith('.js'))) {
      out.push(path.relative(workspaceRoot, full));
    }
  }
}

/**
 * Computes a deterministic SHA-256 content hash for a scoped frontend WTR run
 * covering the requested test files, workspace lockfile, WTR config, and all
 * TS/JS inputs under `static/js/`.
 */
export function computeScopedFeCacheKey(
  workspaceRoot: string,
  testFiles: readonly string[],
): string {
  const hash = crypto.createHash('sha256');
  hash.update('fe-scoped-v1\n');
  for (const tf of sortAlphabetically(testFiles)) {
    hash.update(`test:${tf}\n`);
  }

  const inputFiles = new Set<string>(GLOBAL_FE_INPUTS);
  const collected: string[] = [];
  collectTsInputs(path.join(workspaceRoot, 'static', 'js'), workspaceRoot, collected);
  for (const rel of collected) {
    inputFiles.add(rel);
  }

  for (const rel of sortAlphabetically(inputFiles)) {
    const abs = path.join(workspaceRoot, rel);
    if (!fs.existsSync(abs)) {
      continue;
    }
    hash.update(`file:${rel}\n`);
    hash.update(fs.readFileSync(abs));
    hash.update('\n');
  }

  return hash.digest('hex');
}

export function getScopedFeCacheMarkerPath(workspaceRoot: string, cacheKey: string): string {
  return path.join(workspaceRoot, '.nx', 'cache', 'fe-scoped', `${cacheKey}.ok`);
}

export function hasScopedFeCacheHit(workspaceRoot: string, cacheKey: string): boolean {
  if (process.env['NX_SKIP_NX_CACHE'] === 'true' || process.env['SW_NO_NX_CACHE'] === '1') {
    return false;
  }
  return fs.existsSync(getScopedFeCacheMarkerPath(workspaceRoot, cacheKey));
}

export function recordScopedFeCacheHit(workspaceRoot: string, cacheKey: string): void {
  const marker = getScopedFeCacheMarkerPath(workspaceRoot, cacheKey);
  fs.mkdirSync(path.dirname(marker), { recursive: true });
  fs.writeFileSync(marker, `${new Date().toISOString()}\n`, 'utf8');
}
