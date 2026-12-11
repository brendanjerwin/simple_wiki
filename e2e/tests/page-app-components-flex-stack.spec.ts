/**
 * E2E tests for wiki-core@8 flexbox layout controls (issue #1609):
 * - Stack(children, direction?, gap?, align?, justify?, wrap?)
 * - Flex(children, gap?, align?, justify?, wrap?, direction?)
 *
 * Verifies real Chromium layout geometry at both desktop (1280px) and mobile
 * phone (390px, < 520px) viewports:
 * - Stack([MicButton], "horizontal", "sm", "center", "center") centers on both desktop & mobile.
 * - Flex keeps compact rows ([Text, Badge], [Button, Button]) horizontal on mobile (< 520px)
 *   and wraps only when children actually overflow the container width.
 * - Plain horizontal Stack(..., "horizontal", "sm") and Stack(..., wrap=true) both stay
 *   horizontal on mobile (< 520px) and wrap naturally only when items overflow container width.
 * - Explicit Stack align="center" centers Buttons (overriding align-self: flex-start).
 */
import { expect, test } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_flex_stack';
const PAGE_LOAD_TIMEOUT_MS = 15000;
const DESKTOP_VIEWPORT = { width: 1280, height: 800 };
const MOBILE_VIEWPORT = { width: 390, height: 844 };

const FLEX_STACK_PROGRAM = [
 'voiceBtn = MicButton("Dictate")',
 'centeredMic = Stack([voiceBtn], "horizontal", "sm", "center", "center")',
 'itemHeader = Flex([Text("Chicken Breast"), Badge("Proteins")], "sm", "center", "between")',
 'itemActions = Flex([Button("Shop", undefined, "secondary"), Button("Restocked")], "sm")',
 'chipRow = Flex([Badge("Proteins"), Badge("Vegetables"), Badge("Condiments"), Badge("Dry Goods"), Badge("Beverages"), Badge("Spices")], "sm")',
 'wrapStack = Stack([Button("Wrap A", undefined, "secondary"), Button("Wrap B")], "horizontal", "sm", "center", "start", true)',
 'verticalCentered = Stack([Button("Centered CTA")], "vertical", "sm", "center")',
 'plainHorizontal = Stack([Button("Plain A", undefined, "secondary"), Button("Plain B")], "horizontal", "sm")',
 'plainOverflow = Stack([Badge("Pantry"), Badge("Produce"), Badge("Bakery"), Badge("Beverages"), Badge("Snacks"), Badge("Spices")], "horizontal", "sm")',
 'root = Card("Flex and Stack Layout", Stack([centeredMic, itemHeader, itemActions, chipRow, wrapStack, verticalCentered, plainHorizontal, plainOverflow], "vertical", "md"))',
].join('\n');

function pageBody(program: string): string {
 return `Prose.\n\n\`\`\`wiki-page-app\n${program}\n\`\`\`\n`;
}

test.describe.serial('Stack flexbox props and Flex container (wiki-core@8)', () => {
 test.setTimeout(90000);

 test.beforeAll(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await setupPage(request, TEST_PAGE, pageBody(FLEX_STACK_PROGRAM));
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppService', 'ClearPageApp', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
 });

 test('centers MicButton, centers vertical Stack Button, and keeps horizontal rows side-by-side on desktop', async ({ page }) => {
  await page.setViewportSize(DESKTOP_VIEWPORT);
  await page.goto(`/${TEST_PAGE}/view`);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-card-title')).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });

  const metrics = await page.evaluate(() => {
   const root = document.querySelector('wiki-page-app-host')?.shadowRoot;
   if (!root) return null;

   const mic = root.querySelector('wiki-page-app-mic-button');
   const micStack = mic?.closest('.wiki-page-app-stack');
   const centeredBtn = Array.from(root.querySelectorAll('button.wiki-page-app-button')).find(
    (b) => b.textContent?.trim() === 'Centered CTA',
   );
   const centeredStack = centeredBtn?.closest('.wiki-page-app-stack');
   const plainA = Array.from(root.querySelectorAll('button.wiki-page-app-button')).find(
    (b) => b.textContent?.trim() === 'Plain A',
   );
   const plainB = Array.from(root.querySelectorAll('button.wiki-page-app-button')).find(
    (b) => b.textContent?.trim() === 'Plain B',
   );

   if (!mic || !micStack || !centeredBtn || !centeredStack || !plainA || !plainB) {
    return null;
   }

   const micRect = mic.getBoundingClientRect();
   const micStackRect = micStack.getBoundingClientRect();
   const btnRect = centeredBtn.getBoundingClientRect();
   const centeredStackRect = centeredStack.getBoundingClientRect();
   const plainARect = plainA.getBoundingClientRect();
   const plainBRect = plainB.getBoundingClientRect();

   return {
    micCenterDeltaPx: Math.abs((micRect.left + micRect.width / 2) - (micStackRect.left + micStackRect.width / 2)),
    centeredBtnDeltaPx: Math.abs((btnRect.left + btnRect.width / 2) - (centeredStackRect.left + centeredStackRect.width / 2)),
    plainARightPx: plainARect.right,
    plainBLeftPx: plainBRect.left,
    plainTopDeltaPx: Math.abs(plainARect.top - plainBRect.top),
   };
  });

  expect(metrics).not.toBeNull();
  expect(metrics!.micCenterDeltaPx).toBeLessThan(3);
  expect(metrics!.centeredBtnDeltaPx).toBeLessThan(3);
  expect(metrics!.plainBLeftPx).toBeGreaterThan(metrics!.plainARightPx);
  expect(metrics!.plainTopDeltaPx).toBeLessThan(4);
 });

 test('keeps Flex and horizontal Stack rows side-by-side on mobile (< 520px), wraps overflowing badges, and centers MicButton', async ({ page }) => {
  await page.setViewportSize(MOBILE_VIEWPORT);
  await page.goto(`/${TEST_PAGE}/view`);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-card-title')).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });

  const metrics = await page.evaluate(() => {
   const root = document.querySelector('wiki-page-app-host')?.shadowRoot;
   if (!root) return null;

   const mic = root.querySelector('wiki-page-app-mic-button');
   const micStack = mic?.closest('.wiki-page-app-stack');

   const flexRows = Array.from(root.querySelectorAll('.wiki-page-app-flex'));
   const headerFlex = flexRows[0];
   const headerText = headerFlex?.querySelector('.wiki-page-app-text');
   const headerBadge = headerFlex?.querySelector('.wiki-page-app-badge');

   const actionsFlex = flexRows[1];
   const actionBtns = actionsFlex ? Array.from(actionsFlex.querySelectorAll('button.wiki-page-app-button')) : [];

   const chipFlex = flexRows[2];
   const chips = chipFlex ? Array.from(chipFlex.querySelectorAll('.wiki-page-app-badge')) : [];

   const buttons = Array.from(root.querySelectorAll('button.wiki-page-app-button'));
   const wrapA = buttons.find((b) => b.textContent?.trim() === 'Wrap A');
   const wrapB = buttons.find((b) => b.textContent?.trim() === 'Wrap B');
   const plainA = buttons.find((b) => b.textContent?.trim() === 'Plain A');
   const plainB = buttons.find((b) => b.textContent?.trim() === 'Plain B');
   const allBadges = Array.from(root.querySelectorAll('.wiki-page-app-badge'));
   const plainFirstBadge = allBadges.find((b) => b.textContent?.trim() === 'Pantry');
   const plainOverflowStack = plainFirstBadge?.closest('.wiki-page-app-stack');
   const plainOverflowBadges = plainOverflowStack
    ? Array.from(plainOverflowStack.querySelectorAll('.wiki-page-app-badge'))
    : [];
   const plainSecondBadge = plainOverflowBadges[1];
   const plainLastBadge = plainOverflowBadges.at(-1);

   if (
    !mic || !micStack || !headerFlex || !headerText || !headerBadge
    || actionBtns.length < 2 || chips.length < 6 || !wrapA || !wrapB || !plainA || !plainB
    || !plainFirstBadge || !plainSecondBadge || !plainLastBadge
   ) {
    return null;
   }

   const micRect = mic.getBoundingClientRect();
   const micStackRect = micStack.getBoundingClientRect();
   const headerFlexRect = headerFlex.getBoundingClientRect();
   const headerTextRect = headerText.getBoundingClientRect();
   const headerBadgeRect = headerBadge.getBoundingClientRect();
   const shopRect = actionBtns[0]!.getBoundingClientRect();
   const restockedRect = actionBtns[1]!.getBoundingClientRect();
   const firstChipRect = chips[0]!.getBoundingClientRect();
   const secondChipRect = chips[1]!.getBoundingClientRect();
   const lastChipRect = chips[chips.length - 1]!.getBoundingClientRect();
   const wrapARect = wrapA.getBoundingClientRect();
   const wrapBRect = wrapB.getBoundingClientRect();
   const plainARect = plainA.getBoundingClientRect();
   const plainBRect = plainB.getBoundingClientRect();
   const plainFirstBadgeRect = plainFirstBadge.getBoundingClientRect();
   const plainSecondBadgeRect = plainSecondBadge.getBoundingClientRect();
   const plainLastBadgeRect = plainLastBadge.getBoundingClientRect();

   return {
    micCenterDeltaPx: Math.abs((micRect.left + micRect.width / 2) - (micStackRect.left + micStackRect.width / 2)),
    headerSameRowDeltaPx: Math.abs(
     (headerTextRect.top + headerTextRect.height / 2) - (headerBadgeRect.top + headerBadgeRect.height / 2),
    ),
    headerBadgeLeftPx: headerBadgeRect.left,
    headerTextRightPx: headerTextRect.right,
    headerBadgeRightGapPx: Math.abs(headerFlexRect.right - headerBadgeRect.right),
    restockedLeftPx: restockedRect.left,
    shopRightPx: shopRect.right,
    actionRowTopDeltaPx: Math.abs(shopRect.top - restockedRect.top),
    secondChipLeftPx: secondChipRect.left,
    firstChipRightPx: firstChipRect.right,
    lastChipTopPx: lastChipRect.top,
    firstChipBottomPx: firstChipRect.bottom,
    wrapBLeftPx: wrapBRect.left,
    wrapARightPx: wrapARect.right,
    wrapRowTopDeltaPx: Math.abs(wrapARect.top - wrapBRect.top),
    plainBLeftPx: plainBRect.left,
    plainARightPx: plainARect.right,
    plainRowTopDeltaPx: Math.abs(plainARect.top - plainBRect.top),
    plainSecondBadgeLeftPx: plainSecondBadgeRect.left,
    plainFirstBadgeRightPx: plainFirstBadgeRect.right,
    plainLastBadgeTopPx: plainLastBadgeRect.top,
    plainFirstBadgeBottomPx: plainFirstBadgeRect.bottom,
   };
  });

  expect(metrics).not.toBeNull();
  // MicButton remains centered on mobile
  expect(metrics!.micCenterDeltaPx).toBeLessThan(3);
  // Flex header keeps Text + Badge on one row, pushed apart via justify="between"
  expect(metrics!.headerSameRowDeltaPx).toBeLessThan(5);
  expect(metrics!.headerBadgeLeftPx).toBeGreaterThan(metrics!.headerTextRightPx);
  expect(metrics!.headerBadgeRightGapPx).toBeLessThan(3);
  // Flex button pair stays side-by-side on mobile
  expect(metrics!.restockedLeftPx).toBeGreaterThan(metrics!.shopRightPx);
  expect(metrics!.actionRowTopDeltaPx).toBeLessThan(4);
  // Flex badge row keeps fitting items side-by-side and wraps overflowing ones to a new line
  expect(metrics!.secondChipLeftPx).toBeGreaterThan(metrics!.firstChipRightPx);
  expect(metrics!.lastChipTopPx).toBeGreaterThanOrEqual(metrics!.firstChipBottomPx);
  // Stack with wrap=true stays horizontal on mobile
  expect(metrics!.wrapBLeftPx).toBeGreaterThan(metrics!.wrapARightPx);
  expect(metrics!.wrapRowTopDeltaPx).toBeLessThan(4);
  // Plain horizontal Stack (without wrap/justify) also stays horizontal on mobile and wraps only on overflow
  expect(metrics!.plainBLeftPx).toBeGreaterThan(metrics!.plainARightPx);
  expect(metrics!.plainRowTopDeltaPx).toBeLessThan(4);
  expect(metrics!.plainSecondBadgeLeftPx).toBeGreaterThan(metrics!.plainFirstBadgeRightPx);
  expect(metrics!.plainLastBadgeTopPx).toBeGreaterThanOrEqual(metrics!.plainFirstBadgeBottomPx);
 });
});
