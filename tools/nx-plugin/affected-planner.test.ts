import { beforeEach, describe, expect, it } from 'bun:test';
import fs from 'node:fs';
import path from 'node:path';
import {
  MARKDOWNLINT_IGNORED_PREFIXES,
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

  describe('when agent skills, docs, rules, and embedded help docs change together', () => {
    let plan: AffectedPlan;

    beforeEach(() => {
      plan = planAffected(
        [
          '.agents/skills/testing-conventions/SKILL.md',
          '.claude/hookify.require-code-review-before-commit.local.md',
          '.github/copilot-instructions.md',
          '.semgrep/rules.yml',
          'AGENTS.md',
          'CLAUDE.md',
          'CONVENTIONS.md',
          'docs/TEST_FILE_CHECKLIST.md',
          'internal/syspage/embedded/help_system_pages.md',
          'static/js/eslint-rules/no-string-error-on-litelement.js',
        ],
        REAL_CONTEXT,
      );
    });

    it('should select zero E2E slices', () => {
      expect(plan.e2eSlices).toEqual([]);
    });

    it('should test only internal/syspage without running Go linters', () => {
      expect(plan.goPackages).toEqual(['internal/syspage']);
      expect(plan.goLintPackages).toEqual([]);
    });

    it('should run FE lint and ESLint rule tests without typecheck, build, or WTR tests', () => {
      expect(plan.feLintNeeded).toBe(true);
      expect(plan.feEslintRuleTests).toBe(true);
      expect(plan.feTypecheckNeeded).toBe(false);
      expect(plan.feBuildNeeded).toBe(false);
      expect(plan.feTestFiles).toEqual([]);
    });

    it('should run opengrep for .semgrep/rules.yml and eslint rule JS changes', () => {
      expect(plan.opengrepNeeded).toBe(true);
    });

    it('should lint .agents skills and docs while excluding markdownlint-ignored paths', () => {
      expect(plan.markdownFiles).toContain('.agents/skills/testing-conventions/SKILL.md');
      expect(plan.markdownFiles).toContain('AGENTS.md');
      expect(plan.markdownFiles).not.toContain('.claude/hookify.require-code-review-before-commit.local.md');
      expect(plan.markdownFiles).not.toContain('internal/syspage/embedded/help_system_pages.md');
    });
  });

  describe('when embedded syspage files change', () => {
    it('should run only internal/syspage tests and zero E2E or Go lint for help docs', () => {
      const plan = planAffected(['internal/syspage/embedded/help_system_pages.md'], REAL_CONTEXT);
      expect(plan.goPackages).toEqual(['internal/syspage']);
      expect(plan.goLintPackages).toEqual([]);
      expect(plan.e2eSlices).toEqual([]);
      expect(plan.markdownFiles).toEqual([]);
    });

    it('should run e2e-core-a and transitive Go tests without Go lint for profile_template.md', () => {
      const plan = planAffected(['internal/syspage/embedded/profile_template.md'], REAL_CONTEXT);
      expect(plan.goPackages).toContain('internal/syspage');
      expect(plan.goPackages).toContain('.');
      expect(plan.goLintPackages).toEqual([]);
      expect(plan.e2eSlices).toEqual(['e2e-core-a']);
    });

    it('should run e2e-core-a and Go lint for internal/syspage/loader.go', () => {
      const plan = planAffected(['internal/syspage/loader.go'], REAL_CONTEXT);
      expect(plan.goPackages).toContain('internal/syspage');
      expect(plan.goLintPackages).toContain('internal/syspage');
      expect(plan.e2eSlices).toEqual(['e2e-core-a']);
    });
  });

  describe('when GitHub Actions workflow files change', () => {
    describe('when .github/workflows/e2e.yml changes', () => {
      let plan: AffectedPlan;

      beforeEach(() => {
        plan = planAffected(['.github/workflows/e2e.yml'], REAL_CONTEXT);
      });

      it('should trigger all E2E slices', () => {
        expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
      });
    });

    describe('when a non-E2E workflow is modified or deleted', () => {
      let plan: AffectedPlan;

      beforeEach(() => {
        plan = planAffected(['.github/workflows/codeql.yml', '.github/workflows/removed.yml'], REAL_CONTEXT);
      });

      it('should select zero E2E slices', () => {
        expect(plan.e2eSlices).toEqual([]);
      });
    });
  });

  describe('when non-Go static assets change', () => {
    it('should not trigger Go linters for CSS edits', () => {
      const plan = planAffected(['static/css/default.css'], REAL_CONTEXT);
      expect(plan.goLintPackages).toEqual([]);
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });

    it('should scope static/templates/bare.tmpl to e2e-page-app-core only', () => {
      const plan = planAffected(['static/templates/bare.tmpl'], REAL_CONTEXT);
      expect(plan.e2eSlices).toEqual(['e2e-page-app-core']);
      expect(plan.goLintPackages).toEqual([]);
    });

    it('should trigger all E2E slices for static/templates/index.tmpl', () => {
      const plan = planAffected(['static/templates/index.tmpl'], REAL_CONTEXT);
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });
  });

  describe('when release build scripts change', () => {
    it('should require a Go build when scripts/build.sh changes', () => {
      const plan = planAffected(['scripts/build.sh'], REAL_CONTEXT);
      expect(plan.goBuildNeeded).toBe(true);
      expect(plan.wikiCliAffected).toBe(false);
    });

    it('should require Go and wiki-cli builds when cmd/wiki-cli/build-all.sh changes', () => {
      const plan = planAffected(['cmd/wiki-cli/build-all.sh'], REAL_CONTEXT);
      expect(plan.goBuildNeeded).toBe(true);
      expect(plan.wikiCliAffected).toBe(true);
    });
  });

  describe('when a new helper TS module is classified via the frontend import graph', () => {
    it('should inherit only its classified consumers E2E slices without hitting fail-safe', () => {
      const syntheticCtx: PlannerContext = {
        goPackages: [],
        feGraph: {
          reverseImports: new Map([
            [
              'static/js/utils/custom-table-formatter.ts',
              new Set(['static/js/web-components/wiki-table.ts']),
            ],
            ['static/js/web-components/wiki-table.ts', new Set(['static/js/index.ts'])],
          ]),
          allTestFiles: ['static/js/web-components/wiki-table.test.ts'],
          allSourceFiles: [
            'static/js/utils/custom-table-formatter.ts',
            'static/js/web-components/wiki-table.ts',
          ],
        },
      };
      const plan = planAffected(['static/js/utils/custom-table-formatter.ts'], syntheticCtx);
      expect(plan.e2eSlices).toEqual(['e2e-table', 'e2e-core-b']);
    });

    it('should fall back to all E2E slices when imported by an unclassified leaf component', () => {
      const syntheticCtx: PlannerContext = {
        goPackages: [],
        feGraph: {
          reverseImports: new Map([
            [
              'static/js/utils/new-helper.ts',
              new Set([
                'static/js/web-components/wiki-table.ts',
                'static/js/web-components/unmapped-widget.ts',
              ]),
            ],
            ['static/js/web-components/unmapped-widget.ts', new Set(['static/js/index.ts'])],
          ]),
          allTestFiles: [],
          allSourceFiles: [
            'static/js/utils/new-helper.ts',
            'static/js/web-components/wiki-table.ts',
            'static/js/web-components/unmapped-widget.ts',
          ],
        },
      };
      const plan = planAffected(['static/js/utils/new-helper.ts'], syntheticCtx);
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });

    it('should fall back to all E2E slices when an unmapped component is imported only by index.ts', () => {
      const syntheticCtx: PlannerContext = {
        goPackages: [],
        feGraph: {
          reverseImports: new Map([
            ['static/js/web-components/unmapped-widget.ts', new Set(['static/js/index.ts'])],
          ]),
          allTestFiles: [],
          allSourceFiles: ['static/js/web-components/unmapped-widget.ts'],
        },
      };
      const plan = planAffected(['static/js/web-components/unmapped-widget.ts'], syntheticCtx);
      expect(plan.e2eSlices).toHaveLength(E2E_SLICES.length);
    });

    it('should map wiki-pwa-install.ts to both e2e-page-app-core and e2e-core-b', () => {
      const plan = planAffected(['static/js/web-components/wiki-pwa-install.ts'], REAL_CONTEXT);
      expect(plan.e2eSlices).toEqual(['e2e-page-app-core', 'e2e-core-b']);
    });
  });

  describe('MARKDOWNLINT_IGNORED_PREFIXES parity with .markdownlintignore', () => {
    it('should cover every entry listed in .markdownlintignore', () => {
      const raw = fs.readFileSync(path.join(WORKSPACE_ROOT, '.markdownlintignore'), 'utf8');
      const entries = raw
        .split('\n')
        .map((line) => line.trim())
        .filter((line) => line.length > 0 && !line.startsWith('#'));

      for (const entry of entries) {
        const covered = MARKDOWNLINT_IGNORED_PREFIXES.some((prefix) => entry.startsWith(prefix));
        expect(covered).toBe(true);
      }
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
