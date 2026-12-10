/**
 * E2E tests for ActionBar and Steps per-step labels (issue #1356, wiki-core@5).
 *
 * Verifies real Chromium layout geometry and live interaction:
 * - ActionBar pins primary to the right edge even when secondary is omitted.
 * - ActionBar places destructive on the far left, secondary on the left, and primary on the right.
 * - Steps with stepLabels shows the current step label, previews the next step on the primary
 *   button, and updates live when clicked.
 */
import { expect, test } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_action_bar';
const PAGE_LOAD_TIMEOUT_MS = 15000;

const ACTION_BAR_AND_STEPS_PROGRAM = [
 '$step = 1',
 'steps = Steps($step, 3, @Set($step, $step - 1), @Set($step, $step + 1), "Hamstring", ["Warm-up", "Leg Swings", "Forward Bend"])',
 'primaryOnly = ActionBar(Button("Next → Leg Swings", @Set($step, 2)))',
 'fullBar = ActionBar(Button("Finish", @Set($step, 3)), Button("Back", @Set($step, 1), "ghost"), Button("Reset", @Set($step, 1), "danger"))',
 'root = Card("ActionBar test", Stack([steps, primaryOnly, fullBar]))',
].join('\n');

function pageBody(program: string): string {
 return `Prose.\n\n\`\`\`wiki-page-app\n${program}\n\`\`\`\n`;
}

test.describe.serial('ActionBar and Steps stepLabels', () => {
 test.setTimeout(90000);

 test.beforeAll(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await setupPage(request, TEST_PAGE, pageBody(ACTION_BAR_AND_STEPS_PROGRAM));
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppService', 'ClearPageApp', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
 });

 test('aligns primary to the right edge even when secondary is omitted', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-card-title')).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });

  const geometry = await page.evaluate(() => {
   const hostEl = document.querySelector('wiki-page-app-host');
   const bars = hostEl?.shadowRoot?.querySelectorAll('.wiki-page-app-action-bar');
   const firstBar = bars?.[0];
   const primaryBtn = firstBar?.querySelector('.wiki-page-app-action-bar-primary button');
   if (!firstBar || !primaryBtn) return null;
   const barRect = firstBar.getBoundingClientRect();
   const btnRect = primaryBtn.getBoundingClientRect();
   return {
    barRightPx: barRect.right,
    btnRightPx: btnRect.right,
    btnLeftPx: btnRect.left,
    barCenterPx: barRect.left + barRect.width / 2,
   };
  });

  expect(geometry).not.toBeNull();
  expect(geometry!.btnRightPx).toBeCloseTo(geometry!.barRightPx, 0);
  expect(geometry!.btnLeftPx).toBeGreaterThan(geometry!.barCenterPx);
 });

 test('places destructive left, secondary after it, and primary on the right', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-card-title')).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });

  const positions = await page.evaluate(() => {
   const hostEl = document.querySelector('wiki-page-app-host');
   const bars = hostEl?.shadowRoot?.querySelectorAll('.wiki-page-app-action-bar');
   const secondBar = bars?.[1];
   const destructiveBtn = secondBar?.querySelector('.wiki-page-app-action-bar-destructive button');
   const secondaryBtn = secondBar?.querySelector('.wiki-page-app-action-bar-secondary button');
   const primaryBtn = secondBar?.querySelector('.wiki-page-app-action-bar-primary button');
   if (!destructiveBtn || !secondaryBtn || !primaryBtn) return null;
   return {
    destructiveLeftPx: destructiveBtn.getBoundingClientRect().left,
    secondaryLeftPx: secondaryBtn.getBoundingClientRect().left,
    primaryLeftPx: primaryBtn.getBoundingClientRect().left,
   };
  });

  expect(positions).not.toBeNull();
  expect(positions!.destructiveLeftPx).toBeLessThan(positions!.secondaryLeftPx);
  expect(positions!.secondaryLeftPx).toBeLessThan(positions!.primaryLeftPx);
 });

 test('renders Steps stepLabels and updates indicator and next label on click', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-steps-indicator')).toHaveText('step 1 of 3 — Warm-up', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  const nextBtn = host.locator('.wiki-page-app-steps-actions-primary button');
  await expect(nextBtn).toHaveText('Next → Leg Swings');

  await nextBtn.click();
  await expect(host.locator('.wiki-page-app-steps-indicator')).toHaveText('step 2 of 3 — Leg Swings', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(nextBtn).toHaveText('Next → Forward Bend', { timeout: PAGE_LOAD_TIMEOUT_MS });

  await nextBtn.click();
  await expect(host.locator('.wiki-page-app-steps-indicator')).toHaveText('step 3 of 3 — Forward Bend', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
  await expect(nextBtn).toHaveText('Finish', { timeout: PAGE_LOAD_TIMEOUT_MS });
 });
});
