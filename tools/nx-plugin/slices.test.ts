import { describe, expect, it } from 'bun:test';
import fs from 'node:fs';
import path from 'node:path';
import { E2E_SLICES, getE2ESliceByName } from './slices.ts';

const WORKSPACE_ROOT = path.resolve(import.meta.dir, '..', '..');
const E2E_TESTS_DIR = path.join(WORKSPACE_ROOT, 'e2e', 'tests');

describe('E2E_SLICES completeness and uniqueness', () => {
  const actualSpecs = fs
    .readdirSync(E2E_TESTS_DIR)
    .filter((f) => f.endsWith('.spec.ts'))
    .sort();

  const assignedSpecs = E2E_SLICES.flatMap((s) => [...s.specs]);

  it('should cover every .spec.ts file under e2e/tests/', () => {
    const assignedSet = new Set(assignedSpecs);
    const missing = actualSpecs.filter((s) => !assignedSet.has(s));
    expect(missing).toEqual([]);
  });

  it('should not reference any non-existent .spec.ts file', () => {
    const actualSet = new Set(actualSpecs);
    const extra = assignedSpecs.filter((s) => !actualSet.has(s));
    expect(extra).toEqual([]);
  });

  it('should assign each .spec.ts file to exactly one slice', () => {
    const seen = new Set<string>();
    const duplicates: string[] = [];
    for (const spec of assignedSpecs) {
      if (seen.has(spec)) {
        duplicates.push(spec);
      }
      seen.add(spec);
    }
    expect(duplicates).toEqual([]);
  });

  it('should assign unique slice names', () => {
    const names = E2E_SLICES.map((s) => s.name);
    expect(new Set(names).size).toBe(names.length);
  });

  it('should assign unique HTTP ports to every slice', () => {
    const ports = E2E_SLICES.map((s) => s.port);
    expect(new Set(ports).size).toBe(ports.length);
  });

  it('should assign unique data directories to every slice', () => {
    const dirs = E2E_SLICES.map((s) => s.dataDir);
    expect(new Set(dirs).size).toBe(dirs.length);
  });

  describe('getE2ESliceByName', () => {
    it('should return the matching slice', () => {
      expect(getE2ESliceByName('e2e-table').specs).toContain('table-filter-sort.spec.ts');
    });

    it('should throw for an unknown slice name', () => {
      expect(() => getE2ESliceByName('e2e-does-not-exist')).toThrow(
        'Unknown E2E slice: e2e-does-not-exist',
      );
    });
  });
});
