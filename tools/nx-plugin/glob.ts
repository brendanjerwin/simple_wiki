/**
 * Minimal, deterministic POSIX-style glob matcher for repository-relative paths.
 * Supports `*` (within segment), `**` (across segments), and `?` (single char).
 */

const REGEX_CACHE = new Map<string, RegExp>();

export function normalizeRepoPath(filePath: string): string {
  return filePath.replace(/\\/g, '/').replace(/^\.\//, '');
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
    const char = normalized[i];
    if (char === '*') {
      if (normalized[i + 1] === '*') {
        if (normalized[i + 2] === '/') {
          regexStr += '(?:.*/)?';
          i += 3;
        } else {
          regexStr += '.*';
          i += 2;
        }
      } else {
        regexStr += '[^/]*';
        i += 1;
      }
    } else if (char === '?') {
      regexStr += '[^/]';
      i += 1;
    } else if (char !== undefined && /[.+^${}()|[\]\\]/.test(char)) {
      regexStr += `\\${char}`;
      i += 1;
    } else {
      regexStr += char ?? '';
      i += 1;
    }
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
