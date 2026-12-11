/**
 * E2E: bare-app URL mode and per-page-app PWA manifest (issue #1324).
 *
 * /<page>/bare renders only the page app — no wiki chrome, no prose —
 * and the bare shell links a per-page manifest whose start_url is the
 * bare URL so the app installs as its own standalone surface.
 */
import { expect, test, type APIRequestContext } from '@playwright/test';
import { callAPI, counterProgram, setupPage } from './page-app-helpers';

const TEST_PAGE = 'e2e_page_app_bare';
const PAGE_LOAD_TIMEOUT_MS = 15000;

test.describe.serial('Bare app mode', () => {
 test.setTimeout(90000);

 test.beforeEach(async ({ request }) => {
  await setupPage(
   request,
   TEST_PAGE,
   `Prose that must not appear in bare mode.\n\n\`\`\`wiki-page-app\n${counterProgram('BareCounter', '$n')}\n\`\`\`\n`,
  );
 });

 test('/bare renders the app without wiki chrome or prose', async ({ page }) => {
  const response = await page.goto(`/${TEST_PAGE}/bare`);
  expect(response?.status()).toBe(200);

  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });

  // No wiki chrome anywhere in the document.
  await expect(page.locator('#menu')).toHaveCount(0);
  await expect(page.locator('wiki-search')).toHaveCount(0);
  await expect(page.locator('page-chat-panel')).toHaveCount(0);
  await expect(page.locator('system-info')).toHaveCount(0);
  await expect(page.locator('page-auto-refresh')).toHaveCount(0);

  // No prose rendering either.
  await expect(page.getByText('Prose that must not appear in bare mode.')).toHaveCount(0);

  // Install affordance present in the shell.
  await expect(page.locator('wiki-pwa-install[bare]')).toHaveCount(1);

  // Bare mode omits wiki-chrome controls: no Remove the app, no Add to Home Screen / Install button, no Open App link.
  await expect(host.locator('.wiki-page-app-remove')).toHaveCount(0);
  await expect(host.locator('wiki-pwa-install')).toHaveCount(0);
  await expect(page.locator('wiki-pwa-install[bare]').locator('.a2hs-button')).toHaveCount(0);
  await expect(page.locator('wiki-pwa-install[bare]').locator('.install-button')).toHaveCount(0);
  await expect(page.locator('wiki-pwa-install[bare]').locator('.open-app-link')).toHaveCount(0);

  // Viewport locks scaling for native-like mobile app behavior.
  const viewportContent = await page.locator('meta[name="viewport"]').getAttribute('content');
  expect(viewportContent).toContain('maximum-scale=1');
  expect(viewportContent).toContain('user-scalable=no');
 });

 test('clicking Install App on Chrome opens bare mode and triggers the native install dialog', async ({
  page,
 }) => {
  await page.goto(`/${TEST_PAGE}/view`);
  const host = page.locator('wiki-page-app-host');
  await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });

  const installLink = host.locator('wiki-pwa-install a.a2hs-link');
  await expect(installLink).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(installLink).toHaveText('Install App');
  await expect(installLink).toHaveAttribute('href', `/${TEST_PAGE}/bare?install=1`);

  await installLink.click();
  await page.waitForURL(new RegExp(`/${TEST_PAGE}/bare(\\?install=1)?$`), {
   timeout: PAGE_LOAD_TIMEOUT_MS,
  });

  const dialog = page.locator('wiki-pwa-install[bare] dialog.guidance-dialog[open]');
  await expect(dialog).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect.poll(() => new URL(page.url()).search).toBe('');

  // Simulate Chrome firing beforeinstallprompt on /<page>/bare after manifest parsing
  // with no active user gesture (cross-page navigation clears transient activation).
  await page.evaluate(() => {
   const w = window as unknown as { __promptCalled?: boolean };
   w.__promptCalled = false;
   const installEl = document.querySelector('wiki-pwa-install[bare]') as (HTMLElement & {
    hasUserActivation?: () => boolean;
   }) | null;
   if (installEl) {
    installEl.hasUserActivation = () => false;
   }
   const event = new Event('beforeinstallprompt', { cancelable: true }) as Event & {
    prompt: () => Promise<void>;
    userChoice: Promise<{ outcome: 'accepted'; platform: string }>;
   };
   event.prompt = async () => {
    w.__promptCalled = true;
   };
   event.userChoice = Promise.resolve({ outcome: 'accepted', platform: 'web' });
   window.dispatchEvent(event);
  });

  const installButton = dialog.locator('button.dialog-install-button');
  await expect(installButton).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
  await expect(dialog.locator('.guidance-steps')).toHaveCount(0);

  await installButton.click();
  await expect(dialog).toHaveCount(0);
  const promptCalled = await page.evaluate(
   () => (window as unknown as { __promptCalled?: boolean }).__promptCalled === true,
  );
  expect(promptCalled).toBe(true);
 });

 test('clicking Add to Home Screen on the wiki page opens bare mode with iOS Safari guidance', async ({
  browser,
 }) => {
  const iosContext = await browser.newContext({
   userAgent:
    'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
   hasTouch: true,
   viewport: { width: 390, height: 844 },
  });
  const iosPage = await iosContext.newPage();
  try {
   await iosPage.goto(`/${TEST_PAGE}/view`);
   const host = iosPage.locator('wiki-page-app-host');
   await expect(host).toHaveCount(1, { timeout: PAGE_LOAD_TIMEOUT_MS });

   const a2hsLink = host.locator('wiki-pwa-install a.a2hs-link');
   await expect(a2hsLink).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
   await expect(a2hsLink).toHaveAttribute('href', `/${TEST_PAGE}/bare?install=1`);

   await a2hsLink.click();
   await iosPage.waitForURL(new RegExp(`/${TEST_PAGE}/bare(\\?install=1)?$`), {
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });

   // Guidance modal pops up automatically with iOS Safari steps.
   const dialog = iosPage.locator('wiki-pwa-install[bare] dialog.guidance-dialog[open]');
   await expect(dialog).toBeVisible({ timeout: PAGE_LOAD_TIMEOUT_MS });
   await expect(dialog).toContainText('Share');
   await expect(dialog).toContainText('Add to Home Screen');

   // The ?install=1 query parameter is stripped so adding to home screen saves the clean bare URL.
   await expect.poll(() => new URL(iosPage.url()).search).toBe('');
   expect(new URL(iosPage.url()).pathname).toBe(`/${TEST_PAGE}/bare`);

   // Dismissing the guidance leaves clean app-only view without Remove or Add to Home Screen buttons.
   await dialog.locator('.guidance-done-button').click();
   await expect(dialog).toHaveCount(0);
   await expect(iosPage.locator('wiki-page-app-host .wiki-page-app-remove')).toHaveCount(0);
   await expect(iosPage.locator('wiki-pwa-install[bare] .a2hs-button')).toHaveCount(0);

   // Reloading the cleaned URL does not re-open the guidance modal.
   await iosPage.reload();
   await expect(iosPage.locator('wiki-page-app-host[bare]')).toHaveCount(1, {
    timeout: PAGE_LOAD_TIMEOUT_MS,
   });
   await expect(iosPage.locator('wiki-pwa-install[bare] dialog.guidance-dialog[open]')).toHaveCount(0);
  } finally {
   await iosContext.close();
  }
 });

 test('/bare is served with Cache-Control: no-store', async ({ request }) => {
  const response = await request.get(`/${TEST_PAGE}/bare`);
  expect(response.status()).toBe(200);
  expect(response.headers()['cache-control']).toBe('no-store');
 });

 test('/bare on a page without a page app is a 404', async ({ request }) => {
  await setupPage(request, 'e2e_page_app_no_app', 'Just plain prose.\n');
  const response = await request.get('/e2e_page_app_no_app/bare');
  expect(response.status()).toBe(404);
  const manifestless = await request.get('/manifest.json?page=e2e_page_app_no_app');
  expect(manifestless.status()).toBe(200); // manifest is name/start_url only; installability is gated by the shell
 });

 test('/bare on an unknown page is a 404', async ({ request }) => {
  const response = await request.get('/e2e_page_app_never_exist/bare');
  expect(response.status()).toBe(404);
 });

 test('manifest.json for the page has the bare start_url and standalone display', async ({
  request,
 }) => {
  const response = await request.get(`/manifest.json?page=${TEST_PAGE}`);
  expect(response.status()).toBe(200);
  const manifest = (await response.json()) as {
   name: string;
   start_url: string;
   scope: string;
   display: string;
  };
  expect(manifest.name).toBe(TEST_PAGE);
  expect(manifest.start_url).toBe(`/${TEST_PAGE}/bare`);
  expect(manifest.scope).toBe(`/${TEST_PAGE}/bare/`);
  expect(manifest.display).toBe('standalone');
 });

 test('the bare shell links its own manifest, not the site-wide one', async ({ page }) => {
  await page.goto(`/${TEST_PAGE}/bare`);
  const manifestHref = await page
   .locator('link[rel="manifest"]')
   .getAttribute('href', { timeout: PAGE_LOAD_TIMEOUT_MS });
  expect(manifestHref).toBe(`/manifest.json?page=${TEST_PAGE}`);
 });
});