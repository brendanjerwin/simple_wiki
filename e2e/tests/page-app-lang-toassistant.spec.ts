import { test, expect } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers.js';

// E2E: the page app↔agent channel (issue #1272 W3, migrated to pure AG-UI).
// @ToAssistant in a program dispatches simple-wiki:open-chat-panel (opening
// the page-chat-panel drawer) and delivers a chat message on the page via
// POST /api/agui/run — pinned end-to-end through the real transport.

const TEST_PAGE = 'e2e_page_app_toassistant';

const PROGRAM = [
 '$n = 0',
 'ask = Button("ask the assistant", @ToAssistant("please bump the counter"))',
 'root = Card("Counter", Stack([ask, Text("count: " + $n)]))',
 '',
].join('\n');

test.describe.serial('page app-lang-toassistant', () => {
 test.beforeEach(async ({ request }) => {
  await setupPage(request, TEST_PAGE, 'Prose about the counter app.\n\n```wiki-page-app\n' + PROGRAM + '```\n');
 });

 test.afterEach(async ({ request }) => {
  await callAPI(request, 'PageAppService', 'ClearPageApp', { page: TEST_PAGE }).catch(() => { });
 });

 test('a ToAssistant button press opens the chat panel and posts to /api/agui/run', async ({ page }) => {
  await page.route('**/api/agui/run', (route) => {
   void route.fulfill({
    status: 202,
    contentType: 'application/json',
    body: JSON.stringify({ threadId: TEST_PAGE, runId: 'run-toassistant-1' }),
   });
  });

  await page.goto(`/${TEST_PAGE}/view`);

  // Wait for the page app to render its button inside the host shadow DOM.
  await expect
   .poll(async () =>
    page.evaluate(() => {
     const el = document.querySelector('wiki-page-app-host');
     return el?.shadowRoot?.querySelector('button.wiki-page-app-button')?.textContent ?? '';
    }),
    { timeout: 15_000 }
   ).toContain('ask the assistant');

  // Pressing @ToAssistant opens the chat panel automatically and posts AG-UI RunAgentInput.
  const sentPromise = page.waitForRequest(
   (r) => r.url().includes('/api/agui/run') && r.method() === 'POST',
   { timeout: 15_000 },
  );
  await page.evaluate(() => {
   const el = document.querySelector('wiki-page-app-host');
   const btn = el?.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
   btn?.click();
  });
  const sent = await sentPromise;
  await expect(page.locator('page-chat-panel .panel.open')).toBeAttached({ timeout: 15_000 });

  const body = JSON.parse(sent.postData() ?? '{}') as {
   threadId?: string;
   messages?: Array<{ role?: string; content?: string }>;
  };
  expect(body.threadId).toBe(TEST_PAGE);
  expect(body.messages?.[0]?.role).toBe('user');
  expect(body.messages?.[0]?.content).toBe('please bump the counter');
 });
});