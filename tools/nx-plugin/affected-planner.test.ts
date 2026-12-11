import { beforeEach, describe, expect, it } from 'bun:test';
import path from 'node:path';
import {
  buildBalancedE2EShards,
  planAffected,
  type AffectedPlan,
  type PlannerContext,
} from './affected-planner.ts';
import {
  buildFrontendImportGraph,
  discoverGoPackages,
} from './graph-analyzer.ts';
import { E2E_SLICES } from './slices.ts';

const WORKSPACE_ROOT = path.resolve(import.meta.dir, '..', '..');

const REAL_CONTEXT: PlannerContext = {
  goPackages: discoverGoPackages(WORKSPACE_ROOT),
  feGraph: buildFrontendImportGraph(WORKSPACE_ROOT),
};

describe('planAffected', () => {
  describe('when no files changed', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected([], REAL_CONTEXT);
    });

    it('should select no Go packages', () => {
      expect(plan.goPackages).toEqual([]);
    });

    it('should select no FE tests', () => {
      expect(plan.feTestFiles).toEqual([]);
    });

    it('should select no E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });
  });

  describe('when only README.md changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['README.md'], REAL_CONTEXT);
    });

    it('should select no Go packages', () => {
      expect(plan.goPackages).toEqual([]);
    });

    it('should select no FE tests', () => {
      expect(plan.feTestFiles).toEqual([]);
    });

    it('should select no E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });

    it('should include README.md in markdownFiles', () => {
      expect(plan.markdownFiles).toEqual(['README.md']);
    });

    it('should not require Go build', () => {
      expect(plan.goBuildNeeded).toBe(false);
    });
  });

  describe('when a single feature web component (wiki-table.ts) changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['static/js/web-components/wiki-table.ts'], REAL_CONTEXT);
    });

    it('should select e2e-table and e2e-core-b only', () => {
      expect(plan.e2eSlices).toEqual(['e2e-table', 'e2e-core-b']);
    });

    it('should run only wiki-table unit tests instead of all FE tests', () => {
      expect(Array.isArray(plan.feTestFiles)).toBe(true);
      expect(plan.feTestFiles).toContain('static/js/web-components/wiki-table.test.ts');
      if (Array.isArray(plan.feTestFiles)) {
        expect(plan.feTestFiles.length).toBeLessThan(10);
      }
    });

    it('should require FE lint, typecheck, and build', () => {
      expect(plan.feLintNeeded).toBe(true);
      expect(plan.feTypecheckNeeded).toBe(true);
      expect(plan.feBuildNeeded).toBe(true);
    });

    it('should not mark Go packages affected', () => {
      expect(plan.goPackages).toEqual([]);
    });
  });

  describe('when openui-lang/library.ts changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['static/js/openui-lang/library.ts'], REAL_CONTEXT);
    });

    it('should select only the 3 page-app E2E slices', () => {
      expect(plan.e2eSlices).toEqual([
        'e2e-page-app-core',
        'e2e-page-app-components-a',
        'e2e-page-app-components-b',
      ]);
    });

    it('should include wiki-page-app-host.test.ts via transitive TS import graph', () => {
      expect(plan.feTestFiles).toContain('static/js/web-components/wiki-page-app-host.test.ts');
    });
  });

  describe('when shared-styles.ts changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['static/js/web-components/shared-styles.ts'], REAL_CONTEXT);
    });

    it('should trigger all E2E slices', () => {
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });
  });

  describe('when only a Google Keep connector file changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['internal/connectors/googlekeep/translator/translator.go'], REAL_CONTEXT);
    });

    it('should select zero E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });

    it('should select zero FE tests', () => {
      expect(plan.feTestFiles).toEqual([]);
    });

    it('should select only affected Go packages including googlekeep and bootstrap', () => {
      expect(Array.isArray(plan.goPackages)).toBe(true);
      if (Array.isArray(plan.goPackages)) {
        expect(plan.goPackages).toContain('internal/connectors/googlekeep/translator');
        expect(plan.goPackages).toContain('internal/connectors/googlekeep');
        expect(plan.goPackages).not.toContain('cmd/wiki-cli');
        expect(plan.goPackages).not.toContain('eval');
        expect(plan.goPackages).not.toContain('migrations/eager');
      }
    });
  });

  describe('when only cmd/wiki-cli changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['cmd/wiki-cli/main.go'], REAL_CONTEXT);
    });

    it('should mark wikiCliAffected true', () => {
      expect(plan.wikiCliAffected).toBe(true);
    });

    it('should select only cmd/wiki-cli Go package', () => {
      expect(plan.goPackages).toEqual(['cmd/wiki-cli']);
    });

    it('should select zero E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });

    it('should select zero FE tests', () => {
      expect(plan.feTestFiles).toEqual([]);
    });
  });

  describe('when only the browser extension changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['extensions/online-order-recorder/src/popup.ts'], REAL_CONTEXT);
    });

    it('should mark extensionAffected true', () => {
      expect(plan.extensionAffected).toBe(true);
    });

    it('should select zero Go packages', () => {
      expect(plan.goPackages).toEqual([]);
    });

    it('should select zero FE tests', () => {
      expect(plan.feTestFiles).toEqual([]);
    });

    it('should select zero E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });
  });

  describe('when a single E2E spec changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['e2e/tests/checklist.spec.ts'], REAL_CONTEXT);
    });

    it('should select only e2e-checklist', () => {
      expect(plan.e2eSlices).toEqual(['e2e-checklist']);
    });

    it('should not require Go or FE tests', () => {
      expect(plan.goPackages).toEqual([]);
      expect(plan.feTestFiles).toEqual([]);
    });
  });

  describe('when a Go test-only file changes', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['server/site_test.go'], REAL_CONTEXT);
    });

    it('should select zero E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });

    it('should include server in goPackages', () => {
      expect(plan.goPackages).toContain('server');
    });
  });

  describe('when an unrecognized Go production file changes (fail-safe)', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(['server/brand_new_feature.go'], REAL_CONTEXT);
    });

    it('should conservatively trigger all E2E slices', () => {
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });
  });

  describe('buildBalancedE2EShards', () => {
    it('should return empty array when no slices are affected', () => {
      expect(buildBalancedE2EShards([], 6)).toEqual([]);
    });

    it('should pack all 16 slices into 6 balanced shards', () => {
      const shards = buildBalancedE2EShards(
        E2E_SLICES.map((s) => s.name),
        6,
      );
      expect(shards).toHaveLength(6);
      const totalSpecs = shards.reduce((sum, s) => sum + s.specCount, 0);
      const expectedSpecs = E2E_SLICES.reduce((sum, s) => sum + s.specs.length, 0);
      expect(totalSpecs).toBe(expectedSpecs);
      const maxSpecs = Math.max(...shards.map((s) => s.specCount));
      const minSpecs = Math.min(...shards.map((s) => s.specCount));
      expect(maxSpecs - minSpecs).toBeLessThanOrEqual(3);
    });

    it('should not create empty shards when fewer slices than maxShards', () => {
      const shards = buildBalancedE2EShards(['e2e-table', 'e2e-chat'], 6);
      expect(shards).toHaveLength(2);
    });
  });
});
