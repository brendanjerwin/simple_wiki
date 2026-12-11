/**
 * E2E tests for Issues #1623 and #1625:
 * - Deterministic self-page frontmatter mutations via @Call(PatchFrontmatter)
 *   without invoking the LLM/chat channel.
 * - Automatic live refresh of active Query() bindings across top-level apps,
 *   /<page>/bare standalone mode, and inline openui widgets when underlying
 *   page frontmatter mutates.
 * - Security boundary: host-page pinning (ignoring args.page) and reserved
 *   namespace rejection (wiki.*).
 */
import { expect, test } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_pantry_live_sync';
const OTHER_PAGE = 'e2e_page_app_pantry_other';
const PAGE_LOAD_TIMEOUT_MS = 15000;

const TOP_APP_PROGRAM = [
 'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { pantry: { items: [] } } })',
 'items = fm.frontmatter.pantry.items',
 'outCount = @Count(@Filter(items, "status", "==", "out"))',
 'rows = @Each(items, "item", Flex([',
 '  Text(item.name + " [" + item.status + "]"),',
 '  Button("Mark Out " + item.name, Action([',
 '    @Call("api_v1_Frontmatter_PatchFrontmatter", {',
 '      path: "pantry.items",',
 '      match: { name: item.name },',
 '      merge: { status: "out" },',
 '    }),',
 '    @Notify("Marked " + item.name + " out", "success"),',
 '  ]), "secondary"),',
 '], "sm", "center", "between"))',
 'root = Card("Pantry Dashboard", Stack([',
 '  Stat("Out of Stock", outCount),',
 '  Stack(rows, "vertical", "sm"),',
 '], "vertical", "md"))',
].join('\n');

const INLINE_WIDGET_PROGRAM = [
 'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { pantry: { items: [] } } })',
 'olive = @Filter(fm.frontmatter.pantry.items, "name", "==", "Olive Oil")',
 'statusBadge = @Each(olive, "it", Badge("Inline Olive Oil: " + it.status))',
 'restockBtn = Button("Inline Restock Olive Oil", @Call("api_v1_Frontmatter_PatchFrontmatter", {',
 '  path: "pantry.items",',
 '  match: { name: "Olive Oil" },',
 '  merge: { status: "in_stock" },',
 '}), "primary")',
 'root = Card("Inline Quick Bar", Stack([Flex(statusBadge, "sm"), restockBtn], "vertical", "sm"))',
].join('\n');

const PAGE_BODY = [
 '# Pantry Inventory',
 '',
 '```wiki-page-app',
 TOP_APP_PROGRAM,
 '```',
 '',
 '## Quick Inline Controls',
 '',
 '```openui',
 INLINE_WIDGET_PROGRAM,
 '```',
 '',
].join('\n');

const INITIAL_FRONTMATTER = {
 pantry: {
  items: [
   { name: 'Olive Oil', category: 'Oils', status: 'in_stock' },
   { name: 'Chicken Breast', category: 'Proteins', status: 'in_stock' },
  ],
 },
};

test.describe.serial('Page app deterministic frontmatter mutations and live Query() auto-refresh', () => {
 test.setTimeout(90000);

 test.beforeAll(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: OTHER_PAGE });
  await setupPage(request, TEST_PAGE, PAGE_BODY);
  const fmResp = await callAPI(request, 'Frontmatter', 'MergeFrontmatter', {
   page: TEST_PAGE,
   frontmatter: INITIAL_FRONTMATTER,
  });
  expect(fmResp.status, fmResp.text).toBe(200);

  await setupPage(request, OTHER_PAGE, '# Other Page\n');
  const otherFmResp = await callAPI(request, 'Frontmatter', 'MergeFrontmatter', {
   page: OTHER_PAGE,
   frontmatter: { pantry: { note: 'untouched' } },
  });
  expect(otherFmResp.status, otherFmResp.text).toBe(200);
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppStateService', 'DeletePageAppState', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: OTHER_PAGE });
 });

 test('flips frontmatter deterministically via @Call and live-updates top-level and inline widgets without reload', async ({ page, request }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const topHost = page.locator('wiki-page-app-host:not([inline])');
  const inlineHost = page.locator('wiki-page-app-host[inline]');

  await expect(topHost.locator('.wiki-page-app-stat-value')).toHaveText('0', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(inlineHost.locator('.wiki-page-app-badge')).toHaveText('Inline Olive Oil: in_stock', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Tag BOTH live host instances so we verify neither is torn down or remounted.
  await page.evaluate(() => {
   const top = document.querySelector('wiki-page-app-host:not([inline])');
   const inline = document.querySelector('wiki-page-app-host[inline]');
   if (top) (top as unknown as { __sameInstanceMarker?: string }).__sameInstanceMarker = 'alive';
   if (inline) (inline as unknown as { __sameInstanceMarker?: string }).__sameInstanceMarker = 'alive';
  });

  // Click deterministic "Mark Out Olive Oil" button in top-level app.
  await topHost.locator('button.wiki-page-app-button', { hasText: 'Mark Out Olive Oil' }).click();

  // Toast confirms deterministic @Call + @Notify composition.
  await expect(topHost.locator('.wiki-page-app-toast')).toContainText('Marked Olive Oil out', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Both top-level Stat AND inline openui Badge update live in place without reload.
  await expect(topHost.locator('.wiki-page-app-stat-value')).toHaveText('1', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(inlineHost.locator('.wiki-page-app-badge')).toHaveText('Inline Olive Oil: out', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Both top-level AND inline host nodes stayed mounted (not remounted by page-auto-refresh).
  const markers = await page.evaluate(() => {
   const top = document.querySelector('wiki-page-app-host:not([inline])');
   const inline = document.querySelector('wiki-page-app-host[inline]');
   return {
    top: (top as unknown as { __sameInstanceMarker?: string } | null)?.__sameInstanceMarker,
    inline: (inline as unknown as { __sameInstanceMarker?: string } | null)?.__sameInstanceMarker,
   };
  });
  expect(markers.top).toBe('alive');
  expect(markers.inline).toBe('alive');

  // Verify the mutation persisted directly to frontmatter on disk.
  const gotFm = await callAPI(request, 'Frontmatter', 'GetFrontmatter', { page: TEST_PAGE });
  expect(gotFm.status).toBe(200);
  const items = (gotFm.json as { frontmatter?: { pantry?: { items?: Array<{ name: string; status: string }> } } })
   ?.frontmatter?.pantry?.items ?? [];
  expect(items.find((it) => it.name === 'Olive Oil')?.status).toBe('out');
 });

 test('auto-refreshes /<page>/bare standalone mode when frontmatter changes externally', async ({ page, request }) => {
  await page.goto(`/${TEST_PAGE}/bare`);

  const bareHost = page.locator('wiki-page-app-host');
  await expect(bareHost.locator('.wiki-page-app-stat-value')).toHaveText('1', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Simulate an external write from chat assistant or another device/tab.
  const patchResp = await callAPI(request, 'Frontmatter', 'PatchFrontmatter', {
   page: TEST_PAGE,
   path: 'pantry.items[name=Chicken Breast].status',
   value: 'out',
  });
  expect(patchResp.status, patchResp.text).toBe(200);

  // Bare mode has no <page-auto-refresh>, so this proves server-push DATA_CHANGED auto-refetch.
  await expect(bareHost.locator('.wiki-page-app-stat-value')).toHaveText('2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
 });

 test('syncs inline @Call mutation back into both top-level and inline widgets live', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const topHost = page.locator('wiki-page-app-host:not([inline])');
  const inlineHost = page.locator('wiki-page-app-host[inline]');

  await expect(topHost.locator('.wiki-page-app-stat-value')).toHaveText('2', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(inlineHost.locator('.wiki-page-app-badge')).toHaveText('Inline Olive Oil: out', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  // Click restock in the inline widget -> flips Olive Oil back to in_stock.
  await inlineHost.locator('button.wiki-page-app-button', { hasText: 'Inline Restock Olive Oil' }).click();

  await expect(inlineHost.locator('.wiki-page-app-badge')).toHaveText('Inline Olive Oil: in_stock', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(topHost.locator('.wiki-page-app-stat-value')).toHaveText('1', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
 });

 test('pins frontmatter writes to the host page and rejects reserved wiki.* writes', async ({ page, request }) => {
  const securityProgram = [
   'crossPageBtn = Button("Try Cross Page", @Call("api_v1_Frontmatter_MergeFrontmatter", { page: "' + OTHER_PAGE + '", frontmatter: { pantry: { note: "hijacked" } } }))',
   'reservedBtn = Button("Try Reserved", @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "wiki.hacked", value: true }))',
   'root = Card("Security", Stack([crossPageBtn, reservedBtn]))',
  ].join('\n');

  const setResp = await callAPI(request, 'PageAppService', 'SetPageApp', {
   page: TEST_PAGE,
   source: securityProgram,
  });
  expect(setResp.status, setResp.text).toBe(200);

  await page.goto(`/${TEST_PAGE}/bare`);
  const host = page.locator('wiki-page-app-host');
  await expect(host.locator('button.wiki-page-app-button', { hasText: 'Try Cross Page' })).toBeVisible({
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  await host.locator('button.wiki-page-app-button', { hasText: 'Try Cross Page' }).click();
  await expect.poll(async () => {
   const hostFm = await callAPI(request, 'Frontmatter', 'GetFrontmatter', { page: TEST_PAGE });
   return (hostFm.json as { frontmatter?: { pantry?: { note?: string } } })?.frontmatter?.pantry?.note;
  }, { timeout: PAGE_LOAD_TIMEOUT_MS }).toBe('hijacked');

  // OTHER_PAGE must remain completely untouched.
  const otherFm = await callAPI(request, 'Frontmatter', 'GetFrontmatter', { page: OTHER_PAGE });
  expect((otherFm.json as { frontmatter?: { pantry?: { note?: string } } })?.frontmatter?.pantry?.note).toBe('untouched');

  // Reserved wiki.* write must be rejected and surface error-display.
  await host.locator('button.wiki-page-app-button', { hasText: 'Try Reserved' }).click();
  await expect(host.locator('error-display')).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
 });
});
