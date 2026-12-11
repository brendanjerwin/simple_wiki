/**
 * Pure runtime functions registered in the wiki OpenUI Lang library
 * (`@Pluck`, `@Search`, `@Unique`, `@GroupBy`, `@Find`, `@Slice`, `@Join`,
 * `@Concat`, `@Includes`, `@Today`, `@Now`, `@Lower`, `@Upper`, `@Trim`).
 *
 * Kept pure and dependency-free so expressions remain deterministic and easy
 * to test in isolation.
 */

const MAX_SEARCH_OBJECT_DEPTH = 4;

/** Resolve a dot-separated field path on an unknown value (returns undefined if missing). */
export function resolveFieldPath(item: unknown, field: string): unknown {
 if (field === '') return undefined;
 const segments = field.split('.');
 let cur: unknown = item;
 for (const seg of segments) {
  if (cur == null || typeof cur !== 'object' || !Object.hasOwn(cur, seg)) {
   return undefined;
  }
  cur = Reflect.get(cur, seg);
 }
 return cur;
}

/** Extract a dot-separated field from each object in an array, omitting null/undefined. */
export function pluckArray(array: unknown, field: unknown): unknown[] {
 if (!Array.isArray(array) || typeof field !== 'string' || field === '') return [];
 const out: unknown[] = [];
 for (const item of array) {
  const value = resolveFieldPath(item, field);
  if (value !== undefined && value !== null) {
   out.push(value);
  }
 }
 return out;
}

function scalarMatchesNeedle(value: unknown, needle: string): boolean {
 if (typeof value === 'string') return value.toLowerCase().includes(needle);
 if (typeof value === 'number' || typeof value === 'boolean') {
  return String(value).toLowerCase().includes(needle);
 }
 return false;
}

function valueContainsNeedle(value: unknown, needle: string, depth: number): boolean {
 if (value == null) return false;
 if (scalarMatchesNeedle(value, needle)) return true;
 if (depth >= MAX_SEARCH_OBJECT_DEPTH || typeof value !== 'object') return false;
 const children = Array.isArray(value) ? value : Object.values(value);
 for (const child of children) {
  if (valueContainsNeedle(child, needle, depth + 1)) return true;
 }
 return false;
}

function normalizeSearchFields(fields: unknown): string[] | null {
 if (typeof fields === 'string' && fields !== '') return [fields];
 if (Array.isArray(fields)) {
  const valid = fields.filter((f): f is string => typeof f === 'string' && f !== '');
  return valid.length > 0 ? valid : null;
 }
 return null;
}

function normalizeQueryNeedle(query: unknown): string {
 if (typeof query === 'string') return query.trim().toLowerCase();
 if (typeof query === 'number' || typeof query === 'boolean') return String(query).trim().toLowerCase();
 return '';
}

/**
 * Case-insensitive substring search across an array of objects or scalars.
 * When `fields` is provided (a dot-path string or array of dot-paths), checks
 * only those fields; otherwise searches all scalar values on each element.
 */
export function searchArray(array: unknown, query: unknown, fields?: unknown): unknown[] {
 if (!Array.isArray(array)) return [];
 const needle = normalizeQueryNeedle(query);
 if (needle === '') return [...array];

 const fieldPaths = normalizeSearchFields(fields);
 return array.filter((item) => {
  if (fieldPaths !== null) {
   return fieldPaths.some((path) => valueContainsNeedle(resolveFieldPath(item, path), needle, 0));
  }
  return valueContainsNeedle(item, needle, 0);
 });
}

function dedupeKey(value: unknown): string {
 if (value === null) return 'null';
 if (typeof value === 'string') return `s:${value}`;
 if (typeof value === 'number' || typeof value === 'boolean') return `${typeof value}:${String(value)}`;
 try {
  return `o:${JSON.stringify(value)}`;
 } catch {
  return `u:${Object.prototype.toString.call(value)}`;
 }
}

/**
 * Deduplicate an array (or values plucked from `field`), preserving first-seen order.
 */
export function uniqueArray(array: unknown, field?: unknown): unknown[] {
 if (!Array.isArray(array)) return [];
 const source = typeof field === 'string' && field !== '' ? pluckArray(array, field) : array;
 const seen = new Set<string>();
 const out: unknown[] = [];
 for (const item of source) {
  const key = dedupeKey(item);
  if (seen.has(key)) continue;
  seen.add(key);
  out.push(item);
 }
 return out;
}

export interface GroupByBucket {
 key: string;
 items: unknown[];
 count: number;
}

function stringifyScalar(value: unknown): string {
 if (typeof value === 'string') return value;
 if (typeof value === 'number' || typeof value === 'boolean') return String(value);
 return '';
}

/**
 * Group an array of objects by a dot-separated field, preserving first-seen
 * group order and returning `{ key, items, count }` buckets.
 */
export function groupByArray(array: unknown, field: unknown): GroupByBucket[] {
 if (!Array.isArray(array) || typeof field !== 'string' || field === '') return [];
 const buckets = new Map<string, GroupByBucket>();
 for (const item of array) {
  const key = stringifyScalar(resolveFieldPath(item, field));
  let bucket = buckets.get(key);
  if (bucket === undefined) {
   bucket = { key, items: [], count: 0 };
   buckets.set(key, bucket);
  }
  bucket.items.push(item);
  bucket.count = bucket.items.length;
 }
 return Array.from(buckets.values());
}

/**
 * Return the first object in an array whose dot-separated `field` strictly
 * equals `value`, or `null` if no element matches.
 */
export function findInArray(array: unknown, field: unknown, value: unknown): unknown {
 if (!Array.isArray(array) || typeof field !== 'string' || field === '') return null;
 for (const item of array) {
  if (resolveFieldPath(item, field) === value) {
   return item;
  }
 }
 return null;
}

/** Slice an array from `start` to optional `end`. */
export function sliceArray(array: unknown, start: unknown, end?: unknown): unknown[] {
 if (!Array.isArray(array)) return [];
 const startIdx = typeof start === 'number' && Number.isFinite(start) ? Math.trunc(start) : 0;
 const endIdx = typeof end === 'number' && Number.isFinite(end) ? Math.trunc(end) : undefined;
 return array.slice(startIdx, endIdx);
}

/** Join non-null array items into a string with `separator` (default `", "`). */
export function joinArray(array: unknown, separator?: unknown): string {
 if (!Array.isArray(array)) return '';
 const sep = typeof separator === 'string' ? separator : ', ';
 return array
  .filter((item) => item !== null && item !== undefined)
  .map((item) => (typeof item === 'object' ? JSON.stringify(item) : stringifyScalar(item)))
  .join(sep);
}

function toArrayElements(value: unknown): unknown[] {
 if (Array.isArray(value)) return value;
 if (value == null) return [];
 return [value];
}

/** Concatenate two arrays (wrapping a single non-null side) or two scalars as strings. */
export function concatValues(a: unknown, b: unknown): unknown {
 if (Array.isArray(a) || Array.isArray(b)) {
  return [...toArrayElements(a), ...toArrayElements(b)];
 }
 return stringifyScalar(a) + stringifyScalar(b);
}

/** Return true if `haystack` (array or string) includes `needle`. */
export function includesValue(haystack: unknown, needle: unknown): boolean {
 if (Array.isArray(haystack)) {
  return haystack.includes(needle);
 }
 if (typeof haystack === 'string') {
  if (needle == null) return false;
  return haystack.includes(stringifyScalar(needle));
 }
 return false;
}

/** Return the local calendar date formatted as `YYYY-MM-DD`. */
export function todayIso(now: Date = new Date()): string {
 const year = String(now.getFullYear()).padStart(4, '0');
 const month = String(now.getMonth() + 1).padStart(2, '0');
 const day = String(now.getDate()).padStart(2, '0');
 return `${year}-${month}-${day}`;
}

/** Return the current UTC timestamp formatted as an ISO-8601 string. */
export function nowIso(now: Date = new Date()): string {
 return now.toISOString();
}

/** Lowercase a string (non-strings return `""`). */
export function lowerString(text: unknown): string {
 return typeof text === 'string' ? text.toLowerCase() : '';
}

/** Uppercase a string (non-strings return `""`). */
export function upperString(text: unknown): string {
 return typeof text === 'string' ? text.toUpperCase() : '';
}

/** Trim leading and trailing whitespace from a string (non-strings return `""`). */
export function trimString(text: unknown): string {
 return typeof text === 'string' ? text.trim() : '';
}
