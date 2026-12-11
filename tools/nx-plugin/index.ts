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
  if (cachedGoPackages && cachedGoPackages.root === workspaceRoot) {
    return cachedGoPackages.packages;
  }
  const packages = discoverGoPackages(workspaceRoot);
  cachedGoPackages = { root: workspaceRoot, packages };
  return packages;
}

function toWorkspaceInputs(patterns: readonly string[]): string[] {
  return patterns.map((p) => `{workspaceRoot}/${p}`);
}

function buildGoProjectConfig(pkg: GoPackageInfo): ProjectConfiguration {
  const pkgArg = pkg.relDir === '.' ? '.' : `./${pkg.relDir}`;
  const goInputs: string[] = [
    pkg.relDir === '.' ? '{workspaceRoot}/*.go' : '{projectRoot}/*.go',
    '{workspaceRoot}/go.mod',
    '{workspaceRoot}/go.sum',
    '^production',
  ];
  if (pkg.importsGen) {
    goInputs.push('{workspaceRoot}/gen/go/**/*');
  }
  if (pkg.relDir === 'internal/syspage') {
    goInputs.push('{projectRoot}/embedded/**/*');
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

  const targets: Record<string, TargetConfiguration> = {};

  if (pkg.hasTests) {
    targets['test'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: goInputs,
      options: {
        command: `go test ${pkgArg}`,
        cwd: '{workspaceRoot}',
      },
    };
  }

  targets['lint'] = {
    executor: 'nx:run-commands',
    cache: true,
    inputs: [...goInputs, 'goLintGlobals'],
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
        '{workspaceRoot}/extensions/**/*.ts',
        '!{workspaceRoot}/vendor/**/*',
        '!{workspaceRoot}/gen/**/*',
        '!{workspaceRoot}/**/node_modules/**/*',
      ],
      options: {
        command: './scripts/run_opengrep_lint.sh',
        cwd: '{workspaceRoot}',
      },
    };

    targets['test-nx-plugin'] = {
      executor: 'nx:run-commands',
      cache: true,
      inputs: [
        '{workspaceRoot}/tools/nx-plugin/**/*',
        '{workspaceRoot}/e2e/tests/*.spec.ts',
        '{workspaceRoot}/nx.json',
      ],
      options: {
        command: 'bun test tools/nx-plugin/',
        cwd: '{workspaceRoot}',
      },
    };
  }

  const tags = ['lang:go'];
  if (pkg.relDir === 'cmd/wiki-cli') {
    tags.push('scope:cli');
  } else if (pkg.relDir === 'eval' || pkg.relDir.startsWith('eval/')) {
    tags.push('scope:eval');
  } else if (pkg.relDir.startsWith('internal/connectors')) {
    tags.push('scope:connectors');
  } else if (pkg.relDir.startsWith('internal/caldav')) {
    tags.push('scope:caldav');
  } else {
    tags.push('scope:server');
  }

  return {
    name: pkg.nxProjectName,
    root: pkg.relDir,
    projectType: pkg.isMain ? 'application' : 'library',
    tags,
    targets,
  };
}

function buildE2ETargets(): Record<string, TargetConfiguration> {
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
      // Exclude test/story files matched by broad directory globs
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

export const createNodesV2: CreateNodesV2 = [
  'go.mod',
  async (_configFiles, _options, context) => {
    const workspaceRoot = context.workspaceRoot;
    const goPackages = getGoPackages(workspaceRoot);
    const projects: Record<string, ProjectConfiguration> = {};

    for (const pkg of goPackages) {
      projects[pkg.relDir] = buildGoProjectConfig(pkg);
    }

    // Protobuf codegen project
    projects['api/proto'] = {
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
    };

    // Frontend workspace project
    projects['static/js'] = {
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
        'test-eslint-rules': {
          executor: 'nx:run-commands',
          cache: true,
          inputs: ['{projectRoot}/eslint-rules/**/*'],
          options: {
            command: 'node eslint-rules/no-string-error-on-litelement.test.js',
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
    };

    // Browser extension project
    projects['extensions/online-order-recorder'] = {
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
    };

    // Atomized E2E project
    projects['e2e'] = {
      name: 'simple-wiki-e2e-tests',
      root: 'e2e',
      projectType: 'application',
      tags: ['lang:ts', 'scope:e2e'],
      targets: buildE2ETargets(),
    };

    return [['go.mod', { projects }]];
  },
];

export const createDependencies: CreateDependencies = (_options, context) => {
  const goPackages = getGoPackages(context.workspaceRoot);
  const projectNames = new Set(Object.keys(context.projects));
  const deps: RawProjectGraphDependency[] = [];
  const addImplicitDep = (source: string, target: string): void => {
    const dep: ImplicitDependency = {
      source,
      target,
      type: 'implicit' as ImplicitDependency['type'],
    };
    deps.push(dep);
  };

  for (const pkg of goPackages) {
    if (!projectNames.has(pkg.nxProjectName)) {
      continue;
    }
    for (const depRelDir of pkg.internalDeps) {
      const targetName = goRelDirToProjectName(depRelDir);
      if (projectNames.has(targetName)) {
        addImplicitDep(pkg.nxProjectName, targetName);
      }
    }
    if (pkg.importsGen && projectNames.has('proto')) {
      addImplicitDep(pkg.nxProjectName, 'proto');
    }
  }

  // Frontend and extension depend on proto codegen
  if (projectNames.has('@simple-wiki/frontend') && projectNames.has('proto')) {
    addImplicitDep('@simple-wiki/frontend', 'proto');
  }
  if (projectNames.has('online-order-recorder') && projectNames.has('proto')) {
    addImplicitDep('online-order-recorder', 'proto');
  }
  // go-static embeds @simple-wiki/frontend bundle
  if (projectNames.has('go-static') && projectNames.has('@simple-wiki/frontend')) {
    addImplicitDep('go-static', '@simple-wiki/frontend');
  }

  return deps;
};
