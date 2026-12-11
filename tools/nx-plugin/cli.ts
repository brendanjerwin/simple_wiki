#!/usr/bin/env bun
/**
 * Affected planner & Nx task orchestrator CLI for simple_wiki.
 *
 * Commands:
 *   plan        Compute and print the affected plan (human, --json, or --format=github-e2e-matrix)
 *   affected    Run only the affected targets through Nx (cached & parallelized)
 *   run-slices  Run explicit E2E slices in parallel with isolated ports/dataDirs
 */

import { execFileSync, spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  buildBalancedE2EShards,
  planAffected,
  type AffectedPlan,
} from './affected-planner.ts';
import {
  computeScopedFeCacheKey,
  hasScopedFeCacheHit,
  recordScopedFeCacheHit,
} from './fe-scoped-cache.ts';
import {
  buildFrontendImportGraph,
  discoverGoPackages,
  goRelDirToProjectName,
  resolveExecutable,
  sortAlphabetically,
  type GoPackageInfo,
} from './graph-analyzer.ts';
import { E2E_SLICES, getE2ESliceByName } from './slices.ts';

export type CliCommand = 'plan' | 'affected' | 'run-slices';
export type CliTarget = 'all' | 'test' | 'lint' | 'typecheck' | 'e2e' | 'build';
export type CliFormat = 'text' | 'json' | 'github-e2e-matrix' | 'go-packages' | 'fe-tests';

export interface CliOptions {
  command: CliCommand;
  base?: string;
  files?: string[];
  slices?: string[];
  target: CliTarget;
  parallel: number;
  e2eParallel: number;
  maxShards: number;
  format: CliFormat;
  dryRun: boolean;
  all: boolean;
  noGo: boolean;
  skipE2E: boolean;
}

const VALID_TARGETS = new Set<CliTarget>(['all', 'test', 'lint', 'typecheck', 'e2e', 'build']);
const VALID_FORMATS = new Set<CliFormat>([
  'text',
  'json',
  'github-e2e-matrix',
  'go-packages',
  'fe-tests',
]);

export function defaultCpuParallel(): number {
  if (process.env['CI'] === 'true') {
    return 4;
  }
  const envVal = Number(process.env['NX_PARALLEL']);
  if (Number.isInteger(envVal) && envVal >= 1) {
    return envVal;
  }
  return Math.min(Math.max(os.cpus().length, 4), 12);
}

export function defaultE2EParallel(): number {
  if (process.env['CI'] === 'true') {
    return 2;
  }
  const envVal = Number(process.env['E2E_PARALLEL']);
  if (Number.isInteger(envVal) && envVal >= 1) {
    return envVal;
  }
  return Math.min(Math.max(Math.floor(os.cpus().length / 4), 2), 6);
}

function parseCsvFlag(raw: string): string[] {
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
}

function applyCliArg(opts: CliOptions, arg: string): void {
  if (arg === '--json') {
    opts.format = 'json';
    return;
  }
  if (arg === '--dry-run') {
    opts.dryRun = true;
    return;
  }
  if (arg === '--all') {
    opts.all = true;
    return;
  }
  if (arg === '--no-go') {
    opts.noGo = true;
    return;
  }
  if (arg === '--skip-e2e') {
    opts.skipE2E = true;
    return;
  }
  const eqIdx = arg.indexOf('=');
  if (eqIdx === -1) {
    if (!arg.startsWith('-') && opts.base === undefined && opts.command !== 'run-slices') {
      opts.base = arg;
    }
    return;
  }
  applyKeyValueArg(opts, arg.slice(0, eqIdx), arg.slice(eqIdx + 1));
}

function applyKeyValueArg(opts: CliOptions, key: string, val: string): void {
  switch (key) {
    case '--base':
      opts.base = val;
      return;
    case '--files':
      opts.files = parseCsvFlag(val);
      return;
    case '--slices':
      opts.slices = parseCsvFlag(val);
      return;
    case '--parallel':
      opts.parallel = Number(val);
      return;
    case '--e2e-parallel':
      opts.e2eParallel = Number(val);
      return;
    case '--max-shards':
      opts.maxShards = Number(val);
      return;
    case '--target':
      if (!VALID_TARGETS.has(val as CliTarget)) {
        throw new Error(`Invalid --target value: ${val}`);
      }
      opts.target = val as CliTarget;
      return;
    case '--format':
      if (!VALID_FORMATS.has(val as CliFormat)) {
        throw new Error(`Invalid --format value: ${val}`);
      }
      opts.format = val as CliFormat;
      return;
    default:
      return;
  }
}

export function parseArgs(argv: readonly string[]): CliOptions {
  const commandArg = argv[0];
  const command: CliCommand =
    commandArg === 'plan' || commandArg === 'affected' || commandArg === 'run-slices'
      ? commandArg
      : 'plan';

  const opts: CliOptions = {
    command,
    target: 'all',
    parallel: defaultCpuParallel(),
    e2eParallel: defaultE2EParallel(),
    maxShards: 6,
    format: 'text',
    dryRun: false,
    all: false,
    noGo: false,
    skipE2E: false,
  };

  for (const arg of argv.slice(1)) {
    applyCliArg(opts, arg);
  }
  return opts;
}

function gitRefExists(cwd: string, ref: string): boolean {
  const gitBin = resolveExecutable('git');
  const res = spawnSync(gitBin, ['rev-parse', '--verify', '--quiet', ref], {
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
  const gitBin = resolveExecutable('git');
  const baseRef = resolveBaseRef(cwd, requestedBase);
  const files = new Set<string>();

  const collectLines = (args: string[]): void => {
    const res = spawnSync(gitBin, args, { cwd, encoding: 'utf8' });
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
  collectLines(['diff', '--name-only']);
  collectLines(['diff', '--name-only', '--cached']);
  collectLines(['ls-files', '--others', '--exclude-standard']);

  return sortAlphabetically(files);
}

export function buildAllPlan(goPkgDirs: readonly string[]): AffectedPlan {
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

function describeSelection(
  items: readonly string[] | 'all',
  formatItem: (item: string) => string = (s) => s,
): string {
  if (items === 'all') {
    return 'ALL';
  }
  if (items.length === 0) {
    return 'none';
  }
  return `${items.length} (${items.map(formatItem).join(', ')})`;
}

export function formatHumanPlan(plan: AffectedPlan): string {
  const lines: string[] = [`Changed files (${plan.changedFiles.length}):`];
  for (const f of plan.changedFiles.slice(0, 20)) {
    lines.push(`  - ${f}`);
  }
  if (plan.changedFiles.length > 20) {
    lines.push(`  ... and ${plan.changedFiles.length - 20} more`);
  }
  const goDesc = describeSelection(plan.goPackages);
  const goLintDesc = describeSelection(plan.goLintPackages);
  const feTestDesc = describeSelection(plan.feTestFiles, (f) => f.replace(/^static\/js\//, ''));
  const e2eDesc = plan.e2eSlices.length > 0 ? plan.e2eSlices.join(', ') : 'none';

  lines.push(
    '',
    'Affected Plan:',
    `  Go packages:       ${goDesc}`,
    `  Go lint packages:  ${goLintDesc}`,
    `  Go build needed:   ${plan.goBuildNeeded}`,
    `  Wiki CLI affected: ${plan.wikiCliAffected}`,
    `  FE tests:          ${feTestDesc}`,
    `  FE lint/typecheck: lint=${plan.feLintNeeded}, eslintRules=${plan.feEslintRuleTests}, typecheck=${plan.feTypecheckNeeded}, build=${plan.feBuildNeeded}`,
    `  Extension:         ${plan.extensionAffected}`,
    `  Opengrep:          ${plan.opengrepNeeded}`,
    `  E2E unit tests:    ${plan.e2eUnitTestsNeeded}`,
    `  E2E slices (${plan.e2eSlices.length}/${E2E_SLICES.length}): ${e2eDesc}`,
    `  Markdown files:    ${plan.markdownFiles.length}`,
  );
  return lines.join('\n');
}

export function formatPlanOutput(
  plan: AffectedPlan,
  goPackages: readonly GoPackageInfo[],
  opts: Pick<CliOptions, 'format' | 'maxShards'>,
): string {
  switch (opts.format) {
    case 'json':
      return JSON.stringify(plan, null, 2);
    case 'github-e2e-matrix': {
      const shards = buildBalancedE2EShards(plan.e2eSlices, opts.maxShards);
      return JSON.stringify({ include: shards });
    }
    case 'go-packages': {
      const dirs =
        plan.goPackages === 'all'
          ? goPackages.filter((p) => p.hasTests).map((p) => p.importPath)
          : goPackages
              .filter((p) => p.hasTests && plan.goPackages.includes(p.relDir))
              .map((p) => p.importPath);
      return dirs.join('\n');
    }
    case 'fe-tests':
      return plan.feTestFiles === 'all' ? 'ALL' : plan.feTestFiles.join('\n');
    case 'text':
      return formatHumanPlan(plan);
  }
}

export interface CommandInvocation {
  readonly cmd: string;
  readonly args: readonly string[];
  readonly extraEnv?: Readonly<Record<string, string>>;
  readonly scopedFeTestFiles?: readonly string[];
}

export interface AffectedExecutionPlan {
  readonly prep: readonly CommandInvocation[];
  readonly fastChecks: readonly CommandInvocation[];
  readonly e2e: readonly CommandInvocation[];
}

function nxBin(workspaceRoot: string): string {
  const local = path.join(workspaceRoot, 'node_modules', '.bin', 'nx');
  return fs.existsSync(local) ? local : 'nx';
}

function needsGoLinterWarmup(workspaceRoot: string): boolean {
  const gobin = path.join(workspaceRoot, '.devbox', 'gobin');
  for (const bin of ['staticcheck', 'golangci-lint', 'revive']) {
    const inGobin = fs.existsSync(path.join(gobin, bin));
    const inPath = resolveExecutable(bin).includes('/');
    if (!inGobin && !inPath) {
      return true;
    }
  }
  return false;
}

interface FastCheckBuilderContext {
  readonly workspaceRoot: string;
  readonly plan: AffectedPlan;
  readonly nx: string;
  readonly parallelFlag: string;
  readonly nxEnv: Readonly<Record<string, string>>;
  readonly wantLint: boolean;
  readonly wantTypecheck: boolean;
  readonly wantTest: boolean;
  readonly prep: CommandInvocation[];
  readonly fastChecks: CommandInvocation[];
}

function addGoFastChecks(
  ctx: FastCheckBuilderContext,
  selectedGoLintDirs: readonly string[],
  selectedGoTestDirs: readonly string[],
): void {
  const runGoLint = ctx.wantLint && selectedGoLintDirs.length > 0;
  const runGoTest = ctx.wantTest && selectedGoTestDirs.length > 0;

  if (runGoLint && needsGoLinterWarmup(ctx.workspaceRoot)) {
    ctx.prep.push({
      cmd: resolveExecutable('bash'),
      args: [
        '-c',
        '. ./scripts/ensure_staticcheck.sh && . ./scripts/ensure_golangci_lint.sh && . ./scripts/ensure_revive.sh',
      ],
    });
  }

  const lintDirs = runGoLint ? selectedGoLintDirs : [];
  const testDirs = runGoTest ? selectedGoTestDirs : [];
  const lintSet = new Set(lintDirs);
  const testSet = new Set(testDirs);

  const sharedDirs = lintDirs.filter((d) => testSet.has(d));
  const lintOnlyDirs = lintDirs.filter((d) => !testSet.has(d));
  const testOnlyDirs = testDirs.filter((d) => !lintSet.has(d));

  if (sharedDirs.length > 0) {
    const projects = sharedDirs.map(goRelDirToProjectName).join(',');
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', '-t', 'lint,test', `--projects=${projects}`, ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }
  if (lintOnlyDirs.length > 0) {
    const projects = lintOnlyDirs.map(goRelDirToProjectName).join(',');
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', '-t', 'lint', `--projects=${projects}`, ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }
  if (testOnlyDirs.length > 0) {
    const projects = testOnlyDirs.map(goRelDirToProjectName).join(',');
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', '-t', 'test', `--projects=${projects}`, ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }
}

function addFrontendFastChecks(ctx: FastCheckBuilderContext): void {
  const { plan } = ctx;
  const feTargets: string[] = [];
  if (ctx.wantLint && plan.feLintNeeded) {
    feTargets.push('lint');
  }
  if (ctx.wantTypecheck && plan.feTypecheckNeeded) {
    feTargets.push('typecheck');
  }
  if (ctx.wantTest && plan.feTestFiles === 'all') {
    feTargets.push('test');
  }
  if (ctx.wantTest && plan.feEslintRuleTests) {
    feTargets.push('test-eslint-rules');
  }
  if (feTargets.length > 0) {
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', `-t=${feTargets.join(',')}`, '--projects=@simple-wiki/frontend', ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }
  if (ctx.wantTest && plan.feTestFiles !== 'all' && plan.feTestFiles.length > 0) {
    ctx.fastChecks.push({
      cmd: './scripts/run_fe_tests.sh',
      args: [...plan.feTestFiles],
      scopedFeTestFiles: [...plan.feTestFiles],
    });
  }
}

function addAuxProjectFastChecks(ctx: FastCheckBuilderContext): void {
  const { plan } = ctx;
  if (ctx.wantLint && plan.opengrepNeeded) {
    ctx.fastChecks.push({ cmd: ctx.nx, args: ['run', 'wiki-main:lint-opengrep'], extraEnv: ctx.nxEnv });
  }

  const extTargets: string[] = [];
  if (ctx.wantTypecheck && plan.extensionAffected) {
    extTargets.push('typecheck');
  }
  if (ctx.wantTest && plan.extensionAffected) {
    extTargets.push('test');
  }
  if (extTargets.length > 0) {
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', `-t=${extTargets.join(',')}`, '--projects=online-order-recorder', ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }

  const nxPluginCoreTouched =
    plan.changedFiles.includes('<all>') ||
    plan.changedFiles.some((f) => f.startsWith('tools/nx-plugin/') || f === '.markdownlintignore');
  const e2eSpecsTouched =
    !nxPluginCoreTouched && plan.changedFiles.some((f) => f.startsWith('e2e/tests/'));

  const nxPluginTargets: string[] = [];
  if (ctx.wantTypecheck && nxPluginCoreTouched) {
    nxPluginTargets.push('typecheck');
  }
  if (ctx.wantTest && nxPluginCoreTouched) {
    nxPluginTargets.push('test');
  } else if (ctx.wantTest && e2eSpecsTouched) {
    nxPluginTargets.push('test-slices');
  }
  if (nxPluginTargets.length > 0) {
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run-many', `-t=${nxPluginTargets.join(',')}`, '--projects=nx-plugin', ctx.parallelFlag],
      extraEnv: ctx.nxEnv,
    });
  }

  if (ctx.wantTest && plan.e2eUnitTestsNeeded) {
    ctx.fastChecks.push({
      cmd: ctx.nx,
      args: ['run', 'simple-wiki-e2e-tests:test-unit'],
      extraEnv: ctx.nxEnv,
    });
  }

  if (ctx.wantLint) {
    const existingMd = plan.markdownFiles.filter((f) => fs.existsSync(path.join(ctx.workspaceRoot, f)));
    if (existingMd.length > 0) {
      ctx.fastChecks.push({ cmd: resolveExecutable('markdownlint'), args: existingMd });
    }
  }
}

function buildBuildCommands(
  plan: AffectedPlan,
  nx: string,
  nxEnv: Record<string, string>,
): CommandInvocation[] {
  const cmds: CommandInvocation[] = [];
  if (plan.feBuildNeeded) {
    cmds.push({ cmd: nx, args: ['run', '@simple-wiki/frontend:build'], extraEnv: nxEnv });
  }
  if (plan.extensionAffected) {
    cmds.push({ cmd: nx, args: ['run', 'online-order-recorder:build'], extraEnv: nxEnv });
  }
  if (plan.wikiCliAffected) {
    cmds.push({ cmd: nx, args: ['run', 'wiki-cli:build'], extraEnv: nxEnv });
  }
  if (plan.goBuildNeeded) {
    cmds.push({ cmd: nx, args: ['run', 'wiki-main:build-e2e'], extraEnv: nxEnv });
  }
  return cmds;
}

export function rebalanceNxParallelism(
  invocations: readonly CommandInvocation[],
  totalParallel: number,
): CommandInvocation[] {
  const parallelBatches = invocations.filter((inv) =>
    inv.args.some((arg) => arg.startsWith('--parallel=')),
  );
  if (parallelBatches.length <= 1) {
    return [...invocations];
  }
  const perBatch = Math.max(2, Math.floor(totalParallel / parallelBatches.length));
  const replacementFlag = `--parallel=${perBatch}`;
  return invocations.map((inv) => {
    if (!inv.args.some((arg) => arg.startsWith('--parallel='))) {
      return inv;
    }
    return {
      ...inv,
      args: inv.args.map((arg) => (arg.startsWith('--parallel=') ? replacementFlag : arg)),
    };
  });
}

export function buildAffectedExecutionPlan(
  workspaceRoot: string,
  plan: AffectedPlan,
  goPackages: readonly GoPackageInfo[],
  opts: Pick<CliOptions, 'target' | 'parallel'> &
    Partial<Pick<CliOptions, 'e2eParallel' | 'skipE2E'>> & {
      goPackagesCacheFile?: string;
    },
): AffectedExecutionPlan {
  const nx = nxBin(workspaceRoot);
  const parallelFlag = `--parallel=${opts.parallel}`;
  const e2eParallelFlag = `--parallel=${opts.e2eParallel ?? defaultE2EParallel()}`;
  const runAll = opts.target === 'all';
  const wantLint = runAll || opts.target === 'lint';
  const wantTypecheck = runAll || opts.target === 'typecheck';
  const wantTest = runAll || opts.target === 'test';
  const wantE2E = !opts.skipE2E && (runAll || opts.target === 'e2e');
  const nxEnv: Record<string, string> = {
    NX_DAEMON: process.env['NX_DAEMON'] ?? 'false',
    SW_QUIET_HINTS: '1',
  };
  if (opts.goPackagesCacheFile) {
    nxEnv['SW_GO_PACKAGES_CACHE'] = opts.goPackagesCacheFile;
  }

  const goTestableByDir = new Set(goPackages.filter((p) => p.hasTests).map((p) => p.relDir));
  const selectedGoTestDirs =
    plan.goPackages === 'all'
      ? [...goTestableByDir]
      : plan.goPackages.filter((d) => goTestableByDir.has(d));
  const selectedGoLintDirs =
    plan.goLintPackages === 'all' ? goPackages.map((p) => p.relDir) : plan.goLintPackages;

  const prep: CommandInvocation[] = [];
  const fastChecks: CommandInvocation[] = [];
  const e2e: CommandInvocation[] = [];

  const builderCtx: FastCheckBuilderContext = {
    workspaceRoot,
    plan,
    nx,
    parallelFlag,
    nxEnv,
    wantLint,
    wantTypecheck,
    wantTest,
    prep,
    fastChecks,
  };

  addGoFastChecks(builderCtx, selectedGoLintDirs, selectedGoTestDirs);
  addFrontendFastChecks(builderCtx);
  addAuxProjectFastChecks(builderCtx);

  if (opts.target === 'build') {
    fastChecks.push(...buildBuildCommands(plan, nx, nxEnv));
  }

  if (wantE2E && plan.e2eSlices.length > 0) {
    e2e.push({
      cmd: nx,
      args: [
        'run-many',
        `-t=${plan.e2eSlices.join(',')}`,
        '--projects=simple-wiki-e2e-tests',
        e2eParallelFlag,
      ],
      extraEnv: nxEnv,
    });
  }

  return {
    prep,
    fastChecks: rebalanceNxParallelism(fastChecks, opts.parallel),
    e2e,
  };
}

export function buildAffectedCommands(
  workspaceRoot: string,
  plan: AffectedPlan,
  goPackages: readonly GoPackageInfo[],
  opts: Pick<CliOptions, 'target' | 'parallel'> & Partial<Pick<CliOptions, 'e2eParallel' | 'skipE2E'>>,
): CommandInvocation[] {
  const execPlan = buildAffectedExecutionPlan(workspaceRoot, plan, goPackages, opts);
  return [...execPlan.prep, ...execPlan.fastChecks, ...execPlan.e2e];
}

function spawnCommandAsync(cwd: string, invocation: CommandInvocation): Promise<number> {
  return new Promise<number>((resolve, reject) => {
    const child = spawn(invocation.cmd, [...invocation.args], {
      cwd,
      stdio: 'inherit',
      env: { ...process.env, ...invocation.extraEnv },
    });
    child.on('error', reject);
    child.on('close', (code) => resolve(code ?? 1));
  });
}

async function runInvocation(
  workspaceRoot: string,
  invocation: CommandInvocation,
  dryRun: boolean,
): Promise<number> {
  if (invocation.scopedFeTestFiles && invocation.scopedFeTestFiles.length > 0) {
    const cacheKey = computeScopedFeCacheKey(workspaceRoot, invocation.scopedFeTestFiles);
    if (!dryRun && hasScopedFeCacheHit(workspaceRoot, cacheKey)) {
      console.log(
        `\n==> [cache hit] Scoped FE tests (${invocation.scopedFeTestFiles.length} files) — unchanged since last green run`,
      );
      return 0;
    }
    console.log(`\n==> ${invocation.cmd} ${invocation.args.join(' ')}`);
    if (dryRun) {
      return 0;
    }
    const code = await spawnCommandAsync(workspaceRoot, invocation);
    if (code === 0) {
      recordScopedFeCacheHit(workspaceRoot, cacheKey);
    }
    return code;
  }

  console.log(`\n==> ${invocation.cmd} ${invocation.args.join(' ')}`);
  if (dryRun) {
    return 0;
  }
  return spawnCommandAsync(workspaceRoot, invocation);
}

export async function runSequential(
  workspaceRoot: string,
  invocations: readonly CommandInvocation[],
  dryRun: boolean,
): Promise<number> {
  const runAt = async (index: number): Promise<number> => {
    const inv = invocations[index];
    if (!inv) {
      return 0;
    }
    const code = await runInvocation(workspaceRoot, inv, dryRun);
    if (code !== 0) {
      return code;
    }
    return runAt(index + 1);
  };
  return runAt(0);
}

export async function runConcurrent(
  workspaceRoot: string,
  invocations: readonly CommandInvocation[],
  dryRun: boolean,
): Promise<number> {
  if (invocations.length <= 1) {
    return runSequential(workspaceRoot, invocations, dryRun);
  }
  const results = await Promise.all(
    invocations.map(async (inv) => ({
      inv,
      code: await runInvocation(workspaceRoot, inv, dryRun),
    })),
  );
  const failures = results.filter((r) => r.code !== 0);
  if (failures.length > 0) {
    process.stderr.write('\n=== FAILED concurrent checks ===\n');
    for (const f of failures) {
      process.stderr.write(`  - ${f.inv.cmd} ${f.inv.args.join(' ')} (exit ${f.code})\n`);
    }
    return failures[0]?.code ?? 1;
  }
  return 0;
}

function executeSingleSlice(
  workspaceRoot: string,
  sliceName: string,
  dryRun: boolean,
): Promise<number> {
  const slice = getE2ESliceByName(sliceName);
  const specArgs = slice.specs.map((s) => `tests/${s}`);
  const cmd = ['./scripts/run_e2e_slice.sh', slice.name, String(slice.port), slice.dataDir, ...specArgs];
  console.log(`\n==> [${slice.name}] ${cmd.join(' ')}`);
  if (dryRun) {
    return Promise.resolve(0);
  }
  return new Promise<number>((resolve, reject) => {
    const child = spawn(cmd[0] ?? '', cmd.slice(1), {
      cwd: workspaceRoot,
      stdio: 'inherit',
      env: process.env,
    });
    child.on('error', reject);
    child.on('close', (code) => resolve(code ?? 1));
  });
}

export async function runSlicesInParallel(
  workspaceRoot: string,
  sliceNames: readonly string[],
  parallel: number,
  dryRun: boolean,
): Promise<string[]> {
  if (sliceNames.length === 0) {
    console.log('No E2E slices specified.');
    return [];
  }
  const concurrency = Math.max(1, Math.min(parallel, sliceNames.length));
  const queue = [...sliceNames];
  const failures: string[] = [];

  const runNext = async (): Promise<void> => {
    const sliceName = queue.shift();
    if (!sliceName) {
      return;
    }
    const exitCode = await executeSingleSlice(workspaceRoot, sliceName, dryRun);
    if (exitCode !== 0) {
      failures.push(`${sliceName} (exit ${exitCode})`);
    }
    return runNext();
  };

  await Promise.all(Array.from({ length: concurrency }, () => runNext()));
  return failures;
}

async function main(): Promise<void> {
  const gitBin = resolveExecutable('git');
  const workspaceRoot = execFileSync(gitBin, ['rev-parse', '--show-toplevel'], {
    encoding: 'utf8',
  }).trim();

  const opts = parseArgs(process.argv.slice(2));

  if (opts.command === 'run-slices') {
    const failures = await runSlicesInParallel(
      workspaceRoot,
      opts.slices ?? [],
      opts.parallel,
      opts.dryRun,
    );
    if (failures.length > 0) {
      process.stderr.write(`\nE2E slice failures: ${failures.join(', ')}\n`);
      process.exit(1);
    }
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
    console.log(formatPlanOutput(plan, goPackages, opts));
    return;
  }

  console.log(formatHumanPlan(plan));

  const cacheDir = fs.mkdtempSync(path.join(os.tmpdir(), 'sw-nx-go-pkgs-'));
  const goPackagesCacheFile = path.join(cacheDir, 'go-packages.json');
  fs.writeFileSync(goPackagesCacheFile, JSON.stringify(goPackages));

  try {
    const execPlan = buildAffectedExecutionPlan(workspaceRoot, plan, goPackages, {
      ...opts,
      goPackagesCacheFile,
    });

    const prepCode = await runSequential(workspaceRoot, execPlan.prep, opts.dryRun);
    if (prepCode !== 0) {
      process.exit(prepCode);
    }
    const fastCode = await runConcurrent(workspaceRoot, execPlan.fastChecks, opts.dryRun);
    if (fastCode !== 0) {
      process.exit(fastCode);
    }
    const e2eCode = await runSequential(workspaceRoot, execPlan.e2e, opts.dryRun);
    if (e2eCode !== 0) {
      process.exit(e2eCode);
    }
  } finally {
    fs.rmSync(cacheDir, { recursive: true, force: true });
  }
}

if (import.meta.main) {
  await main();
}
