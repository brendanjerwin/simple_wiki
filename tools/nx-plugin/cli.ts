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
  maxShards: number;
  format: CliFormat;
  dryRun: boolean;
  all: boolean;
  noGo: boolean;
}

const VALID_TARGETS = new Set<CliTarget>(['all', 'test', 'lint', 'typecheck', 'e2e', 'build']);
const VALID_FORMATS = new Set<CliFormat>([
  'text',
  'json',
  'github-e2e-matrix',
  'go-packages',
  'fe-tests',
]);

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
  const eqIdx = arg.indexOf('=');
  if (eqIdx === -1) {
    return;
  }
  const key = arg.slice(0, eqIdx);
  const val = arg.slice(eqIdx + 1);
  applyKeyValueArg(opts, key, val);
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
    parallel: 4,
    maxShards: 6,
    format: 'text',
    dryRun: false,
    all: false,
    noGo: false,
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
  const feTestDesc = describeSelection(plan.feTestFiles, (f) => f.replace(/^static\/js\//, ''));
  const e2eDesc = plan.e2eSlices.length > 0 ? plan.e2eSlices.join(', ') : 'none';

  lines.push(
    '',
    'Affected Plan:',
    `  Go packages:       ${goDesc}`,
    `  Go build needed:   ${plan.goBuildNeeded}`,
    `  Wiki CLI affected: ${plan.wikiCliAffected}`,
    `  FE tests:          ${feTestDesc}`,
    `  FE lint/typecheck: lint=${plan.feLintNeeded}, typecheck=${plan.feTypecheckNeeded}, build=${plan.feBuildNeeded}`,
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
}

function nxBin(workspaceRoot: string): string {
  const local = path.join(workspaceRoot, 'node_modules', '.bin', 'nx');
  return fs.existsSync(local) ? local : 'nx';
}

function buildLintCommands(
  workspaceRoot: string,
  plan: AffectedPlan,
  selectedGoLintDirs: readonly string[],
  nx: string,
  parallelFlag: string,
  nxEnv: Record<string, string>,
): CommandInvocation[] {
  const cmds: CommandInvocation[] = [];
  if (plan.opengrepNeeded) {
    cmds.push({ cmd: nx, args: ['run', 'wiki-main:lint-opengrep'], extraEnv: nxEnv });
  }
  if (selectedGoLintDirs.length > 0) {
    cmds.push({
      cmd: resolveExecutable('bash'),
      args: [
        '-c',
        '. ./scripts/ensure_staticcheck.sh && . ./scripts/ensure_golangci_lint.sh && . ./scripts/ensure_revive.sh',
      ],
    });
    const goLintProjects = selectedGoLintDirs.map(goRelDirToProjectName).join(',');
    cmds.push({
      cmd: nx,
      args: ['run-many', '-t', 'lint', `--projects=${goLintProjects}`, parallelFlag],
      extraEnv: nxEnv,
    });
  }
  if (plan.feLintNeeded) {
    cmds.push({ cmd: nx, args: ['run', '@simple-wiki/frontend:lint'], extraEnv: nxEnv });
  }
  const existingMd = plan.markdownFiles.filter((f) => fs.existsSync(path.join(workspaceRoot, f)));
  if (existingMd.length > 0) {
    cmds.push({ cmd: resolveExecutable('markdownlint'), args: existingMd });
  }
  return cmds;
}

function buildTestCommands(
  plan: AffectedPlan,
  selectedGoTestDirs: readonly string[],
  nx: string,
  parallelFlag: string,
  nxEnv: Record<string, string>,
): CommandInvocation[] {
  const cmds: CommandInvocation[] = [];
  if (plan.changedFiles.some((f) => f.startsWith('tools/nx-plugin/') || f.startsWith('e2e/tests/'))) {
    cmds.push({ cmd: nx, args: ['run', 'nx-plugin:test'], extraEnv: nxEnv });
  }
  if (selectedGoTestDirs.length > 0) {
    const goTestProjects = selectedGoTestDirs.map(goRelDirToProjectName).join(',');
    cmds.push({
      cmd: nx,
      args: ['run-many', '-t', 'test', `--projects=${goTestProjects}`, parallelFlag],
      extraEnv: nxEnv,
    });
  }
  if (plan.feTestFiles === 'all') {
    cmds.push({ cmd: nx, args: ['run', '@simple-wiki/frontend:test'], extraEnv: nxEnv });
  } else if (plan.feTestFiles.length > 0) {
    cmds.push({ cmd: './scripts/run_fe_tests.sh', args: [...plan.feTestFiles] });
  }
  if (plan.feEslintRuleTests) {
    cmds.push({ cmd: nx, args: ['run', '@simple-wiki/frontend:test-eslint-rules'], extraEnv: nxEnv });
  }
  if (plan.extensionAffected) {
    cmds.push({ cmd: nx, args: ['run', 'online-order-recorder:test'], extraEnv: nxEnv });
  }
  if (plan.e2eUnitTestsNeeded) {
    cmds.push({ cmd: nx, args: ['run', 'simple-wiki-e2e-tests:test-unit'], extraEnv: nxEnv });
  }
  return cmds;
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

export function buildAffectedCommands(
  workspaceRoot: string,
  plan: AffectedPlan,
  goPackages: readonly GoPackageInfo[],
  opts: Pick<CliOptions, 'target' | 'parallel'>,
): CommandInvocation[] {
  const nx = nxBin(workspaceRoot);
  const parallelFlag = `--parallel=${opts.parallel}`;
  const runAll = opts.target === 'all';
  const nxEnv = { NX_DAEMON: process.env['NX_DAEMON'] ?? 'false' };

  const goTestableByDir = new Set(goPackages.filter((p) => p.hasTests).map((p) => p.relDir));
  const selectedGoTestDirs =
    plan.goPackages === 'all'
      ? [...goTestableByDir]
      : plan.goPackages.filter((d) => goTestableByDir.has(d));
  const selectedGoLintDirs =
    plan.goLintPackages === 'all' ? goPackages.map((p) => p.relDir) : plan.goLintPackages;

  const cmds: CommandInvocation[] = [];
  if (runAll || opts.target === 'lint') {
    cmds.push(...buildLintCommands(workspaceRoot, plan, selectedGoLintDirs, nx, parallelFlag, nxEnv));
  }
  if (runAll || opts.target === 'typecheck') {
    if (plan.feTypecheckNeeded) {
      cmds.push({ cmd: nx, args: ['run', '@simple-wiki/frontend:typecheck'], extraEnv: nxEnv });
    }
    if (plan.extensionAffected) {
      cmds.push({ cmd: nx, args: ['run', 'online-order-recorder:typecheck'], extraEnv: nxEnv });
    }
  }
  if (runAll || opts.target === 'test') {
    cmds.push(...buildTestCommands(plan, selectedGoTestDirs, nx, parallelFlag, nxEnv));
  }
  if (opts.target === 'build') {
    cmds.push(...buildBuildCommands(plan, nx, nxEnv));
  }
  if ((runAll || opts.target === 'e2e') && plan.e2eSlices.length > 0) {
    cmds.push({
      cmd: nx,
      args: [
        'run-many',
        `-t=${plan.e2eSlices.join(',')}`,
        '--projects=simple-wiki-e2e-tests',
        parallelFlag,
      ],
      extraEnv: nxEnv,
    });
  }
  return cmds;
}

function runCmd(cwd: string, invocation: CommandInvocation, dryRun: boolean): void {
  console.log(`\n==> ${invocation.cmd} ${invocation.args.join(' ')}`);
  if (dryRun) {
    return;
  }
  const res = spawnSync(invocation.cmd, [...invocation.args], {
    cwd,
    stdio: 'inherit',
    env: { ...process.env, ...invocation.extraEnv },
  });
  if (res.error) {
    throw res.error;
  }
  if (res.status !== 0) {
    process.exit(res.status ?? 1);
  }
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
  const commands = buildAffectedCommands(workspaceRoot, plan, goPackages, opts);
  for (const invocation of commands) {
    runCmd(workspaceRoot, invocation, opts.dryRun);
  }
}

if (import.meta.main) {
  await main();
}
