import { describe, expect, it } from 'bun:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  buildAffectedCommands,
  buildAffectedExecutionPlan,
  buildAllPlan,
  defaultCpuParallel,
  defaultE2EParallel,
  formatHumanPlan,
  formatPlanOutput,
  parseArgs,
  rebalanceNxParallelism,
  runConcurrent,
  runSequential,
  runSlicesInParallel,
} from './cli.ts';
import {
  computeScopedFeCacheKey,
  getScopedFeCacheMarkerPath,
  hasScopedFeCacheHit,
  recordScopedFeCacheHit,
} from './fe-scoped-cache.ts';
import { globToRegExp, matchesAnyGlob, matchesGlob, normalizeRepoPath } from './glob.ts';
import {
  buildFrontendImportGraph,
  computeAffectedGoPackages,
  computeTransitiveFrontendDependents,
  discoverGoPackages,
  extractRelativeImportSpecifiers,
  goRelDirToProjectName,
  parseGoListJson,
  resolveExecutable,
  sortAlphabetically,
  type GoPackageInfo,
} from './graph-analyzer.ts';
import {
  buildAllProjects,
  buildDependencyList,
  buildE2ETargets,
  buildGoProjectConfig,
  createDependencies,
  createNodesV2,
} from './index.ts';
import { planAffected } from './affected-planner.ts';

const WORKSPACE_ROOT = path.resolve(import.meta.dir, '../..');

describe('glob utilities', () => {
  it('should normalize windows separators and leading dot-slash', () => {
    expect(normalizeRepoPath('./static\\js\\index.ts')).toBe('static/js/index.ts');
  });

  it('should match single-segment wildcards, double-star, question marks, and regex chars', () => {
    expect(matchesGlob('static/js/foo.test.ts', 'static/js/*.test.ts')).toBe(true);
    expect(matchesGlob('static/js/sub/foo.test.ts', 'static/js/*.test.ts')).toBe(false);
    expect(matchesGlob('static/js/sub/foo.test.ts', 'static/js/**/*.test.ts')).toBe(true);
    expect(matchesGlob('static/js/foo.test.ts', 'static/js/**/*.test.ts')).toBe(true);
    expect(matchesGlob('a/b/c', 'a/**')).toBe(true);
    expect(matchesGlob('a1.go', 'a?.go')).toBe(true);
    expect(matchesGlob('a12.go', 'a?.go')).toBe(false);
    expect(matchesGlob('file[1]+(a).ts', 'file[1]+(a).ts')).toBe(true);
  });

  it('should reuse cached RegExp instances for repeated patterns', () => {
    const first = globToRegExp('server/**/*.go');
    const second = globToRegExp('./server/**/*.go');
    expect(first).toBe(second);
  });

  it('should evaluate matchesAnyGlob', () => {
    expect(matchesAnyGlob('server/site.go', ['docs/**', 'server/*.go'])).toBe(true);
    expect(matchesAnyGlob('README.md', ['docs/**', 'server/*.go'])).toBe(false);
  });
});

describe('graph-analyzer', () => {
  it('should map Go relative directories to Nx project names', () => {
    expect(goRelDirToProjectName('.')).toBe('wiki-main');
    expect(goRelDirToProjectName('')).toBe('wiki-main');
    expect(goRelDirToProjectName('cmd/wiki-cli')).toBe('wiki-cli');
    expect(goRelDirToProjectName('eval')).toBe('eval');
    expect(goRelDirToProjectName('internal/grpc/api/v1')).toBe('go-internal-grpc-api-v1');
  });

  it('should sort strings deterministically without mutating input', () => {
    const input = ['z', 'a', 'm'];
    expect(sortAlphabetically(input)).toEqual(['a', 'm', 'z']);
    expect(input).toEqual(['z', 'a', 'm']);
  });

  it('should resolve existing executables from PATH and fall back for unknown names', () => {
    const resolved = resolveExecutable('git');
    expect(resolved.endsWith('/git')).toBe(true);
    expect(resolveExecutable('definitely-nonexistent-binary-xyz')).toBe(
      'definitely-nonexistent-binary-xyz',
    );
  });

  it('should parse concatenated go list JSON objects and filter vendor/gen/extensions', () => {
    const raw = [
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki',
        Name: 'main',
        Imports: [
          'fmt',
          'github.com/brendanjerwin/simple_wiki/server',
          'github.com/brendanjerwin/simple_wiki/gen/go/api/v1',
        ],
        TestGoFiles: ['main_test.go'],
      }),
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki/server',
        Name: 'server',
        Imports: ['github.com/brendanjerwin/simple_wiki/wikipage'],
        XTestImports: ['github.com/brendanjerwin/simple_wiki/server'],
        XTestGoFiles: ['site_test.go'],
      }),
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki/vendor/example.com/foo',
        Name: 'foo',
      }),
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki/gen/go/api/v1',
        Name: 'v1',
      }),
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki/extensions/online-order-recorder',
        Name: 'ext',
      }),
      JSON.stringify({
        ImportPath: 'github.com/brendanjerwin/simple_wiki/wikipage',
        Name: 'wikipage',
        Imports: ['"escaped\\"quote"'],
      }),
    ].join('\n');

    const pkgs = parseGoListJson(raw);
    expect(pkgs.map((p) => p.relDir)).toEqual(['.', 'server', 'wikipage']);
    expect(pkgs[0]?.importsGen).toBe(true);
    expect(pkgs[0]?.isMain).toBe(true);
    expect(pkgs[0]?.internalDeps).toEqual(['server']);
    expect(pkgs[1]?.hasTests).toBe(true);
    expect(pkgs[2]?.hasTests).toBe(false);
  });

  it('should compute transitive reverse Go dependents', () => {
    const pkgs: GoPackageInfo[] = [
      {
        importPath: 'github.com/brendanjerwin/simple_wiki',
        relDir: '.',
        nxProjectName: 'wiki-main',
        internalDeps: ['server'],
        importsGen: false,
        hasTests: true,
        isMain: true,
      },
      {
        importPath: 'github.com/brendanjerwin/simple_wiki/server',
        relDir: 'server',
        nxProjectName: 'go-server',
        internalDeps: ['wikipage'],
        importsGen: false,
        hasTests: true,
        isMain: false,
      },
      {
        importPath: 'github.com/brendanjerwin/simple_wiki/wikipage',
        relDir: 'wikipage',
        nxProjectName: 'go-wikipage',
        internalDeps: [],
        importsGen: false,
        hasTests: true,
        isMain: false,
      },
    ];
    const affected = computeAffectedGoPackages(pkgs, new Set(['wikipage']));
    expect(sortAlphabetically(affected)).toEqual(['.', 'server', 'wikipage']);
  });

  it('should extract relative static, re-export, side-effect, and dynamic import specifiers', () => {
    const src = `
      import { a } from './alpha.js';
      export type { B } from '../beta';
      import './side-effect';
      const mod = await import('./dynamic/index');
      import { LitElement } from 'lit';
    `;
    expect(extractRelativeImportSpecifiers(src)).toEqual([
      '../beta',
      './alpha.js',
      './dynamic/index',
      './side-effect',
    ]);
  });

  it('should build a frontend import graph on a temporary workspace and walk dependents', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'nx-plugin-graph-'));
    try {
      fs.mkdirSync(path.join(tmp, 'static', 'js', 'utils'), { recursive: true });
      fs.mkdirSync(path.join(tmp, 'static', 'js', 'node_modules'), { recursive: true });
      fs.writeFileSync(path.join(tmp, 'static', 'js', 'utils', 'base.ts'), 'export const x = 1;\n');
      fs.writeFileSync(
        path.join(tmp, 'static', 'js', 'consumer.ts'),
        "import { x } from './utils/base.js';\nexport const y = x;\n",
      );
      fs.writeFileSync(
        path.join(tmp, 'static', 'js', 'consumer.test.ts'),
        "import { y } from './consumer';\nconsole.log(y);\n",
      );
      fs.writeFileSync(
        path.join(tmp, 'static', 'js', 'consumer.stories.ts'),
        "import './consumer';\n",
      );
      fs.writeFileSync(path.join(tmp, 'static', 'js', 'node_modules', 'ignored.ts'), '');

      const graph = buildFrontendImportGraph(tmp);
      expect(graph.allSourceFiles).toEqual(['static/js/consumer.ts', 'static/js/utils/base.ts']);
      expect(graph.allTestFiles).toEqual(['static/js/consumer.test.ts']);

      const dependents = computeTransitiveFrontendDependents(graph, ['static/js/utils/base.ts']);
      expect(sortAlphabetically(dependents)).toEqual([
        'static/js/consumer.stories.ts',
        'static/js/consumer.test.ts',
        'static/js/consumer.ts',
        'static/js/utils/base.ts',
      ]);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });

  it('should handle missing static/js directory cleanly', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'nx-plugin-empty-'));
    try {
      const graph = buildFrontendImportGraph(tmp);
      expect(graph.allSourceFiles).toEqual([]);
      expect(graph.allTestFiles).toEqual([]);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });

  it(
    'should discover real Go packages when Go is available (or return empty on JS-only runners)',
    () => {
      const prevCache = process.env['SW_GO_PACKAGES_CACHE'];
      delete process.env['SW_GO_PACKAGES_CACHE'];
      try {
        const pkgs = discoverGoPackages(WORKSPACE_ROOT);
        const hasGo = resolveExecutable('go').includes('/');
        if (hasGo) {
          expect(pkgs.length).toBeGreaterThan(20);
          expect(pkgs.some((p) => p.relDir === '.')).toBe(true);
        } else {
          expect(pkgs).toEqual([]);
        }
      } finally {
        if (prevCache !== undefined) {
          process.env['SW_GO_PACKAGES_CACHE'] = prevCache;
        }
      }
    },
    30_000,
  );

  it('should read pre-computed Go packages from SW_GO_PACKAGES_CACHE when present', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'nx-go-cache-'));
    const cacheFile = path.join(tmp, 'go-packages.json');
    const prevCache = process.env['SW_GO_PACKAGES_CACHE'];
    try {
      const sample: GoPackageInfo[] = [
        {
          importPath: 'github.com/brendanjerwin/simple_wiki/server',
          relDir: 'server',
          nxProjectName: 'go-server',
          internalDeps: [],
          importsGen: false,
          hasTests: true,
          isMain: false,
        },
      ];
      fs.writeFileSync(cacheFile, JSON.stringify(sample));
      process.env['SW_GO_PACKAGES_CACHE'] = cacheFile;
      expect(discoverGoPackages(WORKSPACE_ROOT)).toEqual(sample);
    } finally {
      if (prevCache === undefined) {
        delete process.env['SW_GO_PACKAGES_CACHE'];
      } else {
        process.env['SW_GO_PACKAGES_CACHE'] = prevCache;
      }
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });
});

describe('nx plugin node and dependency builders', () => {
  const sampleGoPackages: GoPackageInfo[] = [
    {
      importPath: 'github.com/brendanjerwin/simple_wiki',
      relDir: '.',
      nxProjectName: 'wiki-main',
      internalDeps: ['server', 'static'],
      importsGen: true,
      hasTests: true,
      isMain: true,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/cmd/wiki-cli',
      relDir: 'cmd/wiki-cli',
      nxProjectName: 'wiki-cli',
      internalDeps: [],
      importsGen: true,
      hasTests: true,
      isMain: true,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/eval',
      relDir: 'eval',
      nxProjectName: 'eval',
      internalDeps: [],
      importsGen: false,
      hasTests: false,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/internal/connectors/engine',
      relDir: 'internal/connectors/engine',
      nxProjectName: 'go-internal-connectors-engine',
      internalDeps: [],
      importsGen: false,
      hasTests: true,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/internal/caldav',
      relDir: 'internal/caldav',
      nxProjectName: 'go-internal-caldav',
      internalDeps: [],
      importsGen: false,
      hasTests: true,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/internal/syspage',
      relDir: 'internal/syspage',
      nxProjectName: 'go-internal-syspage',
      internalDeps: [],
      importsGen: false,
      hasTests: true,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/internal/design',
      relDir: 'internal/design',
      nxProjectName: 'go-internal-design',
      internalDeps: [],
      importsGen: false,
      hasTests: true,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1',
      relDir: 'internal/grpc/api/v1',
      nxProjectName: 'go-internal-grpc-api-v1',
      internalDeps: [],
      importsGen: true,
      hasTests: true,
      isMain: false,
    },
    {
      importPath: 'github.com/brendanjerwin/simple_wiki/static',
      relDir: 'static',
      nxProjectName: 'go-static',
      internalDeps: [],
      importsGen: false,
      hasTests: false,
      isMain: false,
    },
  ];

  it('should build Go project targets including coverage-go and specialized targets', () => {
    const rootCfg = buildGoProjectConfig(sampleGoPackages[0]!);
    expect(rootCfg.targets?.['test']).toBeDefined();
    expect(rootCfg.targets?.['coverage-go']?.outputs).toEqual(['{workspaceRoot}/coverage/go/wiki-main.cover']);
    expect(rootCfg.targets?.['build-e2e']).toBeDefined();
    expect(rootCfg.targets?.['lint-opengrep']).toBeDefined();

    const cliCfg = buildGoProjectConfig(sampleGoPackages[1]!);
    expect(cliCfg.tags).toContain('scope:cli');
    expect(cliCfg.targets?.['build']).toBeDefined();

    const evalCfg = buildGoProjectConfig(sampleGoPackages[2]!);
    expect(evalCfg.tags).toContain('scope:eval');
    expect(evalCfg.targets?.['test']).toBeUndefined();

    expect(buildGoProjectConfig(sampleGoPackages[3]!).tags).toContain('scope:connectors');
    expect(buildGoProjectConfig(sampleGoPackages[4]!).tags).toContain('scope:caldav');
    const syspageCfg = buildGoProjectConfig(sampleGoPackages[5]!);
    expect(syspageCfg.targets?.['test']?.inputs).toContain('{projectRoot}/embedded/**/*');
    expect(syspageCfg.targets?.['lint']?.inputs).not.toContain('{projectRoot}/embedded/**/*');
    expect(buildGoProjectConfig(sampleGoPackages[6]!).targets?.['test']?.inputs).toContain(
      '{workspaceRoot}/static/css/default.css',
    );
    expect(buildGoProjectConfig(sampleGoPackages[7]!).targets?.['test']?.inputs).toContain(
      '{workspaceRoot}/static/js/openui-lang/library.ts',
    );
    expect(buildGoProjectConfig(sampleGoPackages[8]!).targets?.['lint']?.inputs).not.toContain(
      '{projectRoot}/js/dist/**/*',
    );
  });

  it('should build all E2E slice targets and e2e-all', () => {
    const targets = buildE2ETargets();
    expect(targets['test-unit']).toBeDefined();
    expect(targets['e2e-table']).toBeDefined();
    expect(targets['e2e-all']).toBeDefined();
  });

  it('should build static projects including nx-plugin and coverage targets even without Go', () => {
    const jsOnly = buildAllProjects([]);
    expect(jsOnly['tools/nx-plugin']?.targets?.['test-slices']).toBeDefined();
    expect(jsOnly['tools/nx-plugin']?.targets?.['coverage-nx-plugin']).toBeDefined();
    expect(jsOnly['static/js']?.targets?.['coverage-js']).toBeDefined();
    expect(jsOnly['static/js']?.targets?.['coverage-eslint-rules']).toBeDefined();
    expect(jsOnly['extensions/online-order-recorder']?.targets?.['coverage-js']).toBeDefined();
    expect(jsOnly['tools']).toBeUndefined();

    const full = buildAllProjects(sampleGoPackages);
    expect(full['tools']?.targets?.['coverage-go']).toBeDefined();
  });

  it('should build implicit dependency edges between Go, proto, and frontend projects', () => {
    const projects = buildAllProjects(sampleGoPackages);
    const names = new Set(Object.values(projects).map((p) => p.name!));
    const deps = buildDependencyList(sampleGoPackages, names);
    expect(deps.some((d) => d.source === 'wiki-main' && d.target === 'proto')).toBe(true);
    expect(deps.some((d) => d.source === 'go-static' && d.target === '@simple-wiki/frontend')).toBe(true);
    expect(deps.some((d) => d.source === '@simple-wiki/frontend' && d.target === 'proto')).toBe(true);
  });

  it(
    'should invoke createNodesV2 and createDependencies against the real workspace',
    async () => {
      const [, createNodesFn] = createNodesV2;
      const result = await createNodesFn(['go.mod'], undefined, {
        workspaceRoot: WORKSPACE_ROOT,
        nxJsonConfiguration: {},
        configFiles: ['go.mod'],
      });
      expect(result).toHaveLength(1);
      const createdProjects = result[0]?.[1]?.projects ?? {};
      expect(createdProjects['tools/nx-plugin']?.name).toBe('nx-plugin');

      const byName = Object.fromEntries(
        Object.values(createdProjects).map((p) => [p.name!, p]),
      );
      const deps = await createDependencies(undefined, {
        workspaceRoot: WORKSPACE_ROOT,
        projects: byName,
        nxJsonConfiguration: {},
        filesToProcess: { projectFileMap: {}, nonProjectFiles: [] },
        fileMap: { projectFileMap: {}, nonProjectFiles: [] },
        externalNodes: {},
      });
      const hasGo = resolveExecutable('go').includes('/');
      expect(deps.length).toBeGreaterThan(hasGo ? 10 : 1);
    },
    30_000,
  );
});

describe('cli helpers', () => {
  it('should parse CLI commands and flags', () => {
    const opts = parseArgs([
      'affected',
      '--base=origin/main',
      '--files=a.go, b.ts',
      '--slices=e2e-table,e2e-chat',
      '--target=test',
      '--parallel=8',
      '--e2e-parallel=4',
      '--max-shards=8',
      '--format=json',
      '--dry-run',
      '--all',
      '--no-go',
      '--skip-e2e',
    ]);
    expect(opts.command).toBe('affected');
    expect(opts.base).toBe('origin/main');
    expect(opts.files).toEqual(['a.go', 'b.ts']);
    expect(opts.slices).toEqual(['e2e-table', 'e2e-chat']);
    expect(opts.target).toBe('test');
    expect(opts.parallel).toBe(8);
    expect(opts.e2eParallel).toBe(4);
    expect(opts.maxShards).toBe(8);
    expect(opts.format).toBe('json');
    expect(opts.dryRun).toBe(true);
    expect(opts.all).toBe(true);
    expect(opts.noGo).toBe(true);
    expect(opts.skipE2E).toBe(true);
    expect(defaultCpuParallel()).toBeGreaterThanOrEqual(4);
    expect(defaultE2EParallel()).toBeGreaterThanOrEqual(2);

    expect(parseArgs(['unknown', '--json', '--ignored']).command).toBe('plan');
    expect(parseArgs(['plan', 'HEAD']).base).toBe('HEAD');
    expect(parseArgs(['affected', 'origin/main', '--dry-run']).base).toBe('origin/main');
    expect(parseArgs(['run-slices', 'e2e-table']).base).toBeUndefined();
    expect(() => parseArgs(['plan', '--target=bogus'])).toThrow('Invalid --target value');
    expect(() => parseArgs(['plan', '--format=bogus'])).toThrow('Invalid --format value');
  });

  it('should format plans in text, json, github-e2e-matrix, go-packages, and fe-tests formats', () => {
    const goPackages: GoPackageInfo[] = [
      {
        importPath: 'github.com/brendanjerwin/simple_wiki/server',
        relDir: 'server',
        nxProjectName: 'go-server',
        internalDeps: [],
        importsGen: false,
        hasTests: true,
        isMain: false,
      },
    ];
    const allPlan = buildAllPlan(['server']);
    expect(formatHumanPlan(allPlan)).toContain('Go packages:       ALL');
    expect(JSON.parse(formatPlanOutput(allPlan, goPackages, { format: 'json', maxShards: 4 })).goPackages).toBe(
      'all',
    );
    expect(
      JSON.parse(formatPlanOutput(allPlan, goPackages, { format: 'github-e2e-matrix', maxShards: 4 }))
        .include,
    ).toHaveLength(4);
    expect(formatPlanOutput(allPlan, goPackages, { format: 'go-packages', maxShards: 4 })).toBe(
      'github.com/brendanjerwin/simple_wiki/server',
    );
    expect(formatPlanOutput(allPlan, goPackages, { format: 'fe-tests', maxShards: 4 })).toBe('ALL');

    const empty = planAffected([], {
      goPackages,
      feGraph: { reverseImports: new Map(), allTestFiles: [], allSourceFiles: [] },
    });
    expect(formatPlanOutput(empty, goPackages, { format: 'text', maxShards: 4 })).toContain('Go packages:       none');
    expect(formatPlanOutput(empty, goPackages, { format: 'fe-tests', maxShards: 4 })).toBe('');
  });

  it('should build affected commands for lint, typecheck, test, build, and e2e targets', async () => {
    const goPackages: GoPackageInfo[] = [
      {
        importPath: 'github.com/brendanjerwin/simple_wiki/server',
        relDir: 'server',
        nxProjectName: 'go-server',
        internalDeps: [],
        importsGen: false,
        hasTests: true,
        isMain: false,
      },
    ];
    const allPlan = {
      ...buildAllPlan(['server']),
      changedFiles: ['tools/nx-plugin/cli.ts', 'AGENTS.md'],
      markdownFiles: ['AGENTS.md'],
    };
    const mdIgnorePlan = {
      ...planAffected(['.markdownlintignore'], {
        goPackages,
        feGraph: { reverseImports: new Map(), allTestFiles: [], allSourceFiles: [] },
      }),
    };
    const mdIgnoreCmds = buildAffectedCommands(WORKSPACE_ROOT, mdIgnorePlan, goPackages, {
      target: 'all',
      parallel: 4,
    });
    expect(mdIgnoreCmds.some((c) => c.args.includes('--projects=nx-plugin'))).toBe(true);

    const allCmds = buildAffectedCommands(WORKSPACE_ROOT, allPlan, goPackages, {
      target: 'all',
      parallel: 4,
    });
    expect(allCmds.some((c) => c.args.includes('wiki-main:lint-opengrep'))).toBe(true);
    expect(allCmds.some((c) => c.args.includes('--projects=nx-plugin'))).toBe(true);
    expect(allCmds.some((c) => c.args.includes('--projects=@simple-wiki/frontend'))).toBe(true);
    expect(allCmds.some((c) => c.args.includes('--projects=simple-wiki-e2e-tests'))).toBe(true);
    expect(allCmds.some((c) => c.args.includes('lint,test'))).toBe(true);

    const skippedE2E = buildAffectedExecutionPlan(WORKSPACE_ROOT, allPlan, goPackages, {
      target: 'all',
      parallel: 4,
      skipE2E: true,
    });
    expect(skippedE2E.e2e).toEqual([]);

    const scopedFePlan = {
      ...allPlan,
      goPackages: [] as readonly string[],
      goLintPackages: ['server'] as readonly string[],
      feTestFiles: ['static/js/web-components/wiki-table.test.ts'] as readonly string[],
    };
    const scopedExec = buildAffectedExecutionPlan(WORKSPACE_ROOT, scopedFePlan, goPackages, {
      target: 'all',
      parallel: 4,
    });
    expect(scopedExec.fastChecks.some((c) => c.scopedFeTestFiles?.length === 1)).toBe(true);
    expect(await runConcurrent(WORKSPACE_ROOT, scopedExec.fastChecks, true)).toBe(0);
    expect(await runSequential(WORKSPACE_ROOT, scopedExec.e2e, true)).toBe(0);

    const buildCmds = buildAffectedCommands(WORKSPACE_ROOT, allPlan, goPackages, {
      target: 'build',
      parallel: 4,
    });
    expect(buildCmds.map((c) => c.args[1])).toEqual([
      '@simple-wiki/frontend:build',
      'online-order-recorder:build',
      'wiki-cli:build',
      'wiki-main:build-e2e',
    ]);

    // E2E-spec-only changes should run fast nx-plugin:test-slices instead of full typecheck+test
    const e2eOnlyPlan = planAffected(['e2e/tests/checklist.spec.ts'], {
      goPackages,
      feGraph: { reverseImports: new Map(), allTestFiles: [], allSourceFiles: [] },
    });
    const e2eOnlyExec = buildAffectedExecutionPlan(WORKSPACE_ROOT, e2eOnlyPlan, goPackages, {
      target: 'all',
      parallel: 8,
      goPackagesCacheFile: '/tmp/fake-go-cache.json',
    });
    const nxPluginCmd = e2eOnlyExec.fastChecks.find((c) =>
      c.args.includes('--projects=nx-plugin'),
    );
    expect(nxPluginCmd?.args).toContain('-t=test-slices');
    expect(nxPluginCmd?.extraEnv?.['SW_GO_PACKAGES_CACHE']).toBe('/tmp/fake-go-cache.json');

    // Partially overlapping Go lint and test dirs should share one lint,test batch + delta test batch
    const multiGoPkgs: GoPackageInfo[] = [
      ...goPackages,
      {
        importPath: 'github.com/brendanjerwin/simple_wiki/internal/syspage',
        relDir: 'internal/syspage',
        nxProjectName: 'go-internal-syspage',
        internalDeps: [],
        importsGen: false,
        hasTests: true,
        isMain: false,
      },
    ];
    const partialGoPlan = {
      ...allPlan,
      goPackages: ['server', 'internal/syspage'] as readonly string[],
      goLintPackages: ['server'] as readonly string[],
    };
    const partialGoExec = buildAffectedExecutionPlan(WORKSPACE_ROOT, partialGoPlan, multiGoPkgs, {
      target: 'all',
      parallel: 12,
    });
    expect(
      partialGoExec.fastChecks.some(
        (c) => c.args.includes('lint,test') && c.args.includes('--projects=go-server'),
      ),
    ).toBe(true);
    expect(
      partialGoExec.fastChecks.some(
        (c) => c.args.includes('test') && c.args.includes('--projects=go-internal-syspage'),
      ),
    ).toBe(true);

    // Parallelism rebalancing divides budget cleanly across concurrent Nx batches
    const rebalanced = rebalanceNxParallelism(
      [
        { cmd: 'nx', args: ['run-many', '-t', 'lint', '--parallel=12'] },
        { cmd: 'nx', args: ['run-many', '-t', 'test', '--parallel=12'] },
        { cmd: 'nx', args: ['run-many', '-t', 'typecheck', '--parallel=12'] },
        { cmd: 'markdownlint', args: ['README.md'] },
      ],
      12,
    );
    expect(rebalanced[0]?.args).toContain('--parallel=4');
    expect(rebalanced[1]?.args).toContain('--parallel=4');
    expect(rebalanced[2]?.args).toContain('--parallel=4');
    expect(rebalanced[3]?.args).toEqual(['README.md']);

    // runConcurrent surfaces non-zero exit codes cleanly
    const failCode = await runConcurrent(
      WORKSPACE_ROOT,
      [
        { cmd: resolveExecutable('true'), args: [] },
        { cmd: resolveExecutable('false'), args: [] },
      ],
      false,
    );
    expect(failCode).toBe(1);
  });

  it('should compute and persist scoped frontend test cache markers', async () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'nx-fe-scoped-cache-'));
    try {
      fs.mkdirSync(path.join(tmp, 'static', 'js', 'utils'), { recursive: true });
      fs.writeFileSync(path.join(tmp, 'bun.lock'), 'lock-v1');
      fs.writeFileSync(path.join(tmp, 'static', 'js', 'utils', 'foo.ts'), 'export const a = 1;\n');
      fs.writeFileSync(path.join(tmp, 'static', 'js', 'utils', 'foo.test.ts'), 'export const t = 1;\n');

      const testFiles = ['static/js/utils/foo.test.ts'];
      const key1 = computeScopedFeCacheKey(tmp, testFiles);
      expect(hasScopedFeCacheHit(tmp, key1)).toBe(false);

      recordScopedFeCacheHit(tmp, key1);
      expect(fs.existsSync(getScopedFeCacheMarkerPath(tmp, key1))).toBe(true);
      expect(hasScopedFeCacheHit(tmp, key1)).toBe(true);

      // Re-running with cached marker succeeds immediately without spawning
      const code = await runSequential(
        tmp,
        [{ cmd: './scripts/run_fe_tests.sh', args: testFiles, scopedFeTestFiles: testFiles }],
        false,
      );
      expect(code).toBe(0);

      // Modifying source file invalidates cache key
      fs.writeFileSync(path.join(tmp, 'static', 'js', 'utils', 'foo.ts'), 'export const a = 2;\n');
      const key2 = computeScopedFeCacheKey(tmp, testFiles);
      expect(key2).not.toBe(key1);
      expect(hasScopedFeCacheHit(tmp, key2)).toBe(false);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });

  it('should dry-run E2E slices in parallel cleanly', async () => {
    expect(await runSlicesInParallel(WORKSPACE_ROOT, [], 2, true)).toEqual([]);
    expect(
      await runSlicesInParallel(WORKSPACE_ROOT, ['e2e-table', 'e2e-collapsible'], 2, true),
    ).toEqual([]);
  });
});
