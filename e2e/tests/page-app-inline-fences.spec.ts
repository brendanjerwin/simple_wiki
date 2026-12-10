/**
 * E2E tests for inline fenced page apps flowing with markdown prose
 * (```openui, ```openui-lang, ```wiki-page-app inline).
 *
 * Verifies:
 * - Multiple inline fenced apps render in-place between prose headings.
 * - Inline apps hide page-level chrome ("Remove the app").
 * - Program source never leaks into #rendered textContent.
 * - Sibling inline apps on the same page share persisted state and sync live.
 */
import { expect, test } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_inline_fences';
const PAGE_LOAD_TIMEOUT_MS = 15000;

const INLINE_PAGE_BODY = [
 '## Intro Section',
 '',
 'First prose paragraph before the first inline app.',
 '',
 '```openui',
 '$reps = 1',
 'root = Card("Inline Widget A", Stack([Text("A reps: " + $reps), Button("Add rep", @Set($reps, $reps + 1))]))',
 '```',
 '',
 '## Middle Section',
 '',
 'Middle prose paragraph sitting between the two inline apps.',
 '',
 '```wiki-page-app inline',
 '$reps = 1',
 'root = Card("Inline Widget B", Stat("Shared reps", $reps))',
 '```',
 '',
 '## Outro Section',
 '',
 'Trailing prose paragraph below the second inline app.',
 '',
].join('\n');

test.describe.serial('Inline fenced page apps', () => {
 test.setTimeout(90000);

 test.beforeAll(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await setupPage(request, TEST_PAGE, INLINE_PAGE_BODY);
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppStateService', 'DeletePageAppState', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
 });

 test('renders multiple inline fenced apps in-place between prose sections without leaking source', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const hosts = page.locator('wiki-page-app-host[inline]');
  await expect(hosts).toHaveCount(2, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(hosts.nth(0).locator('.wiki-page-app-card-title')).toHaveText('Inline Widget A', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(hosts.nth(1).locator('.wiki-page-app-card-title')).toHaveText('Inline Widget B', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Inline hosts omit page-level remove chrome.
  await expect(hosts.nth(0).locator('.wiki-page-app-remove')).toHaveCount(0);
  await expect(hosts.nth(1).locator('.wiki-page-app-remove')).toHaveCount(0);

  // Program source must never leak into #rendered textContent.
  const renderedText = await page.locator('#rendered').textContent();
  expect(renderedText).not.toContain('root = Card');

  // Verify exact vertical document-flow ordering: Intro < Host 0 < Middle < Host 1 < Outro.
  const tops = await page.evaluate(() => {
   const headings = Array.from(document.querySelectorAll('#rendered h2'));
   const intro = headings.find((h) => h.textContent?.includes('Intro Section'));
   const middle = headings.find((h) => h.textContent?.includes('Middle Section'));
   const outro = headings.find((h) => h.textContent?.includes('Outro Section'));
   const hostEls = Array.from(document.querySelectorAll('wiki-page-app-host[inline]'));
   if (!intro || !middle || !outro || hostEls.length < 2) return null;
   return {
    introTopPx: intro.getBoundingClientRect().top,
    host0TopPx: hostEls[0]!.getBoundingClientRect().top,
    middleTopPx: middle.getBoundingClientRect().top,
    host1TopPx: hostEls[1]!.getBoundingClientRect().top,
    outroTopPx: outro.getBoundingClientRect().top,
   };
  });

  expect(tops).not.toBeNull();
  expect(tops!.introTopPx).toBeLessThan(tops!.host0TopPx);
  expect(tops!.host0TopPx).toBeLessThan(tops!.middleTopPx);
  expect(tops!.middleTopPx).toBeLessThan(tops!.host1TopPx);
  expect(tops!.host1TopPx).toBeLessThan(tops!.outroTopPx);
 });

 test('syncs shared state live between sibling inline apps and persists across reload', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const hosts = page.locator('wiki-page-app-host[inline]');
  await expect(hosts.nth(0).locator('.wiki-page-app-text')).toHaveText('A reps: 1', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(hosts.nth(1).locator('.wiki-page-app-stat-value')).toHaveText('1', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  await hosts.nth(0).locator('button.wiki-page-app-button', { hasText: 'Add rep' }).click();
  await expect(hosts.nth(0).locator('.wiki-page-app-text')).toHaveText('A reps: 2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(hosts.nth(1).locator('.wiki-page-app-stat-value')).toHaveText('2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  await page.reload();
  await expect(hosts.nth(0).locator('.wiki-page-app-text')).toHaveText('A reps: 2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(hosts.nth(1).locator('.wiki-page-app-stat-value')).toHaveText('2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
 });
});
