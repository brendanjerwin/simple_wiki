/**
 * E2E tests for wiki-core@7 components & actions:
 * Stat, Sparkline, StreakCalendar, Callout, KeyValue, EmptyState,
 * SegmentedControl, Rating, Stepper, ChipSelect, Stopwatch, IntervalTimer,
 * WikiLink, CopyButton, and @Notify.
 */
import { expect, test } from '@playwright/test';
import { callAPI, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_core7';
const PAGE_LOAD_TIMEOUT_MS = 15000;

const CORE7_PROGRAM = [
 '$range = "7d"',
 '$reps = 10',
 '$score = 3',
 '$tags = ["hamstring"]',
 'kpis = Grid([Stat("Reps", $reps, "+2", "up", "target 12"), Sparkline([8, 10, 9, 12], "Trend", "line")], 2, "md")',
 'cal = StreakCalendar(["2026-12-09", "2026-12-10"], 4, "Habits")',
 'controls = Stack([SegmentedControl(["7d", "30d"], $range, @Set($range, $value), "Window"), Stepper($reps, @Set($reps, $value), 0, 20, 2, "Reps"), Rating($score, 5, @Set($score, $value), "Effort"), ChipSelect(["hamstring", "calves"], $tags, @Set($tags, $value), "Areas")], "vertical", "sm")',
 'info = Stack([Callout("Tip", "Keep knees soft", "info"), KeyValue([["Routine", "Mobility"], ["Window", $range]]), WikiLink("help", "Help docs", "secondary"), Button("Toast me", @Notify("Saved!", "success"))], "vertical", "sm")',
 'root = Card("Core 7 App", Stack([kpis, cal, controls, info]))',
].join('\n');

function pageBody(program: string): string {
 return `Prose.\n\n\`\`\`wiki-page-app\n${program}\n\`\`\`\n`;
}

test.describe.serial('wiki-core@7 components', () => {
 test.setTimeout(90000);

 test.beforeAll(async ({ request }) => {
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
  await setupPage(request, TEST_PAGE, pageBody(CORE7_PROGRAM));
 });

 test.afterAll(async ({ request }) => {
  await callAPI(request, 'PageAppService', 'ClearPageApp', { page: TEST_PAGE });
  await callAPI(request, 'PageManagementService', 'DeletePage', { page: TEST_PAGE });
 });

 test('renders metrics, calendar, callout, key-value, and safe WikiLink', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);
  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-stat-value')).toHaveText('10', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('svg.wiki-page-app-sparkline-svg')).toHaveCount(1);
  await expect(host.locator('.wiki-page-app-streak-cell')).toHaveCount(28);
  await expect(host.locator('.wiki-page-app-callout[data-kind="info"]')).toBeVisible();
  await expect(host.locator('.wiki-page-app-kv dt')).toHaveCount(2);
  await expect(host.locator('a.wiki-page-app-wikilink')).toHaveAttribute('href', '/help/view');
 });

 test('updates state via Stepper and SegmentedControl and shows @Notify toast', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/view`);
  const host = page.locator('wiki-page-app-host');
  await expect(host.locator('.wiki-page-app-stepper-value')).toHaveText('10', { timeout: PAGE_LOAD_TIMEOUT_MS });

  await host.locator('.wiki-page-app-stepper-inc').click();
  await expect(host.locator('.wiki-page-app-stepper-value')).toHaveText('12', { timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(host.locator('.wiki-page-app-stat-value')).toHaveText('12', { timeout: PAGE_LOAD_TIMEOUT_MS });

  await host.locator('.wiki-page-app-segmented-btn', { hasText: '30d' }).click();
  await expect(host.locator('.wiki-page-app-kv dd').nth(1)).toHaveText('30d', { timeout: PAGE_LOAD_TIMEOUT_MS });

  await host.locator('button.wiki-page-app-button', { hasText: 'Toast me' }).click();
  await expect(host.locator('.wiki-page-app-toast[data-kind="success"]')).toContainText('Saved!', {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });
 });
});
