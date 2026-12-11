/**
 * Minimal, deterministic POSIX-style glob matcher for repository-relative paths.
 * Supports `*` (within segment), `**` (across segments), and `?` (single char).
 */

const REGEX_CACHE = new Map<string, RegExp>();
const SPECIAL_REGEX_CHAR_RE = /[.+^${}()|[\]\\]/;

export function normalizeRepoPath(filePath: string): string {
  return filePath.replaceAll('\\', '/').replace(/^\.\//, '');
}

function consumeGlobToken(pattern: string, index: number): { token: string; advance: number } {
  const char = pattern[index];
  if (char === '*') {
    if (pattern[index + 1] !== '*') {
      return { token: '[^/]*', advance: 1 };
    }
    if (pattern[index + 2] === '/') {
      return { token: '(?:.*/)?', advance: 3 };
    }
    return { token: '.*', advance: 2 };
  }
  if (char === '?') {
    return { token: '[^/]', advance: 1 };
  }
  if (char !== undefined && SPECIAL_REGEX_CHAR_RE.test(char)) {
    return { token: `\\${char}`, advance: 1 };
  }
  return { token: char ?? '', advance: 1 };
}

export function globToRegExp(pattern: string): RegExp {
  const normalized = normalizeRepoPath(pattern);
  const cached = REGEX_CACHE.get(normalized);
  if (cached) {
    return cached;
  }

  let regexStr = '^';
  let i = 0;
  while (i < normalized.length) {
    const { token, advance } = consumeGlobToken(normalized, i);
    regexStr += token;
    i += advance;
  }
  regexStr += '$';

  const regex = new RegExp(regexStr);
  REGEX_CACHE.set(normalized, regex);
  return regex;
}

export function matchesGlob(filePath: string, pattern: string): boolean {
  return globToRegExp(pattern).test(normalizeRepoPath(filePath));
}

export function matchesAnyGlob(filePath: string, patterns: readonly string[]): boolean {
  const normalized = normalizeRepoPath(filePath);
  for (const pattern of patterns) {
    if (globToRegExp(pattern).test(normalized)) {
      return true;
    }
  }
  return false;
}
