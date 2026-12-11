import path from 'node:path';
import { matchesAnyGlob, normalizeRepoPath } from './glob.ts';
import {
  computeAffectedGoPackages,
  computeTransitiveFrontendDependents,
  sortAlphabetically,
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
  'scripts/ensure_revive.sh',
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
const STATIC_ASSET_PREFIXES = [
  'static/templates/',
  'static/css/',
  'static/img/',
  'static/vendor/',
];
const E2E_UNIT_TRIGGER_FILES = new Set([
  'e2e/build-runner.ts',
  'e2e/test-env.ts',
  'e2e/global-teardown.ts',
  'e2e/tests/helpers/frontmatter.ts',
  'e2e/package.json',
]);

/**
 * Prefixes ignored by `.markdownlintignore` (verified in `affected-planner.test.ts`).
 * Excluding them here prevents `markdownlint` from linting ignored prompt/embedded
 * templates or printing CLI usage when only ignored markdown files changed.
 */
export const MARKDOWNLINT_IGNORED_PREFIXES: readonly string[] = [
  'node_modules/',
  'vendor/',
  'data/',
  'internal/syspage/embedded/',
  'goals/',
  'e2e/test-data',
  '.claude/',
];

interface MutablePlanState {
  goAll: boolean;
  goLintAll: boolean;
  directlyChangedGoDirs: Set<string>;
  directlyChangedGoLintDirs: Set<string>;
  goTestOnlyDirs: Set<string>;
  goBuildNeeded: boolean;
  feTestAll: boolean;
  directlyChangedFeFiles: string[];
  feEslintRuleTests: boolean;
  feLintNeeded: boolean;
  feTypecheckNeeded: boolean;
  feBuildNeeded: boolean;
  extensionAffected: boolean;
  wikiCliAffected: boolean;
  e2eAll: boolean;
  e2eSliceSet: Set<string>;
  unclassifiedFeFiles: string[];
  e2eUnitTestsNeeded: boolean;
  opengrepNeeded: boolean;
  markdownFiles: string[];
  reasons: Record<string, Set<string>>;
}

function createEmptyState(): MutablePlanState {
  return {
    goAll: false,
    goLintAll: false,
    directlyChangedGoDirs: new Set<string>(),
    directlyChangedGoLintDirs: new Set<string>(),
    goTestOnlyDirs: new Set<string>(),
    goBuildNeeded: false,
    feTestAll: false,
    directlyChangedFeFiles: [],
    feEslintRuleTests: false,
    feLintNeeded: false,
    feTypecheckNeeded: false,
    feBuildNeeded: false,
    extensionAffected: false,
    wikiCliAffected: false,
    e2eAll: false,
    e2eSliceSet: new Set<string>(),
    unclassifiedFeFiles: [],
    e2eUnitTestsNeeded: false,
    opengrepNeeded: false,
    markdownFiles: [],
    reasons: {},
  };
}

function emptyPlan(): AffectedPlan {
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

function addReason(reasons: Record<string, Set<string>>, key: string, reason: string): void {
  let set = reasons[key];
  if (!set) {
    set = new Set<string>();
    reasons[key] = set;
  }
  set.add(reason);
}

function isEmbeddedHelpDoc(relFile: string): boolean {
  return (
    relFile === 'internal/syspage/embedded/help.md' ||
    (relFile.startsWith('internal/syspage/embedded/help_') && relFile.endsWith('.md'))
  );
}

function isLintableMarkdownFile(relFile: string): boolean {
  if (!relFile.endsWith('.md')) {
    return false;
  }
  return !MARKDOWNLINT_IGNORED_PREFIXES.some((prefix) => relFile.startsWith(prefix));
}

function resolveGoSourcePackageForFile(
  relFile: string,
  goPkgByDir: ReadonlyMap<string, GoPackageInfo>,
): string | undefined {
  if (!relFile.endsWith('.go')) {
    return undefined;
  }
  const dir = path.posix.dirname(relFile);
  return goPkgByDir.has(dir) ? dir : undefined;
}

function isOpengrepTrigger(file: string): boolean {
  if (file.startsWith('.semgrep/') || file === 'scripts/run_opengrep_lint.sh' || file.endsWith('.go')) {
    return true;
  }
  const isJsOrTs = file.endsWith('.ts') || file.endsWith('.js');
  return isJsOrTs && (file.startsWith('static/js/') || file.startsWith('extensions/'));
}

function isEmbeddedStaticAsset(file: string): boolean {
  return (
    file === 'static/manifest.json' ||
    file === 'static/embed.go' ||
    STATIC_ASSET_PREFIXES.some((prefix) => file.startsWith(prefix))
  );
}

function classifyEmbeddedSyspage(file: string, state: MutablePlanState): void {
  if (!file.startsWith('internal/syspage/embedded/')) {
    return;
  }
  state.goBuildNeeded = true;
  addReason(state.reasons, 'go', file);
  if (isEmbeddedHelpDoc(file)) {
    state.goTestOnlyDirs.add('internal/syspage');
    return;
  }
  state.directlyChangedGoDirs.add('internal/syspage');
}

function classifyGoAndStatic(
  file: string,
  goPkgByDir: ReadonlyMap<string, GoPackageInfo>,
  state: MutablePlanState,
): void {
  if (matchesAnyGlob(file, GO_GLOBAL_PATTERNS)) {
    state.goAll = true;
    state.goLintAll = true;
    state.goBuildNeeded = true;
    addReason(state.reasons, 'go', `global: ${file}`);
  }
  if (matchesAnyGlob(file, GO_LINT_GLOBAL_PATTERNS)) {
    state.goLintAll = true;
    addReason(state.reasons, 'go-lint', `config: ${file}`);
  }

  classifyEmbeddedSyspage(file, state);

  const goDir = resolveGoSourcePackageForFile(file, goPkgByDir);
  if (goDir !== undefined) {
    state.directlyChangedGoDirs.add(goDir);
    state.directlyChangedGoLintDirs.add(goDir);
    addReason(state.reasons, 'go', file);
    const isProdGo = !file.endsWith('_test.go');
    const isNonAppCmd = file.startsWith('eval/') || (file.startsWith('cmd/') && !file.startsWith('cmd/wiki-cli/'));
    if (isProdGo && !isNonAppCmd) {
      state.goBuildNeeded = true;
    }
  }

  if (isEmbeddedStaticAsset(file)) {
    state.goBuildNeeded = true;
    state.directlyChangedGoDirs.add('static');
    addReason(state.reasons, 'go-build', file);
  }

  if (file === 'scripts/build.sh') {
    state.goBuildNeeded = true;
    addReason(state.reasons, 'go-build', file);
  }

  if (file === 'cmd/wiki-cli/build-all.sh') {
    state.goBuildNeeded = true;
    state.wikiCliAffected = true;
    addReason(state.reasons, 'go-build', file);
  }
}

function isFrontendSourceFile(file: string): boolean {
  return (
    file.startsWith('static/js/') &&
    file.endsWith('.ts') &&
    !file.startsWith('static/js/eslint-rules/') &&
    !file.startsWith('static/js/.storybook/') &&
    !file.startsWith('static/js/dist/')
  );
}

function classifyFrontendAndExtension(file: string, state: MutablePlanState): void {
  if (matchesAnyGlob(file, FE_GLOBAL_PATTERNS)) {
    state.feTestAll = true;
    state.feLintNeeded = true;
    state.feTypecheckNeeded = true;
    state.feBuildNeeded = true;
    state.goBuildNeeded = true;
    addReason(state.reasons, 'fe', `global: ${file}`);
  }
  if (matchesAnyGlob(file, FE_LINT_GLOBAL_PATTERNS)) {
    state.feLintNeeded = true;
    addReason(state.reasons, 'fe-lint', `config: ${file}`);
  }
  if (file.startsWith('static/js/eslint-rules/')) {
    state.feEslintRuleTests = true;
    state.feLintNeeded = true;
    addReason(state.reasons, 'fe-eslint-rules', file);
  }
  if (isFrontendSourceFile(file)) {
    state.directlyChangedFeFiles.push(file);
    state.feLintNeeded = true;
    state.feTypecheckNeeded = true;
    if (!file.endsWith('.test.ts') && !file.endsWith('.stories.ts')) {
      state.feBuildNeeded = true;
      state.goBuildNeeded = true;
    }
    addReason(state.reasons, 'fe', file);
  }

  if (
    file.startsWith('extensions/online-order-recorder/') ||
    file.startsWith('static/js/gen/') ||
    file === 'bun.lock'
  ) {
    state.extensionAffected = true;
    if (!file.endsWith('.test.ts')) {
      state.goBuildNeeded = true;
    }
    addReason(state.reasons, 'extension', file);
  }
}

function classifyE2EFile(file: string, state: MutablePlanState): void {
  if (file.startsWith('e2e/') && (file.endsWith('.test.ts') || E2E_UNIT_TRIGGER_FILES.has(file))) {
    state.e2eUnitTestsNeeded = true;
    addReason(state.reasons, 'e2e-unit', file);
  }

  if (matchesAnyGlob(file, GLOBAL_E2E_PATTERNS)) {
    state.e2eAll = true;
    addReason(state.reasons, 'e2e', `global: ${file}`);
    return;
  }

  if (matchesAnyGlob(file, NON_E2E_PATTERNS)) {
    return;
  }

  if (file.startsWith('e2e/tests/') && file.endsWith('.spec.ts')) {
    const specName = path.posix.basename(file);
    const owner = E2E_SLICES.find((s) => s.specs.includes(specName));
    const sliceName = owner?.name ?? 'e2e-core-a';
    state.e2eSliceSet.add(sliceName);
    addReason(state.reasons, sliceName, owner ? file : `unmapped spec: ${file}`);
    return;
  }

  let matchedAnySlice = false;
  for (const slice of E2E_SLICES) {
    if (
      matchesAnyGlob(file, slice.frontendPatterns) ||
      matchesAnyGlob(file, slice.goPatterns) ||
      matchesAnyGlob(file, slice.e2eHelperPatterns)
    ) {
      state.e2eSliceSet.add(slice.name);
      addReason(state.reasons, slice.name, file);
      matchedAnySlice = true;
    }
  }

  if (!matchedAnySlice) {
    if (isFrontendSourceFile(file) && !file.endsWith('.test.ts') && !file.endsWith('.stories.ts')) {
      state.unclassifiedFeFiles.push(file);
      return;
    }
    state.e2eAll = true;
    addReason(state.reasons, 'e2e', `fail-safe (unclassified): ${file}`);
  }
}

function isRuntimeFrontendImporter(file: string): boolean {
  return (
    file !== 'static/js/index.ts' &&
    !file.endsWith('.test.ts') &&
    !file.endsWith('.stories.ts')
  );
}

function isFrontendFileClassifiedForE2E(file: string): boolean {
  if (matchesAnyGlob(file, GLOBAL_E2E_PATTERNS)) {
    return true;
  }
  return E2E_SLICES.some((slice) => matchesAnyGlob(file, slice.frontendPatterns));
}

function hasOnlyClassifiedLeafConsumers(
  file: string,
  feGraph: FrontendImportGraph,
): boolean {
  const transitive = computeTransitiveFrontendDependents(feGraph, [file]);
  const importers = [...transitive].filter(
    (candidate) => candidate !== file && isRuntimeFrontendImporter(candidate),
  );
  if (importers.length === 0) {
    return false;
  }
  const leafConsumers = importers.filter((candidate) => {
    const directImporters = feGraph.reverseImports.get(candidate);
    if (!directImporters) {
      return true;
    }
    return ![...directImporters].some(isRuntimeFrontendImporter);
  });
  return (
    leafConsumers.length > 0 &&
    leafConsumers.every((leaf) => isFrontendFileClassifiedForE2E(leaf))
  );
}

function resolveUnclassifiedFrontendE2E(
  ctx: PlannerContext,
  state: MutablePlanState,
): void {
  for (const file of state.unclassifiedFeFiles) {
    if (!hasOnlyClassifiedLeafConsumers(file, ctx.feGraph)) {
      state.e2eAll = true;
      addReason(state.reasons, 'e2e', `fail-safe (unclassified): ${file}`);
    }
  }
}

function expandFrontendDependents(
  ctx: PlannerContext,
  state: MutablePlanState,
): readonly string[] | 'all' {
  if (state.feTestAll) {
    return 'all';
  }
  if (state.directlyChangedFeFiles.length === 0) {
    return [];
  }

  const transitiveFe = computeTransitiveFrontendDependents(ctx.feGraph, state.directlyChangedFeFiles);
  const affectedTests = new Set<string>();
  const allTestSet = new Set(ctx.feGraph.allTestFiles);

  for (const f of transitiveFe) {
    if (f.endsWith('.test.ts')) {
      affectedTests.add(f);
      continue;
    }
    const siblingTest = f.replace(/\.ts$/, '.test.ts');
    if (allTestSet.has(siblingTest)) {
      affectedTests.add(siblingTest);
    }
    propagateTransitiveFeToE2E(f, state);
  }
  return sortAlphabetically(affectedTests);
}

function propagateTransitiveFeToE2E(file: string, state: MutablePlanState): void {
  if (file.endsWith('.stories.ts') || file === 'static/js/index.ts') {
    return;
  }
  if (matchesAnyGlob(file, GLOBAL_E2E_PATTERNS)) {
    state.e2eAll = true;
    addReason(state.reasons, 'e2e', `transitive fe global: ${file}`);
    return;
  }
  for (const slice of E2E_SLICES) {
    if (matchesAnyGlob(file, slice.frontendPatterns)) {
      state.e2eSliceSet.add(slice.name);
      addReason(state.reasons, slice.name, `transitive fe: ${file}`);
    }
  }
}

function expandGoPackages(
  ctx: PlannerContext,
  state: MutablePlanState,
): {
  goPackages: readonly string[] | 'all';
  goLintPackages: readonly string[] | 'all';
  wikiCliAffected: boolean;
} {
  if (state.goAll) {
    return { goPackages: 'all', goLintPackages: 'all', wikiCliAffected: true };
  }

  const affectedGoTests =
    state.directlyChangedGoDirs.size > 0
      ? computeAffectedGoPackages(ctx.goPackages, state.directlyChangedGoDirs)
      : new Set<string>();
  for (const dir of state.goTestOnlyDirs) {
    affectedGoTests.add(dir);
  }

  let goLintPackages: readonly string[] | 'all';
  if (state.goLintAll) {
    goLintPackages = 'all';
  } else if (state.directlyChangedGoLintDirs.size === 0) {
    goLintPackages = [];
  } else {
    goLintPackages = sortAlphabetically(
      computeAffectedGoPackages(ctx.goPackages, state.directlyChangedGoLintDirs),
    );
  }

  return {
    goPackages: sortAlphabetically(affectedGoTests),
    goLintPackages,
    wikiCliAffected: state.wikiCliAffected || affectedGoTests.has('cmd/wiki-cli'),
  };
}

/**
 * Computes a complete, conservative AffectedPlan from a list of changed
 * repository-relative file paths.
 */
export function planAffected(
  rawChangedFiles: readonly string[],
  ctx: PlannerContext,
): AffectedPlan {
  const changedFiles = sortAlphabetically(
    new Set(rawChangedFiles.map(normalizeRepoPath).filter(Boolean)),
  );
  if (changedFiles.length === 0) {
    return emptyPlan();
  }

  const state = createEmptyState();
  const goPkgByDir = new Map(ctx.goPackages.map((p) => [p.relDir, p]));

  for (const file of changedFiles) {
    if (isLintableMarkdownFile(file)) {
      state.markdownFiles.push(file);
    }
    if (isOpengrepTrigger(file)) {
      state.opengrepNeeded = true;
      addReason(state.reasons, 'opengrep', file);
    }
    classifyGoAndStatic(file, goPkgByDir, state);
    classifyFrontendAndExtension(file, state);
    classifyE2EFile(file, state);
  }

  const feTestFiles = expandFrontendDependents(ctx, state);
  resolveUnclassifiedFrontendE2E(ctx, state);
  const { goPackages, goLintPackages, wikiCliAffected } = expandGoPackages(ctx, state);

  const goAffected =
    goPackages === 'all' ||
    goPackages.length > 0 ||
    goLintPackages === 'all' ||
    goLintPackages.length > 0;

  const finalE2ESlices = state.e2eAll
    ? E2E_SLICES.map((s) => s.name)
    : E2E_SLICES.map((s) => s.name).filter((name) => state.e2eSliceSet.has(name));

  const serializedReasons: Record<string, readonly string[]> = {};
  for (const [key, set] of Object.entries(state.reasons)) {
    serializedReasons[key] = sortAlphabetically(set);
  }

  return {
    changedFiles,
    goPackages,
    goLintPackages,
    goBuildNeeded: state.goBuildNeeded,
    goAffected,
    feTestFiles,
    feEslintRuleTests: state.feEslintRuleTests,
    feLintNeeded: state.feLintNeeded,
    feTypecheckNeeded: state.feTypecheckNeeded,
    feBuildNeeded: state.feBuildNeeded,
    extensionAffected: state.extensionAffected,
    wikiCliAffected,
    e2eSlices: finalE2ESlices,
    e2eUnitTestsNeeded: state.e2eUnitTestsNeeded,
    opengrepNeeded: state.opengrepNeeded,
    markdownFiles: state.markdownFiles,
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
    .toSorted((a, b) => b.specs.length - a.specs.length || a.name.localeCompare(b.name));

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
    .map((b, idx) => {
      const sortedSlices = sortAlphabetically(b.slices);
      return {
        name:
          sortedSlices.length === 1
            ? (sortedSlices[0] ?? `shard-${idx + 1}`)
            : `shard-${idx + 1} (${sortedSlices.join(', ')})`,
        slices: sortedSlices,
        specCount: b.specCount,
      };
    });
}
