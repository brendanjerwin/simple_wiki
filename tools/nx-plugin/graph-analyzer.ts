import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { normalizeRepoPath } from './glob.ts';

export interface GoPackageInfo {
  readonly importPath: string;
  readonly relDir: string;
  readonly nxProjectName: string;
  readonly internalDeps: readonly string[]; // relDirs of internal Go deps
  readonly importsGen: boolean;
  readonly hasTests: boolean;
  readonly isMain: boolean;
}

export interface FrontendImportGraph {
  /** Map from repo-relative TS file -> repo-relative TS files that import it. */
  readonly reverseImports: ReadonlyMap<string, ReadonlySet<string>>;
  /** All test files under static/js (repo-relative). */
  readonly allTestFiles: readonly string[];
  /** All source files under static/js (repo-relative). */
  readonly allSourceFiles: readonly string[];
}

const GO_MODULE_PREFIX = 'github.com/brendanjerwin/simple_wiki';
const STANDARD_BIN_DIRS = ['/usr/bin', '/bin', '/usr/local/bin'];

export function sortAlphabetically(values: Iterable<string>): string[] {
  return [...values].toSorted((a, b) => a.localeCompare(b));
}

export function resolveExecutable(name: string): string {
  const pathDirs = (process.env['PATH'] ?? '').split(path.delimiter).filter(Boolean);
  for (const dir of [...pathDirs, ...STANDARD_BIN_DIRS]) {
    const candidate = path.join(dir, name);
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return name;
}

export function goRelDirToProjectName(relDir: string): string {
  if (relDir === '.' || relDir === '') {
    return 'wiki-main';
  }
  if (relDir === 'cmd/wiki-cli') {
    return 'wiki-cli';
  }
  if (relDir === 'eval') {
    return 'eval';
  }
  return `go-${relDir.replaceAll(/[^a-zA-Z0-9]+/g, '-')}`;
}

interface RawGoListPackage {
  ImportPath?: string;
  Name?: string;
  Imports?: string[];
  TestImports?: string[];
  XTestImports?: string[];
  TestGoFiles?: string[];
  XTestGoFiles?: string[];
}

function splitConcatenatedJsonObjects(rawJson: string): string[] {
  const objects: string[] = [];
  let depth = 0;
  let inString = false;
  let escaped = false;
  let objStart = -1;

  for (let i = 0; i < rawJson.length; i++) {
    const ch = rawJson[i];
    if (inString) {
      if (escaped) {
        escaped = false;
      } else if (ch === '\\') {
        escaped = true;
      } else if (ch === '"') {
        inString = false;
      }
      continue;
    }

    if (ch === '"') {
      inString = true;
    } else if (ch === '{') {
      if (depth === 0) {
        objStart = i;
      }
      depth++;
    } else if (ch === '}') {
      depth--;
      if (depth === 0 && objStart >= 0) {
        objects.push(rawJson.slice(objStart, i + 1));
        objStart = -1;
      }
    }
  }
  return objects;
}

function isIncludedFirstPartyPackage(importPath: string): boolean {
  return (
    importPath.length > 0 &&
    !importPath.includes('/vendor/') &&
    !importPath.includes('/gen/') &&
    !importPath.endsWith('/extensions/online-order-recorder')
  );
}

function extractInternalDeps(
  parsed: RawGoListPackage,
  relDir: string,
): { internalDeps: string[]; importsGen: boolean } {
  const allImports = new Set<string>([
    ...(parsed.Imports ?? []),
    ...(parsed.TestImports ?? []),
    ...(parsed.XTestImports ?? []),
  ]);

  const internalDeps = new Set<string>();
  let importsGen = false;

  for (const imp of allImports) {
    if (!imp.startsWith(GO_MODULE_PREFIX)) {
      continue;
    }
    if (imp.includes('/gen/')) {
      importsGen = true;
      continue;
    }
    const depRelDir =
      imp === GO_MODULE_PREFIX ? '.' : imp.replace(`${GO_MODULE_PREFIX}/`, '');
    if (depRelDir !== relDir) {
      internalDeps.add(depRelDir);
    }
  }

  return { internalDeps: sortAlphabetically(internalDeps), importsGen };
}

function toGoPackageInfo(parsed: RawGoListPackage): GoPackageInfo | null {
  const importPath = parsed.ImportPath ?? '';
  if (!isIncludedFirstPartyPackage(importPath)) {
    return null;
  }

  const relDir =
    importPath === GO_MODULE_PREFIX
      ? '.'
      : importPath.replace(`${GO_MODULE_PREFIX}/`, '');
  const { internalDeps, importsGen } = extractInternalDeps(parsed, relDir);
  const hasTests =
    (parsed.TestGoFiles?.length ?? 0) + (parsed.XTestGoFiles?.length ?? 0) > 0;

  return {
    importPath,
    relDir,
    nxProjectName: goRelDirToProjectName(relDir),
    internalDeps,
    importsGen,
    hasTests,
    isMain: parsed.Name === 'main',
  };
}

/**
 * Parses `go list -json ./...` output (concatenated JSON objects) into
 * first-party Go package metadata with internal dependency edges.
 */
export function parseGoListJson(rawJson: string): GoPackageInfo[] {
  const packages: GoPackageInfo[] = [];
  for (const chunk of splitConcatenatedJsonObjects(rawJson)) {
    const info = toGoPackageInfo(JSON.parse(chunk) as RawGoListPackage);
    if (info) {
      packages.push(info);
    }
  }
  return packages.toSorted((a, b) => a.relDir.localeCompare(b.relDir));
}

export function discoverGoPackages(workspaceRoot: string): GoPackageInfo[] {
  const cachedFile = process.env['SW_GO_PACKAGES_CACHE'];
  if (cachedFile && fs.existsSync(cachedFile)) {
    const parsed = JSON.parse(fs.readFileSync(cachedFile, 'utf8')) as unknown;
    if (Array.isArray(parsed)) {
      return parsed as GoPackageInfo[];
    }
  }
  try {
    const goBin = resolveExecutable('go');
    const raw = execFileSync(goBin, ['list', '-json', './...'], {
      cwd: workspaceRoot,
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
    });
    return parseGoListJson(raw);
  } catch (err: unknown) {
    // Allow JS-only CI runners (without Go installed) to load the Nx plugin
    // for frontend/extension/e2e targets cleanly.
    const code = (err as NodeJS.ErrnoException).code;
    if (code === 'ENOENT') {
      return [];
    }
    throw err;
  }
}

function buildReverseGoDepMap(packages: readonly GoPackageInfo[]): Map<string, Set<string>> {
  const reverseDeps = new Map<string, Set<string>>();
  for (const pkg of packages) {
    for (const dep of pkg.internalDeps) {
      let set = reverseDeps.get(dep);
      if (!set) {
        set = new Set<string>();
        reverseDeps.set(dep, set);
      }
      set.add(pkg.relDir);
    }
  }
  return reverseDeps;
}

function walkReverseGraph(
  reverseMap: ReadonlyMap<string, ReadonlySet<string>>,
  seeds: Iterable<string>,
): Set<string> {
  const visited = new Set<string>();
  const queue = [...seeds];
  while (queue.length > 0) {
    const current = queue.pop();
    if (current === undefined || visited.has(current)) {
      continue;
    }
    visited.add(current);
    const dependents = reverseMap.get(current);
    if (!dependents) {
      continue;
    }
    for (const dep of dependents) {
      if (!visited.has(dep)) {
        queue.push(dep);
      }
    }
  }
  return visited;
}

/**
 * Given a set of directly changed Go package relDirs, returns all transitively
 * dependent Go package relDirs (inclusive).
 */
export function computeAffectedGoPackages(
  packages: readonly GoPackageInfo[],
  changedRelDirs: ReadonlySet<string>,
): Set<string> {
  return walkReverseGraph(buildReverseGoDepMap(packages), changedRelDirs);
}

// Simple linear regexes (zero super-linear backtracking):
// 1. `... from './foo'` / `... from "../bar"`
// 2. `import './foo'` / `import('./foo')`
const FROM_SPECIFIER_RE = /\bfrom\s+['"](\.[^'"]+)['"]/g;
const DIRECT_IMPORT_RE = /\bimport\s*\(?\s*['"](\.[^'"]+)['"]/g;

export function extractRelativeImportSpecifiers(content: string): string[] {
  const specifiers = new Set<string>();
  for (const re of [FROM_SPECIFIER_RE, DIRECT_IMPORT_RE]) {
    re.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = re.exec(content)) !== null) {
      const specifier = match[1];
      if (specifier) {
        specifiers.add(specifier);
      }
    }
  }
  return sortAlphabetically(specifiers);
}

const FE_SKIP_DIRS = new Set([
  'node_modules',
  'dist',
  'coverage',
  '.storybook',
  'storybook-static',
  'eslint-rules',
  'gen',
]);

function walkTsFiles(dir: string, workspaceRoot: string, out: string[]): void {
  if (!fs.existsSync(dir)) {
    return;
  }
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!FE_SKIP_DIRS.has(entry.name)) {
        walkTsFiles(path.join(dir, entry.name), workspaceRoot, out);
      }
    } else if (entry.isFile() && entry.name.endsWith('.ts') && !entry.name.endsWith('.d.ts')) {
      out.push(normalizeRepoPath(path.relative(workspaceRoot, path.join(dir, entry.name))));
    }
  }
}

function resolveImportTarget(
  relFile: string,
  specifier: string,
  fileSet: ReadonlySet<string>,
): string | undefined {
  const resolvedBase = normalizeRepoPath(
    path.posix.normalize(path.posix.join(path.posix.dirname(relFile), specifier)),
  );
  const candidates = [
    resolvedBase.replace(/\.js$/, '.ts'),
    resolvedBase,
    `${resolvedBase}.ts`,
    `${resolvedBase}/index.ts`,
  ];
  const target = candidates.find((c) => fileSet.has(c));
  return target && target !== relFile ? target : undefined;
}

export function buildFrontendImportGraph(workspaceRoot: string): FrontendImportGraph {
  const jsRoot = path.join(workspaceRoot, 'static', 'js');
  const rawFiles: string[] = [];
  walkTsFiles(jsRoot, workspaceRoot, rawFiles);
  const allFiles = sortAlphabetically(rawFiles);

  const fileSet = new Set(allFiles);
  const reverseImports = new Map<string, Set<string>>();
  const allTestFiles: string[] = [];
  const allSourceFiles: string[] = [];

  for (const relFile of allFiles) {
    if (relFile.endsWith('.test.ts')) {
      allTestFiles.push(relFile);
    } else if (!relFile.endsWith('.stories.ts')) {
      allSourceFiles.push(relFile);
    }

    const content = fs.readFileSync(path.join(workspaceRoot, relFile), 'utf8');
    for (const specifier of extractRelativeImportSpecifiers(content)) {
      const target = resolveImportTarget(relFile, specifier, fileSet);
      if (!target) {
        continue;
      }
      let rev = reverseImports.get(target);
      if (!rev) {
        rev = new Set<string>();
        reverseImports.set(target, rev);
      }
      rev.add(relFile);
    }
  }

  return {
    reverseImports,
    allTestFiles,
    allSourceFiles,
  };
}

/**
 * Given directly changed repo-relative files under `static/js/`, walks the
 * reverse TS import graph to find all transitively affected TS files.
 */
export function computeTransitiveFrontendDependents(
  graph: FrontendImportGraph,
  changedFiles: readonly string[],
): Set<string> {
  return walkReverseGraph(graph.reverseImports, changedFiles.map(normalizeRepoPath));
}
