import type {
  ProjectConfiguration,
  TargetConfiguration,
} from 'nx/src/config/workspace-json-project-json';
import type {
  CreateDependencies,
  CreateNodesV2,
} from 'nx/src/project-graph/plugins';
import type {
  ImplicitDependency,
  RawProjectGraphDependency,
} from 'nx/src/project-graph/project-graph-builder';
import {
  discoverGoPackages,
  goRelDirToProjectName,
  type GoPackageInfo,
} from './graph-analyzer.ts';
import { E2E_SLICES, GLOBAL_E2E_PATTERNS } from './slices.ts';

export const name = 'simple-wiki-nx-plugin';

let cachedGoPackages: { root: string; packages: GoPackageInfo[] } | null = null;

function getGoPackages(workspaceRoot: string): GoPackageInfo[] {
  if (cachedGoPackages?.root === workspaceRoot) {
    return cachedGoPackages.packages;
  }
  const packages = discoverGoPackages(workspaceRoot);
  cachedGoPackages = { root: workspaceRoot, packages };
  return packages;
}

function toWorkspaceInputs(patterns: readonly string[]): string[] {
  return patterns.map((p) => `{workspaceRoot}/${p}`);
}

function buildGoLintInputs(pkg: GoPackageInfo): string[] {
  const goInputs: string[] = [
    pkg.relDir === '.' ? '{workspaceRoot}/*.go' : '{projectRoot}/*.go',
    '{workspaceRoot}/go.mod',
    '{workspaceRoot}/go.sum',
    '^production',
  ];
  if (pkg.importsGen) {
    goInputs.push('{workspaceRoot}/gen/go/**/*');
  }
  return goInputs;
}

function buildGoTestInputs(pkg: GoPackageInfo): string[] {
  const goInputs = buildGoLintInputs(pkg);
  if (pkg.relDir === 'internal/syspage') {
    goInputs.push('{projectRoot}/embedded/**/*');
  }
  if (pkg.relDir === 'internal/design') {
    goInputs.push('{workspaceRoot}/static/css/default.css');
  }
  if (pkg.relDir === 'internal/grpc/api/v1') {
    goInputs.push('{workspaceRoot}/static/js/openui-lang/library.ts');
  }
  if (pkg.relDir === 'static') {
    goInputs.push(
      '{projectRoot}/css/**/*',
      '{projectRoot}/img/**/*',
      '{projectRoot}/manifest.json',
      '{projectRoot}/templates/**/*',
      '{projectRoot}/text/**/*',
      '{projectRoot}/vendor/**/*',
      '{projectRoot}/js/dist/**/*',
    );
  }
  return goInputs;
}

function classifyGoScopeTag(relDir: string): string {
  if (relDir === 'cmd/wiki-cli') {
    return 'scope:cli';
  }
  if (relDir === 'eval' || relDir.startsWith('eval/')) {
    return 'scope:eval';
  }
  if (relDir.startsWith('internal/connectors')) {
    return 'scope:connectors';
  }
  if (relDir.startsWith('internal/caldav')) {
    return 'scope:caldav';
  }
  return 'scope:server';
}

export function buildGoProjectConfig(pkg: GoPackageInfo): ProjectConfiguration {
  const pkgArg = pkg.relDir === '.' ? '.' : `./${pkg.relDir}`;
  const goTestInputs = buildGoTestInputs(pkg);
  const goLintInputs = buildGoLintInputs(pkg);
  const targets: Record<string, TargetConfiguration> = {};

  if (pkg.hasTests) {
    targets['test'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: goTestInputs,
      options: {
        command: `go test ${pkgArg}`,
        cwd: '{workspaceRoot}',
      },
    };

    targets['coverage-go'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: [...goTestInputs, '{workspaceRoot}/scripts/run_go_coverage_pkg.sh'],
      outputs: [`{workspaceRoot}/coverage/go/${pkg.nxProjectName}.cover`],
      options: {
        command: `./scripts/run_go_coverage_pkg.sh ${pkgArg} coverage/go/${pkg.nxProjectName}.cover`,
        cwd: '{workspaceRoot}',
      },
    };
  }

  targets['lint'] = {
    executor: 'nx:run-commands',
    cache: true,
    inputs: [...goLintInputs, 'goLintGlobals'],
    options: {
      command: `./scripts/run_go_lint_pkg.sh ${pkgArg}`,
      cwd: '{workspaceRoot}',
    },
  };

  if (pkg.relDir === 'cmd/wiki-cli') {
    targets['build'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: [
        '{projectRoot}/**/*.go',
        '{projectRoot}/build-all.sh',
        '{workspaceRoot}/go.mod',
        '{workspaceRoot}/go.sum',
        '{workspaceRoot}/gen/go/**/*',
        '^production',
      ],
      outputs: ['{workspaceRoot}/static/cli'],
      options: {
        command: 'go generate ./cmd/wiki-cli/...',
        cwd: '{workspaceRoot}',
      },
    };
  }

  if (pkg.relDir === '.') {
    targets['build-e2e'] = {
      executor: 'nx:run-commands',
      cache: true,
      dependsOn: [{ projects: ['@simple-wiki/frontend'], target: 'build' }],
      inputs: [
        '{workspaceRoot}/main.go',
        '{workspaceRoot}/go.mod',
        '{workspaceRoot}/go.sum',
        '{workspaceRoot}/gen/go/**/*',
        '{workspaceRoot}/static/embed.go',
        '{workspaceRoot}/static/css/**/*',
        '{workspaceRoot}/static/img/**/*',
        '{workspaceRoot}/static/manifest.json',
        '{workspaceRoot}/static/templates/**/*',
        '{workspaceRoot}/static/text/**/*',
        '{workspaceRoot}/static/vendor/**/*',
        '{workspaceRoot}/static/js/dist/web-components.js',
        '{workspaceRoot}/scripts/build_e2e.sh',
        '^production',
      ],
      outputs: ['{workspaceRoot}/simple_wiki-linux-amd64'],
      options: {
        command: './scripts/build_e2e.sh',
        cwd: '{workspaceRoot}',
      },
    };

    targets['lint-opengrep'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: [
        '{workspaceRoot}/.semgrep/**/*',
        '{workspaceRoot}/scripts/run_opengrep_lint.sh',
        '{workspaceRoot}/**/*.go',
        '{workspaceRoot}/static/js/**/*.ts',
        '{workspaceRoot}/static/js/**/*.js',
        '{workspaceRoot}/extensions/**/*.ts',
        '{workspaceRoot}/extensions/**/*.js',
        '!{workspaceRoot}/vendor/**/*',
        '!{workspaceRoot}/gen/**/*',
        '!{workspaceRoot}/**/node_modules/**/*',
      ],
      options: {
        command: './scripts/run_opengrep_lint.sh',
        cwd: '{workspaceRoot}',
      },
    };
  }

  return {
    name: pkg.nxProjectName,
    root: pkg.relDir,
    projectType: pkg.isMain ? 'application' : 'library',
    tags: ['lang:go', classifyGoScopeTag(pkg.relDir)],
    targets,
  };
}

export function buildE2ETargets(): Record<string, TargetConfiguration> {
  const targets: Record<string, TargetConfiguration> = {
    'test-unit': {
      executor: 'nx:run-commands',
      cache: true,
      inputs: [
        '{projectRoot}/build-runner.ts',
        '{projectRoot}/build-runner.test.ts',
        '{projectRoot}/test-env.ts',
        '{projectRoot}/test-env.test.ts',
        '{projectRoot}/package.json',
      ],
      options: {
        command: 'bun test build-runner.test.ts test-env.test.ts',
        cwd: '{projectRoot}',
      },
    },
  };

  const allSliceTargetNames: string[] = [];

  for (const slice of E2E_SLICES) {
    allSliceTargetNames.push(slice.name);
    const specArgs = slice.specs.map((s) => `tests/${s}`).join(' ');
    const sliceInputs = [
      ...toWorkspaceInputs(GLOBAL_E2E_PATTERNS),
      ...toWorkspaceInputs(slice.frontendPatterns),
      ...toWorkspaceInputs(slice.goPatterns),
      ...toWorkspaceInputs(slice.e2eHelperPatterns),
      ...slice.specs.map((s) => `{projectRoot}/tests/${s}`),
      '!{workspaceRoot}/**/*_test.go',
      '!{workspaceRoot}/static/js/**/*.test.ts',
      '!{workspaceRoot}/static/js/**/*.stories.ts',
    ];

    targets[slice.name] = {
      executor: 'nx:run-commands',
      cache: true,
      dependsOn: [{ projects: ['wiki-main'], target: 'build-e2e' }],
      inputs: sliceInputs,
      options: {
        command: `./scripts/run_e2e_slice.sh ${slice.name} ${slice.port} ${slice.dataDir} ${specArgs}`,
        cwd: '{workspaceRoot}',
      },
    };
  }

  targets['e2e-all'] = {
    executor: 'nx:noop',
    dependsOn: allSliceTargetNames,
  };

  return targets;
}

function buildStaticProjects(hasGo: boolean): Record<string, ProjectConfiguration> {
  const projects: Record<string, ProjectConfiguration> = {
    'api/proto': {
      name: 'proto',
      root: 'api/proto',
      projectType: 'library',
      tags: ['scope:proto'],
      targets: {
        generate: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.proto',
            '{workspaceRoot}/buf.gen.yaml',
            '{workspaceRoot}/buf.work.yaml',
            '{workspaceRoot}/scripts/run_buf_generate.sh',
          ],
          outputs: ['{workspaceRoot}/gen/go', '{workspaceRoot}/static/js/gen'],
          options: {
            command: './scripts/run_buf_generate.sh',
            cwd: '{workspaceRoot}',
          },
        },
      },
    },

    'tools/nx-plugin': {
      name: 'nx-plugin',
      root: 'tools/nx-plugin',
      projectType: 'library',
      tags: ['lang:ts', 'scope:tooling'],
      targets: {
        typecheck: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: ['{projectRoot}/**/*.ts', '{projectRoot}/tsconfig.json', '{workspaceRoot}/bun.lock'],
          options: {
            command: './node_modules/.bin/tsc -p tools/nx-plugin/tsconfig.json',
            cwd: '{workspaceRoot}',
          },
        },
        test: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{workspaceRoot}/e2e/tests/*.spec.ts',
            '{workspaceRoot}/.markdownlintignore',
            '{workspaceRoot}/nx.json',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun test tools/nx-plugin/',
            cwd: '{workspaceRoot}',
          },
        },
        'test-slices': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/slices.ts',
            '{projectRoot}/slices.test.ts',
            '{workspaceRoot}/e2e/tests/*.spec.ts',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun test tools/nx-plugin/slices.test.ts',
            cwd: '{workspaceRoot}',
          },
        },
        'coverage-nx-plugin': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{workspaceRoot}/e2e/tests/*.spec.ts',
            '{workspaceRoot}/.markdownlintignore',
            '{workspaceRoot}/nx.json',
            '{workspaceRoot}/bun.lock',
          ],
          outputs: ['{projectRoot}/coverage/lcov.info'],
          options: {
            command:
              'mkdir -p tools/nx-plugin/coverage && bun test --coverage --coverage-reporter=lcov --coverage-dir=tools/nx-plugin/coverage tools/nx-plugin/',
            cwd: '{workspaceRoot}',
          },
        },
      },
    },

    'static/js': {
      name: '@simple-wiki/frontend',
      root: 'static/js',
      projectType: 'application',
      tags: ['lang:ts', 'scope:frontend'],
      targets: {
        build: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/index.ts',
            '{projectRoot}/package.json',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/gen/**/*',
            '{projectRoot}/web-components/**/*.ts',
            '{projectRoot}/services/**/*.ts',
            '{projectRoot}/openui-lang/**/*.ts',
            '{projectRoot}/page-import/**/*.ts',
            '{projectRoot}/utils/**/*.ts',
            '!{projectRoot}/**/*.test.ts',
            '!{projectRoot}/**/*.stories.ts',
            '{workspaceRoot}/bun.lock',
          ],
          outputs: ['{projectRoot}/dist/web-components.js'],
          options: {
            command: 'bun run build',
            cwd: '{projectRoot}',
          },
        },
        typecheck: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{projectRoot}/package.json',
            '{projectRoot}/tsconfig.json',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun run typecheck',
            cwd: '{projectRoot}',
          },
        },
        lint: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{projectRoot}/eslint-rules/**/*',
            '{projectRoot}/.eslintrc.js',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun run -- eslint . --ext .ts --max-warnings 0',
            cwd: '{projectRoot}',
          },
        },
        test: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{projectRoot}/web-test-runner.config.mjs',
            '{projectRoot}/setup.js',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: './scripts/run_fe_tests.sh',
            cwd: '{workspaceRoot}',
          },
        },
        'coverage-js': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '!{projectRoot}/**/*.stories.ts',
            '{projectRoot}/web-test-runner.config.mjs',
            '{projectRoot}/setup.js',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/bun.lock',
            '{workspaceRoot}/scripts/run_fe_wtr_coverage.sh',
            '{workspaceRoot}/scripts/resolve_chromium.sh',
          ],
          outputs: ['{projectRoot}/coverage/lcov.info'],
          options: {
            command: './scripts/run_fe_wtr_coverage.sh',
            cwd: '{workspaceRoot}',
          },
        },
        'test-eslint-rules': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: ['{projectRoot}/eslint-rules/**/*'],
          options: {
            command: 'node eslint-rules/no-string-error-on-litelement.test.js',
            cwd: '{projectRoot}',
          },
        },
        'coverage-eslint-rules': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: ['{projectRoot}/eslint-rules/**/*', '{projectRoot}/package.json', '{workspaceRoot}/bun.lock'],
          outputs: ['{projectRoot}/coverage/eslint-rules/lcov.info'],
          options: {
            command:
              'mkdir -p coverage/eslint-rules && bun test --coverage --coverage-reporter=lcov --coverage-dir=coverage/eslint-rules eslint-rules/no-string-error-on-litelement.test.js',
            cwd: '{projectRoot}',
          },
        },
        'storybook-build': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/**/*.ts',
            '{projectRoot}/.storybook/**/*',
            '{projectRoot}/package.json',
            '{workspaceRoot}/bun.lock',
          ],
          outputs: ['{projectRoot}/storybook-static'],
          options: {
            command: 'bun run build-storybook',
            cwd: '{projectRoot}',
          },
        },
      },
    },

    'extensions/online-order-recorder': {
      name: 'online-order-recorder',
      root: 'extensions/online-order-recorder',
      projectType: 'application',
      tags: ['lang:ts', 'scope:extension'],
      targets: {
        typecheck: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/src/**/*.ts',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/static/js/gen/**/*',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun run typecheck',
            cwd: '{projectRoot}',
          },
        },
        test: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/src/**/*.ts',
            '{projectRoot}/test-fixtures/**/*',
            '{projectRoot}/vitest.config.ts',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/static/js/gen/**/*',
            '{workspaceRoot}/bun.lock',
          ],
          options: {
            command: 'bun run test',
            cwd: '{projectRoot}',
          },
        },
        'coverage-js': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/src/**/*.ts',
            '{projectRoot}/test-fixtures/**/*',
            '{projectRoot}/vitest.config.ts',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/static/js/gen/**/*',
            '{workspaceRoot}/bun.lock',
          ],
          outputs: ['{projectRoot}/coverage/lcov.info'],
          options: {
            command: 'bun run vitest run --coverage',
            cwd: '{projectRoot}',
          },
        },
        build: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/src/**/*.ts',
            '!{projectRoot}/src/**/*.test.ts',
            '{projectRoot}/manifest.json',
            '{projectRoot}/popup.html',
            '{projectRoot}/popup.css',
            '{projectRoot}/icons/**/*',
            '{projectRoot}/build-extension.sh',
            '{projectRoot}/tsconfig.json',
            '{projectRoot}/package.json',
            '{workspaceRoot}/static/js/gen/**/*',
            '{workspaceRoot}/bun.lock',
          ],
          outputs: [
            '{projectRoot}/dist',
            '{workspaceRoot}/static/extensions/simple-wiki-companion-chrome.zip',
            '{workspaceRoot}/static/extensions/simple-wiki-companion.xpi',
            '{workspaceRoot}/static/extensions/version.txt',
          ],
          options: {
            command: 'bash build-extension.sh',
            cwd: '{projectRoot}',
          },
        },
      },
    },

    e2e: {
      name: 'simple-wiki-e2e-tests',
      root: 'e2e',
      projectType: 'application',
      tags: ['lang:ts', 'scope:e2e'],
      targets: buildE2ETargets(),
    },
  };

  if (hasGo) {
    projects['tools'] = {
      name: 'go-tools',
      root: 'tools',
      projectType: 'application',
      tags: ['lang:go', 'scope:tooling'],
      targets: {
        test: {
          executor: 'nx:run-commands',
          cache: true,
          inputs: ['{projectRoot}/*.go', '{projectRoot}/go.mod'],
          options: {
            command: 'go test .',
            cwd: '{projectRoot}',
          },
        },
        'coverage-go': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: [
            '{projectRoot}/*.go',
            '{projectRoot}/go.mod',
            '{workspaceRoot}/scripts/run_go_coverage_pkg.sh',
          ],
          outputs: ['{workspaceRoot}/coverage/go/go-tools.cover'],
          options: {
            command: './scripts/run_go_coverage_pkg.sh . coverage/go/go-tools.cover tools',
            cwd: '{workspaceRoot}',
          },
        },
      },
    };
  }

  return projects;
}

export function buildAllProjects(goPackages: readonly GoPackageInfo[]): Record<string, ProjectConfiguration> {
  const projects: Record<string, ProjectConfiguration> = {};
  for (const pkg of goPackages) {
    projects[pkg.relDir] = buildGoProjectConfig(pkg);
  }
  return { ...projects, ...buildStaticProjects(goPackages.length > 0) };
}

export const createNodesV2: CreateNodesV2 = [
  'go.mod',
  (_configFiles, _options, context) => {
    const goPackages = getGoPackages(context.workspaceRoot);
    return [['go.mod', { projects: buildAllProjects(goPackages) }]];
  },
];

function createImplicitDep(source: string, target: string): ImplicitDependency {
  return {
    source,
    target,
    type: 'implicit' as ImplicitDependency['type'],
  };
}

export function buildDependencyList(
  goPackages: readonly GoPackageInfo[],
  projectNames: ReadonlySet<string>,
): RawProjectGraphDependency[] {
  const deps: RawProjectGraphDependency[] = [];
  const addIfPresent = (source: string, target: string): void => {
    if (projectNames.has(source) && projectNames.has(target)) {
      deps.push(createImplicitDep(source, target));
    }
  };

  for (const pkg of goPackages) {
    for (const depRelDir of pkg.internalDeps) {
      addIfPresent(pkg.nxProjectName, goRelDirToProjectName(depRelDir));
    }
    if (pkg.importsGen) {
      addIfPresent(pkg.nxProjectName, 'proto');
    }
  }

  addIfPresent('@simple-wiki/frontend', 'proto');
  addIfPresent('online-order-recorder', 'proto');
  addIfPresent('go-static', '@simple-wiki/frontend');

  return deps;
}

export const createDependencies: CreateDependencies = (_options, context) => {
  const goPackages = getGoPackages(context.workspaceRoot);
  const projectNames = new Set(Object.keys(context.projects));
  return buildDependencyList(goPackages, projectNames);
};
