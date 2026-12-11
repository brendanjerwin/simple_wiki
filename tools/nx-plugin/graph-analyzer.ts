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
  return `go-${relDir.replace(/[^a-zA-Z0-9]+/g, '-')}`;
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

/**
 * Parses `go list -json ./...` output (concatenated JSON objects) into
 * first-party Go package metadata with internal dependency edges.
 */
export function parseGoListJson(rawJson: string): GoPackageInfo[] {
  const packages: GoPackageInfo[] = [];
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
        const slice = rawJson.slice(objStart, i + 1);
        objStart = -1;
        const parsed = JSON.parse(slice) as RawGoListPackage;
        const importPath = parsed.ImportPath ?? '';
        if (
          !importPath ||
          importPath.includes('/vendor/') ||
          importPath.includes('/gen/') ||
          importPath.endsWith('/extensions/online-order-recorder')
        ) {
          continue;
        }

        const relDir =
          importPath === GO_MODULE_PREFIX
            ? '.'
            : importPath.replace(`${GO_MODULE_PREFIX}/`, '');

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

        const hasTests =
          (parsed.TestGoFiles?.length ?? 0) + (parsed.XTestGoFiles?.length ?? 0) > 0;

        packages.push({
          importPath,
          relDir,
          nxProjectName: goRelDirToProjectName(relDir),
          internalDeps: [...internalDeps].sort(),
          importsGen,
          hasTests,
          isMain: parsed.Name === 'main',
        });
      }
    }
  }

  return packages.sort((a, b) => a.relDir.localeCompare(b.relDir));
}

export function discoverGoPackages(workspaceRoot: string): GoPackageInfo[] {
  try {
    const raw = execFileSync('go', ['list', '-json', './...'], {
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

/**
 * Given a set of directly changed Go package relDirs, returns all transitively
 * dependent Go package relDirs (inclusive).
 */
export function computeAffectedGoPackages(
  packages: readonly GoPackageInfo[],
  changedRelDirs: ReadonlySet<string>,
): Set<string> {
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

  const visited = new Set<string>();
  const queue = [...changedRelDirs];
  while (queue.length > 0) {
    const current = queue.pop();
    if (current === undefined || visited.has(current)) {
      continue;
    }
    visited.add(current);
    const dependents = reverseDeps.get(current);
    if (dependents) {
      for (const dep of dependents) {
        if (!visited.has(dep)) {
          queue.push(dep);
        }
      }
    }
  }
  return visited;
}

const IMPORT_RE =
  /(?:import|export)\s+(?:type\s+)?(?:[\s\S]*?\s+from\s+)?['"](\.[^'"]+)['"]|import\(\s*['"](\.[^'"]+)['"]\s*\)/g;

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
      if (FE_SKIP_DIRS.has(entry.name)) {
        continue;
      }
      walkTsFiles(path.join(dir, entry.name), workspaceRoot, out);
    } else if (entry.isFile() && entry.name.endsWith('.ts') && !entry.name.endsWith('.d.ts')) {
      out.push(normalizeRepoPath(path.relative(workspaceRoot, path.join(dir, entry.name))));
    }
  }
}

export function buildFrontendImportGraph(workspaceRoot: string): FrontendImportGraph {
  const jsRoot = path.join(workspaceRoot, 'static', 'js');
  const allFiles: string[] = [];
  walkTsFiles(jsRoot, workspaceRoot, allFiles);
  allFiles.sort();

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

    const fullPath = path.join(workspaceRoot, relFile);
    const content = fs.readFileSync(fullPath, 'utf8');
    IMPORT_RE.lastIndex = 0;

    let match: RegExpExecArray | null;
    while ((match = IMPORT_RE.exec(content)) !== null) {
      const specifier = match[1] ?? match[2];
      if (!specifier) {
        continue;
      }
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
      if (!target || target === relFile) {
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
  const visited = new Set<string>();
  const queue = changedFiles.map(normalizeRepoPath);

  while (queue.length > 0) {
    const current = queue.pop();
    if (current === undefined || visited.has(current)) {
      continue;
    }
    visited.add(current);
    const rev = graph.reverseImports.get(current);
    if (rev) {
      for (const importer of rev) {
        if (!visited.has(importer)) {
          queue.push(importer);
        }
      }
    }
  }

  return visited;
}
