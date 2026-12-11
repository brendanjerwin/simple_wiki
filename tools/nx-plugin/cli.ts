#!/usr/bin/env bun
/**
 * Affected planner & Nx task orchestrator CLI for simple_wiki.
 *
 * Commands:
 *   plan      Compute and print the affected plan (human, --json, or --format=github-e2e-matrix)
 *   affected  Run only the affected targets through Nx (cached & parallelized)
 *
 * Flags:
 *   --base=<ref>        Git base ref (defaults to origin/main, falling back to main / HEAD~1)
 *   --files=<a,b,c>     Override git diff with explicit comma-separated repo-relative paths
 *   --target=<name>     For `affected`: all | test | lint | typecheck | e2e | build (default: all)
 *   --parallel=<n>      Max parallel Nx tasks (default: 4)
 *   --max-shards=<n>    Max CI shards for github-e2e-matrix (default: 6)
 *   --json              Emit plan as JSON
 *   --format=<fmt>      Output format for `plan`: text | json | github-e2e-matrix | go-packages | fe-tests
 *   --dry-run           Print planned commands without executing
 *   --all               Ignore git diff and plan/run everything
 */

import { execFileSync, spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import {
  buildBalancedE2EShards,
  planAffected,
  type AffectedPlan,
} from './affected-planner.ts';
import {
  buildFrontendImportGraph,
  discoverGoPackages,
  goRelDirToProjectName,
} from './graph-analyzer.ts';
import { E2E_SLICES, getE2ESliceByName } from './slices.ts';

interface CliOptions {
  command: 'plan' | 'affected' | 'run-slices';
  base?: string;
  files?: string[];
  slices?: string[];
  target: 'all' | 'test' | 'lint' | 'typecheck' | 'e2e' | 'build';
  parallel: number;
  maxShards: number;
  format: 'text' | 'json' | 'github-e2e-matrix' | 'go-packages' | 'fe-tests';
  dryRun: boolean;
  all: boolean;
  noGo: boolean;
}

function parseArgs(argv: readonly string[]): CliOptions {
  const commandArg = argv[0];
  const command: CliOptions['command'] =
    commandArg === 'plan' || commandArg === 'affected' || commandArg === 'run-slices'
      ? commandArg
      : 'plan';

  const opts: CliOptions = {
    command,
    target: 'all',
    parallel: 4,
    maxShards: 6,
    format: 'text',
    dryRun: false,
    all: false,
    noGo: false,
  };

  for (const arg of argv.slice(1)) {
    if (arg.startsWith('--base=')) {
      opts.base = arg.slice('--base='.length);
    } else if (arg.startsWith('--files=')) {
      opts.files = arg
        .slice('--files='.length)
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
    } else if (arg.startsWith('--slices=')) {
      opts.slices = arg
        .slice('--slices='.length)
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
    } else if (arg.startsWith('--target=')) {
      const val = arg.slice('--target='.length);
      if (
        val === 'all' ||
        val === 'test' ||
        val === 'lint' ||
        val === 'typecheck' ||
        val === 'e2e' ||
        val === 'build'
      ) {
        opts.target = val;
      } else {
        throw new Error(`Invalid --target value: ${val}`);
      }
    } else if (arg.startsWith('--parallel=')) {
      opts.parallel = Number(arg.slice('--parallel='.length));
    } else if (arg.startsWith('--max-shards=')) {
      opts.maxShards = Number(arg.slice('--max-shards='.length));
    } else if (arg === '--json') {
      opts.format = 'json';
    } else if (arg.startsWith('--format=')) {
      const val = arg.slice('--format='.length);
      if (
        val === 'text' ||
        val === 'json' ||
        val === 'github-e2e-matrix' ||
        val === 'go-packages' ||
        val === 'fe-tests'
      ) {
        opts.format = val;
      } else {
        throw new Error(`Invalid --format value: ${val}`);
      }
    } else if (arg === '--dry-run') {
      opts.dryRun = true;
    } else if (arg === '--all') {
      opts.all = true;
    } else if (arg === '--no-go') {
      opts.noGo = true;
    }
  }

  return opts;
}

function gitRefExists(cwd: string, ref: string): boolean {
  const res = spawnSync('git', ['rev-parse', '--verify', '--quiet', ref], {
    cwd,
    stdio: 'ignore',
  });
  return res.status === 0;
}

function resolveBaseRef(cwd: string, requestedBase?: string): string {
  if (requestedBase && gitRefExists(cwd, requestedBase)) {
    return requestedBase;
  }
  for (const candidate of ['origin/main', 'main', 'HEAD~1']) {
    if (gitRefExists(cwd, candidate)) {
      return candidate;
    }
  }
  return 'HEAD';
}

function getChangedFilesFromGit(cwd: string, requestedBase?: string): string[] {
  const baseRef = resolveBaseRef(cwd, requestedBase);
  const files = new Set<string>();

  const collectLines = (args: string[]): void => {
    const res = spawnSync('git', args, { cwd, encoding: 'utf8' });
    if (res.status === 0 && res.stdout) {
      for (const line of res.stdout.split('\n')) {
        const trimmed = line.trim();
        if (trimmed) {
          files.add(trimmed);
        }
      }
    }
  };

  if (baseRef !== 'HEAD') {
    collectLines(['diff', '--name-only', `${baseRef}...HEAD`]);
  }
  // Include staged, unstaged, and untracked files
  collectLines(['diff', '--name-only']);
  collectLines(['diff', '--name-only', '--cached']);
  collectLines(['ls-files', '--others', '--exclude-standard']);

  return [...files].sort();
}

function buildAllPlan(goPkgDirs: readonly string[]): AffectedPlan {
  return {
    changedFiles: ['<all>'],
    goPackages: 'all',
    goLintPackages: 'all',
    goBuildNeeded: true,
    goAffected: goPkgDirs.length > 0,
    feTestFiles: 'all',
    feEslintRuleTests: true,
    feLintNeeded: true,
    feTypecheckNeeded: true,
    feBuildNeeded: true,
    extensionAffected: true,
    wikiCliAffected: true,
    e2eSlices: E2E_SLICES.map((s) => s.name),
    e2eUnitTestsNeeded: true,
    opengrepNeeded: true,
    markdownFiles: [],
    reasons: { all: ['--all flag set'] },
  };
}

function printHumanPlan(plan: AffectedPlan): void {
  const goDesc =
    plan.goPackages === 'all'
      ? 'ALL'
      : plan.goPackages.length === 0
        ? 'none'
        : `${plan.goPackages.length} (${plan.goPackages.join(', ')})`;
  const feTestDesc =
    plan.feTestFiles === 'all'
      ? 'ALL'
      : plan.feTestFiles.length === 0
        ? 'none'
        : `${plan.feTestFiles.length} (${plan.feTestFiles.map((f) => f.replace(/^static\/js\//, '')).join(', ')})`;

  console.log(`Changed files (${plan.changedFiles.length}):`);
  for (const f of plan.changedFiles.slice(0, 20)) {
    console.log(`  - ${f}`);
  }
  if (plan.changedFiles.length > 20) {
    console.log(`  ... and ${plan.changedFiles.length - 20} more`);
  }
  console.log('');
  console.log('Affected Plan:');
  console.log(`  Go packages:       ${goDesc}`);
  console.log(`  Go build needed:   ${plan.goBuildNeeded}`);
  console.log(`  Wiki CLI affected: ${plan.wikiCliAffected}`);
  console.log(`  FE tests:          ${feTestDesc}`);
  console.log(`  FE lint/typecheck: lint=${plan.feLintNeeded}, typecheck=${plan.feTypecheckNeeded}, build=${plan.feBuildNeeded}`);
  console.log(`  Extension:         ${plan.extensionAffected}`);
  console.log(`  Opengrep:          ${plan.opengrepNeeded}`);
  console.log(`  E2E unit tests:    ${plan.e2eUnitTestsNeeded}`);
  console.log(
    `  E2E slices (${plan.e2eSlices.length}/${E2E_SLICES.length}): ${plan.e2eSlices.length > 0 ? plan.e2eSlices.join(', ') : 'none'}`,
  );
  console.log(`  Markdown files:    ${plan.markdownFiles.length}`);
}

function runCmd(
  cwd: string,
  cmd: string,
  args: string[],
  dryRun: boolean,
  extraEnv?: Record<string, string>,
): void {
  console.log(`\n==> ${cmd} ${args.join(' ')}`);
  if (dryRun) {
    return;
  }
  const res = spawnSync(cmd, args, {
    cwd,
    stdio: 'inherit',
    env: { ...process.env, ...extraEnv },
  });
  if (res.error) {
    throw res.error;
  }
  if (res.status !== 0) {
    process.exit(res.status ?? 1);
  }
}

function nxBin(workspaceRoot: string): string {
  const local = path.join(workspaceRoot, 'node_modules', '.bin', 'nx');
  return fs.existsSync(local) ? local : 'nx';
}

function executeAffected(
  workspaceRoot: string,
  plan: AffectedPlan,
  goPackages: readonly ReturnType<typeof discoverGoPackages>[number][],
  opts: CliOptions,
): void {
  const nx = nxBin(workspaceRoot);
  const parallelFlag = `--parallel=${opts.parallel}`;
  const runAll = opts.target === 'all';
  const nxEnv = { NX_DAEMON: process.env['NX_DAEMON'] ?? 'false' };

  const goTestableByDir = new Set(goPackages.filter((p) => p.hasTests).map((p) => p.relDir));
  const goAllDirs = goPackages.map((p) => p.relDir);

  const selectedGoTestDirs =
    plan.goPackages === 'all'
      ? [...goTestableByDir]
      : plan.goPackages.filter((d) => goTestableByDir.has(d));

  const selectedGoLintDirs =
    plan.goLintPackages === 'all' ? goAllDirs : plan.goLintPackages;

  // 1. Lint
  if (runAll || opts.target === 'lint') {
    if (plan.opengrepNeeded) {
      runCmd(workspaceRoot, nx, ['run', 'wiki-main:lint-opengrep'], opts.dryRun, nxEnv);
    }
    if (selectedGoLintDirs.length > 0) {
      // Warm cached Go linter binaries once sequentially so parallel Nx
      // workers never race `go install` on a cold .devbox/gobin cache.
      runCmd(
        workspaceRoot,
        'bash',
        [
          '-c',
          '. ./scripts/ensure_staticcheck.sh && . ./scripts/ensure_golangci_lint.sh && . ./scripts/ensure_revive.sh',
        ],
        opts.dryRun,
      );
      const goLintProjects = selectedGoLintDirs.map(goRelDirToProjectName).join(',');
      runCmd(
        workspaceRoot,
        nx,
        ['run-many', '-t', 'lint', `--projects=${goLintProjects}`, parallelFlag],
        opts.dryRun,
        nxEnv,
      );
    }
    if (plan.feLintNeeded) {
      runCmd(workspaceRoot, nx, ['run', '@simple-wiki/frontend:lint'], opts.dryRun, nxEnv);
    }
    if (plan.markdownFiles.length > 0) {
      const existingMd = plan.markdownFiles.filter((f) =>
        fs.existsSync(path.join(workspaceRoot, f)),
      );
      if (existingMd.length > 0) {
        runCmd(workspaceRoot, 'markdownlint', existingMd, opts.dryRun);
      }
    }
  }

  // 2. Typecheck
  if (runAll || opts.target === 'typecheck') {
    if (plan.feTypecheckNeeded) {
      runCmd(workspaceRoot, nx, ['run', '@simple-wiki/frontend:typecheck'], opts.dryRun, nxEnv);
    }
    if (plan.extensionAffected) {
      runCmd(workspaceRoot, nx, ['run', 'online-order-recorder:typecheck'], opts.dryRun, nxEnv);
    }
  }

  // 3. Unit Tests
  if (runAll || opts.target === 'test') {
    if (plan.changedFiles.some((f) => f.startsWith('tools/nx-plugin/') || f.startsWith('e2e/tests/'))) {
      runCmd(workspaceRoot, nx, ['run', 'wiki-main:test-nx-plugin'], opts.dryRun, nxEnv);
    }
    if (selectedGoTestDirs.length > 0) {
      const goTestProjects = selectedGoTestDirs.map(goRelDirToProjectName).join(',');
      runCmd(
        workspaceRoot,
        nx,
        ['run-many', '-t', 'test', `--projects=${goTestProjects}`, parallelFlag],
        opts.dryRun,
        nxEnv,
      );
    }
    if (plan.feTestFiles === 'all') {
      runCmd(workspaceRoot, nx, ['run', '@simple-wiki/frontend:test'], opts.dryRun, nxEnv);
    } else if (plan.feTestFiles.length > 0) {
      runCmd(
        workspaceRoot,
        './scripts/run_fe_tests.sh',
        [...plan.feTestFiles],
        opts.dryRun,
      );
    }
    if (plan.feEslintRuleTests) {
      runCmd(
        workspaceRoot,
        nx,
        ['run', '@simple-wiki/frontend:test-eslint-rules'],
        opts.dryRun,
        nxEnv,
      );
    }
    if (plan.extensionAffected) {
      runCmd(workspaceRoot, nx, ['run', 'online-order-recorder:test'], opts.dryRun, nxEnv);
    }
    if (plan.e2eUnitTestsNeeded) {
      runCmd(workspaceRoot, nx, ['run', 'simple-wiki-e2e-tests:test-unit'], opts.dryRun, nxEnv);
    }
  }

  // 4. Builds
  if (opts.target === 'build') {
    if (plan.feBuildNeeded) {
      runCmd(workspaceRoot, nx, ['run', '@simple-wiki/frontend:build'], opts.dryRun, nxEnv);
    }
    if (plan.extensionAffected) {
      runCmd(workspaceRoot, nx, ['run', 'online-order-recorder:build'], opts.dryRun, nxEnv);
    }
    if (plan.wikiCliAffected) {
      runCmd(workspaceRoot, nx, ['run', 'wiki-cli:build'], opts.dryRun, nxEnv);
    }
    if (plan.goBuildNeeded) {
      runCmd(workspaceRoot, nx, ['run', 'wiki-main:build-e2e'], opts.dryRun, nxEnv);
    }
  }

  // 5. E2E Suites (parallelized & cached per slice via Nx)
  if (runAll || opts.target === 'e2e') {
    if (plan.e2eSlices.length > 0) {
      runCmd(
        workspaceRoot,
        nx,
        [
          'run-many',
          `-t=${plan.e2eSlices.join(',')}`,
          '--projects=simple-wiki-e2e-tests',
          parallelFlag,
        ],
        opts.dryRun,
        nxEnv,
      );
    } else {
      console.log('\n==> No E2E slices affected — skipping E2E.');
    }
  }
}

async function runSlicesInParallel(
  workspaceRoot: string,
  sliceNames: readonly string[],
  parallel: number,
  dryRun: boolean,
): Promise<void> {
  if (sliceNames.length === 0) {
    console.log('No E2E slices specified.');
    return;
  }
  const concurrency = Math.max(1, Math.min(parallel, sliceNames.length));
  const queue = [...sliceNames];
  const failures: string[] = [];

  const worker = async (): Promise<void> => {
    while (queue.length > 0) {
      const sliceName = queue.shift();
      if (!sliceName) {
        return;
      }
      const slice = getE2ESliceByName(sliceName);
      const specArgs = slice.specs.map((s) => `tests/${s}`);
      const cmd = ['./scripts/run_e2e_slice.sh', slice.name, String(slice.port), slice.dataDir, ...specArgs];
      console.log(`\n==> [${slice.name}] ${cmd.join(' ')}`);
      if (dryRun) {
        continue;
      }
      const exitCode = await new Promise<number>((resolve, reject) => {
        const child = spawn(cmd[0] ?? '', cmd.slice(1), {
          cwd: workspaceRoot,
          stdio: 'inherit',
          env: process.env,
        });
        child.on('error', reject);
        child.on('close', (code) => resolve(code ?? 1));
      });
      if (exitCode !== 0) {
        failures.push(`${slice.name} (exit ${exitCode})`);
      }
    }
  };

  await Promise.all(Array.from({ length: concurrency }, () => worker()));
  if (failures.length > 0) {
    process.stderr.write(`\nE2E slice failures: ${failures.join(', ')}\n`);
    process.exit(1);
  }
}

async function main(): Promise<void> {
  const workspaceRoot = execFileSync('git', ['rev-parse', '--show-toplevel'], {
    encoding: 'utf8',
  }).trim();

  const opts = parseArgs(process.argv.slice(2));

  if (opts.command === 'run-slices') {
    await runSlicesInParallel(workspaceRoot, opts.slices ?? [], opts.parallel, opts.dryRun);
    return;
  }

  const goPackages = opts.noGo ? [] : discoverGoPackages(workspaceRoot);
  const feGraph = buildFrontendImportGraph(workspaceRoot);

  const plan = opts.all
    ? buildAllPlan(goPackages.map((p) => p.relDir))
    : planAffected(
        opts.files ?? getChangedFilesFromGit(workspaceRoot, opts.base),
        { goPackages, feGraph },
      );

  if (opts.command === 'plan') {
    switch (opts.format) {
      case 'json':
        console.log(JSON.stringify(plan, null, 2));
        return;
      case 'github-e2e-matrix': {
        const shards = buildBalancedE2EShards(plan.e2eSlices, opts.maxShards);
        console.log(JSON.stringify({ include: shards }));
        return;
      }
      case 'go-packages': {
        const dirs =
          plan.goPackages === 'all'
            ? goPackages.filter((p) => p.hasTests).map((p) => p.importPath)
            : goPackages
                .filter((p) => p.hasTests && plan.goPackages.includes(p.relDir))
                .map((p) => p.importPath);
        console.log(dirs.join('\n'));
        return;
      }
      case 'fe-tests': {
        if (plan.feTestFiles === 'all') {
          console.log('ALL');
        } else {
          console.log(plan.feTestFiles.join('\n'));
        }
        return;
      }
      case 'text':
        printHumanPlan(plan);
        return;
    }
  }

  printHumanPlan(plan);
  executeAffected(workspaceRoot, plan, goPackages, opts);
}

void main();
