import path from 'node:path';
import { matchesAnyGlob, normalizeRepoPath } from './glob.ts';
import {
  computeAffectedGoPackages,
  computeTransitiveFrontendDependents,
  type FrontendImportGraph,
  type GoPackageInfo,
} from './graph-analyzer.ts';
import {
  E2E_SLICES,
  GLOBAL_E2E_PATTERNS,
  NON_E2E_PATTERNS,
} from './slices.ts';

export interface AffectedPlan {
  readonly changedFiles: readonly string[];
  readonly goPackages: readonly string[] | 'all';
  readonly goLintPackages: readonly string[] | 'all';
  readonly goBuildNeeded: boolean;
  readonly goAffected: boolean;
  readonly feTestFiles: readonly string[] | 'all';
  readonly feEslintRuleTests: boolean;
  readonly feLintNeeded: boolean;
  readonly feTypecheckNeeded: boolean;
  readonly feBuildNeeded: boolean;
  readonly extensionAffected: boolean;
  readonly wikiCliAffected: boolean;
  readonly e2eSlices: readonly string[];
  readonly e2eUnitTestsNeeded: boolean;
  readonly opengrepNeeded: boolean;
  readonly markdownFiles: readonly string[];
  readonly reasons: Readonly<Record<string, readonly string[]>>;
}

export interface PlannerContext {
  readonly goPackages: readonly GoPackageInfo[];
  readonly feGraph: FrontendImportGraph;
}

export interface E2EShard {
  readonly name: string;
  readonly slices: readonly string[];
  readonly specCount: number;
}

const GO_GLOBAL_PATTERNS = ['go.mod', 'go.sum', 'gen/go/**', 'api/proto/**'];
const GO_LINT_GLOBAL_PATTERNS = [
  'go.mod',
  'go.sum',
  'revive.toml',
  '.golangci.yml',
  'scripts/run_go_lint.sh',
  'scripts/ensure_staticcheck.sh',
  'scripts/ensure_golangci_lint.sh',
];
const FE_GLOBAL_PATTERNS = [
  'static/js/package.json',
  'static/js/tsconfig.json',
  'static/js/web-test-runner.config.mjs',
  'static/js/setup.js',
  'static/js/global.d.ts',
  'static/js/gen/**',
  'bun.lock',
];
const FE_LINT_GLOBAL_PATTERNS = [
  'static/js/.eslintrc.js',
  'static/js/eslint-rules/**',
  'static/js/tsconfig.json',
  'static/js/package.json',
  'bun.lock',
];

function addReason(reasons: Record<string, Set<string>>, key: string, reason: string): void {
  let set = reasons[key];
  if (!set) {
    set = new Set<string>();
    reasons[key] = set;
  }
  set.add(reason);
}

function resolveGoPackageForFile(
  relFile: string,
  goPkgByDir: ReadonlyMap<string, GoPackageInfo>,
): string | undefined {
  if (!relFile.endsWith('.go') && !relFile.startsWith('internal/syspage/embedded/')) {
    return undefined;
  }
  if (relFile.startsWith('internal/syspage/embedded/')) {
    return 'internal/syspage';
  }
  const dir = path.posix.dirname(relFile);
  if (goPkgByDir.has(dir)) {
    return dir;
  }
  return undefined;
}

/**
 * Computes a complete, conservative AffectedPlan from a list of changed
 * repository-relative file paths.
 */
export function planAffected(
  rawChangedFiles: readonly string[],
  ctx: PlannerContext,
): AffectedPlan {
  const changedFiles = [...new Set(rawChangedFiles.map(normalizeRepoPath).filter(Boolean))].sort();
  const reasons: Record<string, Set<string>> = {};

  if (changedFiles.length === 0) {
    return {
      changedFiles: [],
      goPackages: [],
      goLintPackages: [],
      goBuildNeeded: false,
      goAffected: false,
      feTestFiles: [],
      feEslintRuleTests: false,
      feLintNeeded: false,
      feTypecheckNeeded: false,
      feBuildNeeded: false,
      extensionAffected: false,
      wikiCliAffected: false,
      e2eSlices: [],
      e2eUnitTestsNeeded: false,
      opengrepNeeded: false,
      markdownFiles: [],
      reasons: {},
    };
  }

  const goPkgByDir = new Map(ctx.goPackages.map((p) => [p.relDir, p]));

  let goAll = false;
  let goLintAll = false;
  const directlyChangedGoDirs = new Set<string>();
  let goBuildNeeded = false;

  let feTestAll = false;
  const directlyChangedFeFiles: string[] = [];
  let feEslintRuleTests = false;
  let feLintNeeded = false;
  let feTypecheckNeeded = false;
  let feBuildNeeded = false;

  let extensionAffected = false;
  let e2eAll = false;
  const e2eSliceSet = new Set<string>();
  let e2eUnitTestsNeeded = false;
  let opengrepNeeded = false;
  const markdownFiles: string[] = [];

  for (const file of changedFiles) {
    // Markdown tracking (skip e2e/test-data and vendor)
    if (file.endsWith('.md') && !file.startsWith('vendor/') && !file.startsWith('e2e/test-data')) {
      markdownFiles.push(file);
    }

    // Opengrep tracking
    if (
      file.startsWith('.semgrep/') ||
      file === 'scripts/run_opengrep_lint.sh' ||
      file.endsWith('.go') ||
      (file.startsWith('static/js/') && (file.endsWith('.ts') || file.endsWith('.js'))) ||
      (file.startsWith('extensions/') && (file.endsWith('.ts') || file.endsWith('.js')))
    ) {
      opengrepNeeded = true;
      addReason(reasons, 'opengrep', file);
    }

    // Go global & package tracking
    if (matchesAnyGlob(file, GO_GLOBAL_PATTERNS)) {
      goAll = true;
      goLintAll = true;
      goBuildNeeded = true;
      addReason(reasons, 'go', `global: ${file}`);
    }
    if (matchesAnyGlob(file, GO_LINT_GLOBAL_PATTERNS)) {
      goLintAll = true;
      addReason(reasons, 'go-lint', `config: ${file}`);
    }

    const goDir = resolveGoPackageForFile(file, goPkgByDir);
    if (goDir !== undefined) {
      directlyChangedGoDirs.add(goDir);
      addReason(reasons, 'go', file);
      if (!file.endsWith('_test.go') && !file.startsWith('eval/') && !file.startsWith('cmd/')) {
        goBuildNeeded = true;
      }
      if (file.startsWith('cmd/wiki-cli/') && !file.endsWith('_test.go')) {
        goBuildNeeded = true;
      }
    }

    // Embedded static assets trigger Go build
    if (
      file.startsWith('static/templates/') ||
      file.startsWith('static/css/') ||
      file.startsWith('static/img/') ||
      file.startsWith('static/vendor/') ||
      file === 'static/manifest.json' ||
      file === 'static/embed.go'
    ) {
      goBuildNeeded = true;
      directlyChangedGoDirs.add('static');
      addReason(reasons, 'go-build', file);
    }

    // Frontend tracking
    if (matchesAnyGlob(file, FE_GLOBAL_PATTERNS)) {
      feTestAll = true;
      feLintNeeded = true;
      feTypecheckNeeded = true;
      feBuildNeeded = true;
      goBuildNeeded = true;
      addReason(reasons, 'fe', `global: ${file}`);
    }
    if (matchesAnyGlob(file, FE_LINT_GLOBAL_PATTERNS)) {
      feLintNeeded = true;
      addReason(reasons, 'fe-lint', `config: ${file}`);
    }
    if (file.startsWith('static/js/eslint-rules/')) {
      feEslintRuleTests = true;
      feLintNeeded = true;
      addReason(reasons, 'fe-eslint-rules', file);
    }
    if (
      file.startsWith('static/js/') &&
      !file.startsWith('static/js/eslint-rules/') &&
      !file.startsWith('static/js/.storybook/') &&
      !file.startsWith('static/js/dist/') &&
      file.endsWith('.ts')
    ) {
      directlyChangedFeFiles.push(file);
      feLintNeeded = true;
      feTypecheckNeeded = true;
      if (!file.endsWith('.test.ts') && !file.endsWith('.stories.ts')) {
        feBuildNeeded = true;
        goBuildNeeded = true;
      }
      addReason(reasons, 'fe', file);
    }

    // Extension tracking
    if (
      file.startsWith('extensions/online-order-recorder/') ||
      file.startsWith('static/js/gen/') ||
      file === 'bun.lock'
    ) {
      extensionAffected = true;
      if (!file.endsWith('.test.ts')) {
        goBuildNeeded = true;
      }
      addReason(reasons, 'extension', file);
    }

    // E2E unit tests tracking
    if (
      file.startsWith('e2e/') &&
      (file.endsWith('.test.ts') ||
        file === 'e2e/build-runner.ts' ||
        file === 'e2e/test-env.ts' ||
        file === 'e2e/global-teardown.ts' ||
        file === 'e2e/tests/helpers/frontmatter.ts' ||
        file === 'e2e/package.json')
    ) {
      e2eUnitTestsNeeded = true;
      addReason(reasons, 'e2e-unit', file);
    }

    // E2E slice tracking
    if (matchesAnyGlob(file, GLOBAL_E2E_PATTERNS)) {
      e2eAll = true;
      addReason(reasons, 'e2e', `global: ${file}`);
      continue;
    }

    if (matchesAnyGlob(file, NON_E2E_PATTERNS)) {
      continue;
    }

    // Direct E2E spec edit -> ONLY that slice
    if (file.startsWith('e2e/tests/') && file.endsWith('.spec.ts')) {
      const specName = path.posix.basename(file);
      const owner = E2E_SLICES.find((s) => s.specs.includes(specName));
      if (owner) {
        e2eSliceSet.add(owner.name);
        addReason(reasons, owner.name, file);
      } else {
        // Unknown spec -> fail-safe run core-a
        e2eSliceSet.add('e2e-core-a');
        addReason(reasons, 'e2e-core-a', `unmapped spec: ${file}`);
      }
      continue;
    }

    // Check explicit slice patterns (Go, frontend, e2e helpers)
    let matchedAnySlice = false;
    for (const slice of E2E_SLICES) {
      if (
        matchesAnyGlob(file, slice.frontendPatterns) ||
        matchesAnyGlob(file, slice.goPatterns) ||
        matchesAnyGlob(file, slice.e2eHelperPatterns)
      ) {
        e2eSliceSet.add(slice.name);
        addReason(reasons, slice.name, file);
        matchedAnySlice = true;
      }
    }

    // Fail-safe: any unrecognized non-test runtime file triggers ALL E2E suites
    if (!matchedAnySlice) {
      e2eAll = true;
      addReason(reasons, 'e2e', `fail-safe (unclassified): ${file}`);
    }
  }

  // Transitive frontend import graph expansion:
  // If `static/js/web-components/foo.ts` changed, find every TS file that
  // transitively imports it -> include their `.test.ts` files AND check if any
  // importing file belongs to additional E2E slices or GLOBAL_E2E_PATTERNS!
  let feTestFiles: readonly string[] | 'all';
  if (feTestAll) {
    feTestFiles = 'all';
  } else if (directlyChangedFeFiles.length === 0) {
    feTestFiles = [];
  } else {
    const transitiveFe = computeTransitiveFrontendDependents(ctx.feGraph, directlyChangedFeFiles);
    const affectedTests = new Set<string>();
    const allTestSet = new Set(ctx.feGraph.allTestFiles);

    for (const f of transitiveFe) {
      if (f.endsWith('.test.ts')) {
        affectedTests.add(f);
        continue;
      }
      // Sibling test file convention (`foo.ts` -> `foo.test.ts`, plus `foo-*.test.ts` if imported)
      const siblingTest = f.replace(/\.ts$/, '.test.ts');
      if (allTestSet.has(siblingTest)) {
        affectedTests.add(siblingTest);
      }
      // Transitive importers may belong to another E2E slice (except index.ts which imports all)
      if (!f.endsWith('.stories.ts') && f !== 'static/js/index.ts') {
        if (matchesAnyGlob(f, GLOBAL_E2E_PATTERNS)) {
          e2eAll = true;
          addReason(reasons, 'e2e', `transitive fe global: ${f}`);
        } else {
          for (const slice of E2E_SLICES) {
            if (matchesAnyGlob(f, slice.frontendPatterns)) {
              e2eSliceSet.add(slice.name);
              addReason(reasons, slice.name, `transitive fe: ${f}`);
            }
          }
        }
      }
    }
    feTestFiles = [...affectedTests].sort();
  }

  // Transitive Go package graph expansion
  let goPackages: readonly string[] | 'all';
  let goLintPackages: readonly string[] | 'all';
  let wikiCliAffected = false;

  if (goAll) {
    goPackages = 'all';
    goLintPackages = 'all';
    wikiCliAffected = true;
  } else if (directlyChangedGoDirs.size === 0) {
    goPackages = [];
    goLintPackages = goLintAll ? 'all' : [];
  } else {
    const affectedGo = computeAffectedGoPackages(ctx.goPackages, directlyChangedGoDirs);
    goPackages = [...affectedGo].sort();
    goLintPackages = goLintAll ? 'all' : [...affectedGo].sort();
    wikiCliAffected = affectedGo.has('cmd/wiki-cli');
  }

  const goAffected =
    goPackages === 'all' ||
    goPackages.length > 0 ||
    goLintPackages === 'all' ||
    goLintPackages.length > 0;

  const finalE2ESlices = e2eAll
    ? E2E_SLICES.map((s) => s.name)
    : E2E_SLICES.map((s) => s.name).filter((name) => e2eSliceSet.has(name));

  const serializedReasons: Record<string, readonly string[]> = {};
  for (const [key, set] of Object.entries(reasons)) {
    serializedReasons[key] = [...set].sort();
  }

  return {
    changedFiles,
    goPackages,
    goLintPackages,
    goBuildNeeded,
    goAffected,
    feTestFiles,
    feEslintRuleTests,
    feLintNeeded,
    feTypecheckNeeded,
    feBuildNeeded,
    extensionAffected,
    wikiCliAffected,
    e2eSlices: finalE2ESlices,
    e2eUnitTestsNeeded,
    opengrepNeeded,
    markdownFiles,
    reasons: serializedReasons,
  };
}

/**
 * Bin-packs affected E2E slices into up to `maxShards` balanced CI shards by
 * spec count so every GitHub Actions runner finishes around the same time.
 */
export function buildBalancedE2EShards(
  sliceNames: readonly string[],
  maxShards: number,
): E2EShard[] {
  if (sliceNames.length === 0) {
    return [];
  }
  if (maxShards < 1) {
    throw new Error(`maxShards must be >= 1, got ${maxShards}`);
  }

  const sliceByName = new Map(E2E_SLICES.map((s) => [s.name, s]));
  const items = sliceNames
    .map((name) => {
      const slice = sliceByName.get(name);
      if (!slice) {
        throw new Error(`Unknown E2E slice: ${name}`);
      }
      return slice;
    })
    .sort((a, b) => b.specs.length - a.specs.length || a.name.localeCompare(b.name));

  const shardCount = Math.min(maxShards, items.length);
  const buckets: { slices: string[]; specCount: number }[] = Array.from(
    { length: shardCount },
    () => ({ slices: [], specCount: 0 }),
  );

  for (const item of items) {
    buckets.sort((a, b) => a.specCount - b.specCount);
    const lightest = buckets[0];
    if (!lightest) {
      throw new Error('Unexpected empty shard buckets');
    }
    lightest.slices.push(item.name);
    lightest.specCount += item.specs.length;
  }

  return buckets
    .filter((b) => b.slices.length > 0)
    .map((b, idx) => ({
      name:
        b.slices.length === 1
          ? (b.slices[0] ?? `shard-${idx + 1}`)
          : `shard-${idx + 1} (${b.slices.join(', ')})`,
      slices: b.slices.sort(),
      specCount: b.specCount,
    }));
}
