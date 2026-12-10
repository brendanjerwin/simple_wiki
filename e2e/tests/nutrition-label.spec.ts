import { test, expect, type APIRequestContext } from '@playwright/test';

// E2E tests for the NutritionLabel goldmark fences
// (nutrition-verified / nutrition-estimated / nutrition-packaged).
// They verify the USDA-style panel renders, the provenance badge comes
// from the fence info string, a bare `nutrition` fence diagnoses, and the
// raw markdown source round-trips through the API unchanged.

const TEST_PAGE = 'e2e_nutrition_label_test';

const PAGE_LOAD_TIMEOUT_MS = 15000;
const SAVE_TIMEOUT_MS = 10000;

async function callPageAPI(
  request: APIRequestContext,
  method: string,
  body: Record<string, unknown>,
) {
  return request.post(`/api.v1.PageManagementService/${method}`, {
    headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' },
    data: body,
  });
}

async function setupTestPage(request: APIRequestContext, markdown: string): Promise<void> {
  const createResp = await callPageAPI(request, 'CreatePage', {
    page: TEST_PAGE,
    contentMarkdown: markdown,
  });
  if (createResp.ok()) {
    const body = await createResp.json() as { success: boolean };
    if (body.success) return;
  }

  const resetResp = await callPageAPI(request, 'UpdateWholePage', {
    page: TEST_PAGE,
    newWholeMarkdown: markdown,
    allowShrink: true,
  });
  expect(resetResp.ok()).toBeTruthy();
}

const VERIFIED_MARKDOWN = `+++
identifier = "${TEST_PAGE}"
+++

**Lightlife Original Tempeh** — 2 × 8 oz packs, fridge.

\`\`\`nutrition-verified
| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Servings per container | 2.7 |
| Calories | 150 |
| Total Fat | 6 g |
| Sodium | 15 mg |
| Protein | 18 g |

*Panel read 2026-11-29*
\`\`\`
`;

test.describe('NutritionLabel rendering', () => {
  test.describe.configure({ mode: 'serial' });
  test.setTimeout(60000);

  test.afterAll(async ({ request }) => {
    await callPageAPI(request, 'DeletePage', { page: TEST_PAGE });
  });

  test.describe('nutrition-verified fence', () => {
    test.beforeEach(async ({ page, request }) => {
      await setupTestPage(request, VERIFIED_MARKDOWN);

      await page.goto(`/${TEST_PAGE}/view`);
      await expect(page.locator('#rendered')).toBeAttached({ timeout: PAGE_LOAD_TIMEOUT_MS });
    });

    test('should render a visible Nutrition Facts panel', async ({ page }) => {
      const panel = page.locator('#rendered .nutrition-label');
      await expect(panel).toBeVisible({ timeout: SAVE_TIMEOUT_MS });
      await expect(panel).toContainText('Nutrition Facts');
      await expect(panel).toContainText('150');
    });

    test('should render the verified provenance badge', async ({ page }) => {
      await expect(page.locator('#rendered .nutrition-label-badge')).toContainText(
        'VERIFIED — READ FROM PANEL',
      );
    });

    test('should render the citation line verbatim', async ({ page }) => {
      await expect(page.locator('#rendered .nutrition-label-citation')).toContainText(
        'Panel read 2026-11-29',
      );
    });

    test('should not render the fence as a code block', async ({ page }) => {
      // No visible code block: the fence became a panel, not a <pre>. (The
      // page app also keeps the raw source in a hidden element, so scope
      // this to what a reader actually sees.)
      await expect(page.locator('#rendered pre code:visible')).toHaveCount(0);
    });

    test('should round-trip the raw markdown source unchanged', async ({ request }) => {
      const readResp = await callPageAPI(request, 'ReadPage', { page: TEST_PAGE });
      expect(readResp.ok()).toBeTruthy();
      const body = await readResp.json() as { contentMarkdown?: string; content?: string };
      const source = body.contentMarkdown ?? body.content ?? '';
      expect(source).toContain('```nutrition-verified');
      expect(source).toContain('| Sodium | 15 mg |');
      expect(source).toContain('*Panel read 2026-11-29*');
    });

    test.describe('compact layout', () => {
      let panelBox: { x: number; y: number; width: number; height: number } | null;
      let tableBox: { x: number; y: number; width: number; height: number } | null;
      let rowBox: { x: number; y: number; width: number; height: number } | null;

      test.beforeEach(async ({ page }) => {
        const panel = page.locator('#rendered .nutrition-label');
        await expect(panel).toBeVisible({ timeout: SAVE_TIMEOUT_MS });
        panelBox = await panel.boundingBox();
        tableBox = await page.locator('#rendered .nutrition-label-table').boundingBox();
        rowBox = await page.locator('#rendered .nutrition-label-row').first().boundingBox();
      });

      test('should render the panel at a compact width', () => {
        expect(panelBox).not.toBeNull();
        expect(panelBox!.width).toBeLessThanOrEqual(260);
      });

      test('should render nutrient rows without markdown table padding bloat', () => {
        expect(rowBox).not.toBeNull();
        expect(rowBox!.height).toBeLessThanOrEqual(24);
      });

      test('should stretch the nutrient table across the panel width', () => {
        expect(panelBox).not.toBeNull();
        expect(tableBox).not.toBeNull();
        expect(tableBox!.width).toBeGreaterThanOrEqual(panelBox!.width - 24);
      });
    });
  });

  test.describe('nutrition-estimated fence', () => {
    test.beforeEach(async ({ page, request }) => {
      await setupTestPage(request, `+++
identifier = "${TEST_PAGE}"
+++

\`\`\`nutrition-estimated
| Nutrient | Amount |
| --- | --- |
| Serving size | 4 oz (112 g) |
| Calories | 240 |
| Protein | 21 g |
\`\`\`
`);

      await page.goto(`/${TEST_PAGE}/view`);
      await expect(page.locator('#rendered')).toBeAttached({ timeout: PAGE_LOAD_TIMEOUT_MS });
    });

    test('should render the estimated badge', async ({ page }) => {
      await expect(page.locator('#rendered .nutrition-label-badge')).toContainText(
        'ESTIMATED — NOT A READ PANEL',
      );
    });

    test('should render the not-a-significant-source line', async ({ page }) => {
      await expect(page.locator('#rendered .nutrition-label')).toContainText(
        'Not a significant source of vitamin D, calcium, iron, and potassium.',
      );
    });
  });

  test.describe('bare nutrition fence', () => {
    test.beforeEach(async ({ page, request }) => {
      await setupTestPage(request, `+++
identifier = "${TEST_PAGE}"
+++

\`\`\`nutrition
| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
\`\`\`
`);

      await page.goto(`/${TEST_PAGE}/view`);
      await expect(page.locator('#rendered')).toBeAttached({ timeout: PAGE_LOAD_TIMEOUT_MS });
    });

    test('should render a diagnostic naming the three valid forms', async ({ page }) => {
      const diagnostic = page.locator('#rendered .nutrition-label-diagnostic');
      await expect(diagnostic).toBeVisible({ timeout: SAVE_TIMEOUT_MS });
      await expect(diagnostic).toContainText(
        'use nutrition-verified, nutrition-estimated, or nutrition-packaged',
      );
    });

    test('should not render a panel', async ({ page }) => {
      await expect(page.locator('#rendered .nutrition-label')).not.toBeAttached();
    });
  });
});
