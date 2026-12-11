/**
 * E2E workflow tests for page app clearing (issue #1272).
 *
 * ClearPageApp removes the page app from a page, leaving its prose. The
 * page returns to plain markdown: no host element, GetPageApp not found.
 */
import { expect, test } from '@playwright/test';
import { callAPI, counterProgram, getPageApp, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_clear';

const PAGE_LOAD_TIMEOUT_MS = 15000;
// Strictly below ConfirmationInterlockButton's 5000ms auto-disarm timeout so
// explicit Cancel/Escape assertions fail fast instead of passing via timeout.
const INTERLOCK_DISARM_TIMEOUT_MS = 3000;

function pageBody(program: string): string {
 return `Keep this prose paragraph after clearing.\n\n\`\`\`wiki-page-app\n${program}\n\`\`\`\n`;
}

test.describe.serial('Artifact clear', () => {
 test.setTimeout(90000);

 test.beforeEach(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await setupPage(request, TEST_PAGE, pageBody(counterProgram('Counter', '$n')));
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppService', 'ClearPageApp', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
 });

 test.describe('when ClearPageApp is called on a page with prose and a page app', () => {
  test('prose stays, the host is gone, and GetPageApp is NotFound', async ({ page, request }) => {
   // Sanity: page app present before the clear.
   const before = await getPageApp(request, TEST_PAGE);
   expect(before.status).toBe(200);

   const clearResp = await callAPI(request, 'PageAppService', 'ClearPageApp', {
    page: TEST_PAGE,
   });
   expect(clearResp.status).toBe(200);

   const after = await getPageApp(request, TEST_PAGE);
   expect(after.status).toBe(404);

   await page.goto(`/${TEST_PAGE}/view`);
   await expect(page.getByText('Keep this prose paragraph after clearing.')).toBeVisible({
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
   await expect(page.locator('wiki-page-app-host')).toHaveCount(0, {
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
  });
 });

 test.describe('when the user clicks Remove app in the page-app footer', () => {
  test('requires confirmation via the interlock before removing the app', async ({ page, request }) => {
   await page.goto(`/${TEST_PAGE}/view`);

   const host = page.locator('wiki-page-app-host');
   await expect(host.locator('.wiki-page-app-card-title')).toHaveText('Counter', {
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });

   const removeInterlock = host.locator('confirmation-interlock-button.wiki-page-app-remove');
   const trigger = removeInterlock.locator('.button-trigger');
   const popup = removeInterlock.locator('.confirm-popup');
   const yesButton = removeInterlock.locator('.button-yes');

   // First click arms the interlock without clearing the app; Cancel disarms.
   await trigger.click();
   await expect(popup).toBeVisible({ timeout: INTERLOCK_DISARM_TIMEOUT_MS });
   await expect(removeInterlock.locator('#confirm-label')).toContainText('Remove this app?');
   await removeInterlock.locator('.button-no').click();
   await expect(popup).not.toBeAttached({ timeout: INTERLOCK_DISARM_TIMEOUT_MS });
   await expect(host.locator('.wiki-page-app-card-title')).toHaveText('Counter');
   expect((await getPageApp(request, TEST_PAGE)).status).toBe(200);

   // Pressing Escape while focus is inside the popup also disarms without removing.
   await trigger.click();
   await expect(popup).toBeVisible({ timeout: INTERLOCK_DISARM_TIMEOUT_MS });
   await expect.poll(
    () => yesButton.evaluate((el) => (el.getRootNode() as ShadowRoot).activeElement === el),
    { timeout: INTERLOCK_DISARM_TIMEOUT_MS },
   ).toBe(true);
   await page.keyboard.press('Escape');
   await expect(popup).not.toBeAttached({ timeout: INTERLOCK_DISARM_TIMEOUT_MS });
   expect((await getPageApp(request, TEST_PAGE)).status).toBe(200);

   // Confirming removal clears the page app while preserving the page prose.
   await trigger.click();
   await expect(popup).toBeVisible({ timeout: INTERLOCK_DISARM_TIMEOUT_MS });
   await yesButton.click();

   await expect(host.locator('.plain-markdown-note')).toBeVisible({
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
   expect((await getPageApp(request, TEST_PAGE)).status).toBe(404);

   await page.reload();
   await expect(page.getByText('Keep this prose paragraph after clearing.')).toBeVisible({
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
   await expect(page.locator('wiki-page-app-host')).toHaveCount(0, {
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
  });
 });

 test.describe('when the page app is already cleared', () => {
  test('ClearPageApp is idempotent', async ({ request }) => {
   // The page app is already gone after the previous test; the fence must
   // also be gone from the body, so re-add it to exercise the clear path.
   const setupResp = await callAPI(
    request,
    'PageManagementService',
    'UpdateWholePage',
    { page: TEST_PAGE, newWholeMarkdown: pageBody(counterProgram('Counter', '$n')) },
   );
   expect(setupResp.status).toBe(200);

   const first = await callAPI(request, 'PageAppService', 'ClearPageApp', {
    page: TEST_PAGE,
   });
   expect(first.status, first.text).toBe(200);
   const second = await callAPI(request, 'PageAppService', 'ClearPageApp', {
    page: TEST_PAGE,
   });
   // Idempotent server returns success (200) or NotFound (404) — both mean
   // no page app remains.
   expect([200, 404]).toContain(second.status);
   const after = await getPageApp(request, TEST_PAGE);
   expect(after.status).toBe(404);
  });
 });
});