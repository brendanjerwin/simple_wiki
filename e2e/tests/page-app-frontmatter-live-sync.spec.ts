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
const CRUD_PAGE = 'e2e_page_app_crud_and_sync';
const INDEX_DASHBOARD_PAGE = 'e2e_page_app_index_dashboard';
const INDEX_ITEM_PAGE = 'e2e_page_app_index_recipe_item';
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
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: CRUD_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: INDEX_DASHBOARD_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: INDEX_ITEM_PAGE });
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
  await callAPI(request, 'PageAppStateService', 'DeletePageAppState', { page: CRUD_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: OTHER_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: CRUD_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: INDEX_DASHBOARD_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: INDEX_ITEM_PAGE });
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

 test('supports PatchFrontmatter CRUD (append, increment+min, remove), $value in @Call, @Search, and ChecklistService live mutations', async ({ page, request }) => {
  const crudProgram = [
   '$q = ""',
   'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { pantry: { items: [] } } })',
   'cl = Query("api_v1_ChecklistService_ListItems", { listName: "shopping" }, { checklist: { items: [] } })',
   'filtered = @Search(fm.frontmatter.pantry.items, $q, ["name", "category"])',
   'itemRows = @Each(filtered, "item", Flex([',
   '  Text(item.name + " qty=" + item.qty + " [" + item.status + "]"),',
   '  Select("Status " + item.name, item.status, @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, merge: { status: $value } }), ["in_stock", "low", "out"]),',
   '  Button("Inc " + item.name, @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, field: "qty", increment: 1 }), "secondary"),',
   '  Button("Dec " + item.name, @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, field: "qty", increment: -5, min: 0 }), "secondary"),',
   '  Button("Remove " + item.name, @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, remove: true }), "danger"),',
   '], "sm", "center", "between"))',
   'shopRows = @Each(cl.checklist.items, "ci", Flex([',
   '  Text("Shop: " + ci.text + " checked=" + ci.checked),',
   '  Button("Toggle " + ci.text, @Call("api_v1_ChecklistService_ToggleItem", { listName: "shopping", uid: ci.uid }), "secondary"),',
   '], "sm", "center", "between"))',
   'root = Card("Empowered Pantry", Stack([',
   '  Input("Search items", $q, @Set($q, $value)),',
   '  Button("Add Butter", @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", append: { name: "Butter", category: "Dairy", status: "in_stock", qty: 1 } }), "primary"),',
   '  Stack(itemRows, "vertical", "sm"),',
   '  Divider(),',
   '  Button("Add Milk To Shopping", @Call("api_v1_ChecklistService_AddItem", { listName: "shopping", text: "Oat Milk" }), "secondary"),',
   '  Stack(shopRows, "vertical", "sm"),',
   '], "vertical", "sm"))',
  ].join('\n');

  await setupPage(request, CRUD_PAGE, '# Empowered Pantry\n');
  const setResp = await callAPI(request, 'PageAppService', 'SetPageApp', { page: CRUD_PAGE, source: crudProgram });
  expect(setResp.status, setResp.text).toBe(200);
  const fmResp = await callAPI(request, 'Frontmatter', 'MergeFrontmatter', {
   page: CRUD_PAGE,
   frontmatter: {
    pantry: {
     items: [{ name: 'Olive Oil', category: 'Oils', status: 'in_stock', qty: 2 }],
    },
   },
  });
  expect(fmResp.status, fmResp.text).toBe(200);

  await page.goto(`/${CRUD_PAGE}/bare`);
  const host = page.locator('wiki-page-app-host');
  await expect(host).toContainText('Olive Oil qty=2 [in_stock]', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 1. Append Butter atomically via PatchFrontmatter append.
  await host.locator('button.wiki-page-app-button', { hasText: 'Add Butter' }).click();
  await expect(host).toContainText('Butter qty=1 [in_stock]', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 2. Increment Butter qty -> 2, then decrement by 5 with min: 0 -> clamps at 0.
  await host.locator('button.wiki-page-app-button', { hasText: 'Inc Butter' }).click();
  await expect(host).toContainText('Butter qty=2 [in_stock]', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await host.locator('button.wiki-page-app-button', { hasText: 'Dec Butter' }).click();
  await expect(host).toContainText('Butter qty=0 [in_stock]', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 3. Change Select status using live $value inside @Call(PatchFrontmatter).
  const butterSelect = host.locator('select.wiki-page-app-select').nth(1);
  await butterSelect.selectOption('out');
  await expect(host).toContainText('Butter qty=0 [out]', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 4. Case-insensitive @Search filter.
  const searchInput = host.locator('input.wiki-page-app-input');
  await searchInput.fill('dairy');
  await searchInput.dispatchEvent('change');
  await expect(host).toContainText('Butter qty=0 [out]', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host).not.toContainText('Olive Oil qty=2');
  await searchInput.fill('');
  await searchInput.dispatchEvent('change');
  await expect(host).toContainText('Olive Oil qty=2', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 5. Remove Butter atomically via PatchFrontmatter remove.
  await host.locator('button.wiki-page-app-button', { hasText: 'Remove Butter' }).click();
  await expect(host).not.toContainText('Butter qty=0', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // 6. Self-page ChecklistService AddItem + ToggleItem live sync.
  await host.locator('button.wiki-page-app-button', { hasText: 'Add Milk To Shopping' }).click();
  await expect(host).toContainText('Shop: Oat Milk checked=false', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await host.locator('button.wiki-page-app-button', { hasText: 'Toggle Oat Milk' }).click();
  await expect(host).toContainText('Shop: Oat Milk checked=true', { timeout: PAGE_LOAD_TIMEOUT_MS });
 });

 test('syncs $state live across two open browser tabs via WatchPageApp STATE_CHANGED', async ({ browser, request }) => {
  const syncProgram = [
   '$tab = "All"',
   'root = Card("Live Tabs", Stack([',
   '  Text("Current Tab: " + $tab),',
   '  Button("Switch To Proteins", @Set($tab, "Proteins")),',
   ']))',
  ].join('\n');

  const setResp = await callAPI(request, 'PageAppService', 'SetPageApp', { page: CRUD_PAGE, source: syncProgram });
  expect(setResp.status, setResp.text).toBe(200);
  await callAPI(request, 'PageAppStateService', 'DeletePageAppState', { page: CRUD_PAGE });

  const context1 = await browser.newContext();
  const context2 = await browser.newContext();
  try {
   const tab1 = await context1.newPage();
   const tab2 = await context2.newPage();
   await tab1.goto(`/${CRUD_PAGE}/bare`);
   await tab2.goto(`/${CRUD_PAGE}/bare`);

   await expect(tab1.locator('wiki-page-app-host')).toContainText('Current Tab: All', { timeout: PAGE_LOAD_TIMEOUT_MS });
   await expect(tab2.locator('wiki-page-app-host')).toContainText('Current Tab: All', { timeout: PAGE_LOAD_TIMEOUT_MS });

   await tab1.locator('wiki-page-app-host button.wiki-page-app-button', { hasText: 'Switch To Proteins' }).click();
   await expect(tab1.locator('wiki-page-app-host')).toContainText('Current Tab: Proteins', { timeout: PAGE_LOAD_TIMEOUT_MS });
   await expect(tab2.locator('wiki-page-app-host')).toContainText('Current Tab: Proteins', { timeout: PAGE_LOAD_TIMEOUT_MS });
  } finally {
   await context1.close();
   await context2.close();
  }
 });

 test('auto-refreshes multi-page ListPagesByFrontmatter Query() via WatchSiteChanges when another page changes', async ({ page, request }) => {
  const indexProgram = [
   'recipes = Query("api_v1_SearchService_ListPagesByFrontmatter", { matchKey: "e2e_recipe_tag", matchValue: "dinner_sync_test", sortByKey: "title", frontmatterKeysToReturn: ["title"] }, { results: [] })',
   'recipeRows = @Each(recipes.results, "r", Text("Recipe: " + r.identifier))',
   'root = Card("Recipe Index", Stack([',
   '  Stat("Matching Recipes", @Count(recipes.results)),',
   '  Stack(recipeRows, "vertical", "sm"),',
   ']))',
  ].join('\n');

  await setupPage(request, INDEX_DASHBOARD_PAGE, '# Recipe Index\n');
  const setResp = await callAPI(request, 'PageAppService', 'SetPageApp', {
   page: INDEX_DASHBOARD_PAGE,
   source: indexProgram,
  });
  expect(setResp.status, setResp.text).toBe(200);

  await page.goto(`/${INDEX_DASHBOARD_PAGE}/bare`);
  const host = page.locator('wiki-page-app-host');
  await expect(host.locator('.wiki-page-app-stat-value')).toHaveText('0', { timeout: PAGE_LOAD_TIMEOUT_MS });

  // Create and tag a completely separate page — WatchSiteChanges pushes the change to the dashboard!
  await setupPage(request, INDEX_ITEM_PAGE, '# Weeknight Tacos\n');
  const tagResp = await callAPI(request, 'Frontmatter', 'MergeFrontmatter', {
   page: INDEX_ITEM_PAGE,
   frontmatter: { title: 'Weeknight Tacos', e2e_recipe_tag: 'dinner_sync_test' },
  });
  expect(tagResp.status, tagResp.text).toBe(200);

  await expect(host.locator('.wiki-page-app-stat-value')).toHaveText('1', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host).toContainText(`Recipe: ${INDEX_ITEM_PAGE}`, { timeout: PAGE_LOAD_TIMEOUT_MS });
 });
});
