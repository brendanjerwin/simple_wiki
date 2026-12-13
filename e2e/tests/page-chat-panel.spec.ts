import { test, expect, type Page } from '@playwright/test';

// Timeouts
const COMPONENT_LOAD_TIMEOUT_MS = 15000;
const PANEL_INTERACTION_TIMEOUT_MS = 5000;
const REQUEST_TIMEOUT_MS = 5000;

/** Navigate to the home page and wait for the app to be ready. */
async function navigateAndWait(page: Page): Promise<void> {
  await page.goto('/home/view');
  await expect(page.locator('#rendered')).toBeAttached({ timeout: COMPONENT_LOAD_TIMEOUT_MS });
}

/** Click the FAB and wait for the panel to open. Returns the open panel locator. */
async function openChatPanel(page: Page) {
  const fab = page.locator('page-chat-panel .fab');
  const openPanel = page.locator('page-chat-panel .panel.open');

  await expect(fab).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
  await fab.click();
  await expect(openPanel).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });

  return { fab, openPanel };
}

/** Set a property on page-chat-panel, waiting for the element to be upgraded first. */
async function setChatPanelProperty(
  page: Page,
  prop: string,
  value: string | boolean,
): Promise<void> {
  await page.evaluate(
    ([p, v]) => {
      return customElements.whenDefined('page-chat-panel').then(() => {
        const el = document.querySelector('page-chat-panel');
        if (el) (el as HTMLElement & Record<string, unknown>)[p] = v;
      });
    },
    [prop, value] as [string, string | boolean],
  );
}

test.describe('Chat Panel', () => {
  test.setTimeout(60000);

  test.describe('Panel open and close', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
    });

    test('should render the chat FAB button on page load', async ({ page }) => {
      // The FAB button is present in the shadow DOM (shows disabled style when assistant not connected)
      const fab = page.locator('page-chat-panel .fab');
      await expect(fab).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should open the chat panel when FAB is clicked', async ({ page }) => {
      await openChatPanel(page);
    });

    test('should hide the FAB when panel is open', async ({ page }) => {
      const { fab } = await openChatPanel(page);

      // FAB should be hidden (but still in DOM) when panel is open, for focus management
      await expect(fab).toBeHidden({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should close the chat panel when close button is clicked', async ({ page }) => {
      const { openPanel } = await openChatPanel(page);

      // Close it via the close button
      const closeBtn = page.locator('page-chat-panel .close-button');
      await closeBtn.click();

      // Panel should no longer have the 'open' class
      await expect(openPanel).not.toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should restore panel open state from localStorage', async ({ page }) => {
      // Open the panel and wait for localStorage to be persisted
      await openChatPanel(page);

      await expect
        .poll(
          () => page.evaluate(() => localStorage.getItem('chat-panel-open')),
          { timeout: PANEL_INTERACTION_TIMEOUT_MS },
        )
        .toBe('true');

      // Reload the page — panel should restore as open due to localStorage
      await page.reload();
      await expect(page.locator('#rendered')).toBeAttached({ timeout: COMPONENT_LOAD_TIMEOUT_MS });

      await expect(page.locator('page-chat-panel .panel.open')).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });
  });

  test.describe('Persona name display', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
    });

    test('should show empty panel title when no persona is configured', async ({ page }) => {
      await openChatPanel(page);

      // Panel title should be empty (no persona configured)
      const panelTitle = page.locator('page-chat-panel .panel-title');
      await expect(panelTitle).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(panelTitle).toHaveText(/^\s*$/);
    });

    test('should show "Open chat" aria-label when no persona is configured', async ({ page }) => {
      const fab = page.locator('page-chat-panel .fab');
      await expect(fab).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(fab).toHaveAttribute('aria-label', 'Open chat');
    });

    test('should display persona name in panel title when persona is configured', async ({ page }) => {
      await setChatPanelProperty(page, 'persona', 'Aria');

      await openChatPanel(page);

      // Panel title should show the persona name
      const panelTitle = page.locator('page-chat-panel .panel-title');
      await expect(panelTitle).toHaveText('Aria', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should include persona name in FAB aria-label when persona is configured', async ({ page }) => {
      await setChatPanelProperty(page, 'persona', 'Aria');

      // Wait for Lit to re-render with the updated persona
      const fab = page.locator('page-chat-panel .fab');
      await expect(fab).toHaveAttribute('aria-label', 'Chat with Aria', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should include persona name in disconnected banner when persona is configured', async ({ page }) => {
      await setChatPanelProperty(page, 'persona', 'Aria');

      // Open the panel (assistant not connected — disconnected banner shows persona name)
      await openChatPanel(page);

      const disconnectedBanner = page.locator('page-chat-panel .status-banner.disconnected');
      await expect(disconnectedBanner).toContainText('Aria is not connected', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });
  });

  test.describe('Chat stream deferral', () => {

    test('should NOT make SubscribeChat requests on page load (panel closed)', async ({ page }) => {
      // Install route handler before navigating to detect any unexpected SubscribeChat calls
      let subscribeChatCallCount = 0;
      await page.route('**/*SubscribeChat*', (route) => {
        subscribeChatCallCount++;
        void route.continue().catch(() => {});
      });

      await navigateAndWait(page);

      // Poll briefly to ensure no requests have been made
      await expect
        .poll(() => subscribeChatCallCount, { timeout: 2000 })
        .toBe(0);
    });

    test('should make a SubscribeChat request when panel is opened for the first time', async ({ page }) => {
      await navigateAndWait(page);

      // Confirm no SubscribeChat requests before opening
      let subscribeChatCallCount = 0;
      page.on('request', (request) => {
        if (request.url().includes('SubscribeChat')) subscribeChatCallCount++;
      });

      // Opening the panel should trigger startStream()
      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('SubscribeChat'),
        { timeout: REQUEST_TIMEOUT_MS },
      );
      await openChatPanel(page);

      // Wait for the SubscribeChat request to be made
      await requestPromise;

      expect(subscribeChatCallCount).toBeGreaterThan(0);
    });
  });

  test.describe('Basic message send/receive flow', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
    });

    test('should show the disconnected status banner when assistant is not available', async ({ page }) => {
      await openChatPanel(page);

      // Should show disconnected banner (assistant not configured in E2E server)
      const disconnectedBanner = page.locator('page-chat-panel .status-banner.disconnected');
      await expect(disconnectedBanner).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should disable composer input and send button when assistant is not connected', async ({ page }) => {
      await openChatPanel(page);

      // Composer input should be disabled
      await expect(page.locator('page-chat-panel .composer-input')).toBeDisabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      // Send button renders only once the draft has content (#1349); with the
      // assistant disconnected the draft is empty, so the button is absent.
      await expect(page.locator('page-chat-panel .send-button')).toHaveCount(0);
    });

    test('should enable composer input and send button when assistant is connected', async ({ page }) => {
      await openChatPanel(page);

      // Simulate assistant becoming connected
      await setChatPanelProperty(page, 'agentConnected', true);

      // Composer input should now be enabled
      const composerInput = page.locator('page-chat-panel .composer-input');
      await expect(composerInput).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });

      // Send button renders once the draft has content (#1349)
      await composerInput.fill('draft');
      await expect(page.locator('page-chat-panel .send-button')).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should allow typing in the message input when assistant is connected', async ({ page }) => {
      await openChatPanel(page);

      // Simulate assistant becoming connected
      await setChatPanelProperty(page, 'agentConnected', true);

      // Type a message in the composer input
      const composerInput = page.locator('page-chat-panel .composer-input');
      await expect(composerInput).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await composerInput.fill('Hello, how can you help me?');

      await expect(composerInput).toHaveText('Hello, how can you help me?');
    });

    test('should attempt to send a message when send button is clicked', async ({ page }) => {
      const sendMessageRequests: string[] = [];

      page.on('request', (request) => {
        if (request.url().includes('/api.v1.ChatService/SendMessage')) {
          sendMessageRequests.push(request.url());
        }
      });

      await openChatPanel(page);

      // Simulate assistant becoming connected
      await setChatPanelProperty(page, 'agentConnected', true);

      const composerInput = page.locator('page-chat-panel .composer-input');
      await expect(composerInput).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await composerInput.fill('Hello!');

      // Wait for the SendMessage request when the button is clicked
      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('/api.v1.ChatService/SendMessage'),
        { timeout: REQUEST_TIMEOUT_MS },
      );

      const sendBtn = page.locator('page-chat-panel .send-button');
      await sendBtn.click();

      await requestPromise;

      expect(sendMessageRequests.length).toBeGreaterThan(0);
    });

    test('should show empty state message when no messages exist', async ({ page }) => {
      await openChatPanel(page);

      // Should show the empty state message
      const emptyState = page.locator('page-chat-panel .empty-state');
      await expect(emptyState).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(emptyState).toContainText('Send a message');
    });
  });

  test.describe('Memories injected disclosure', () => {
    const testPage = 'home';

    test.beforeEach(async ({ page }) => {
      await page.request.post('/api.v1.ChatService/ClearChat', {
        data: { page: testPage },
      });
      await navigateAndWait(page);
    });

    test.afterEach(async ({ page }) => {
      await page.request.post('/api.v1.ChatService/ClearChat', {
        data: { page: testPage },
      });
    });

    test('should stream, accumulate, expand, and replay per-turn SemanticSearch memories while omitting turns without searches', async ({ page }) => {
      const subscribeReady = page.waitForRequest(
        (req) => req.url().includes('SubscribeChat'),
        { timeout: REQUEST_TIMEOUT_MS },
      );
      await openChatPanel(page);
      await subscribeReady;

      const longChunk =
        'AA and AAA alkaline batteries live in the kitchen junk drawer next to the flashlight. ' +
        'Rechargeable NiMH cells and the smart charger are kept in the top organizer bin so they are easy to grab during a power outage.';

      // Turn 1: assistant turn with thinking, two SemanticSearch calls, and one regular ReadPage tool.
      const reply1Resp = await page.request.post('/api.v1.ChatService/SendChatReply', {
        data: {
          page: testPage,
          content:
            '<details><summary>Thinking...</summary>\n\nChecking household storage notes.\n\n</details>\n\n' +
            'AA and AAA batteries are in the **kitchen junk drawer**, and spare 9V batteries are in **bin B3** in the garage.',
        },
      });
      expect(reply1Resp.ok()).toBe(true);
      const reply1Body = (await reply1Resp.json()) as { messageId: string };
      const msg1Id = reply1Body.messageId;

      await page.request.post('/api.v1.ChatService/SendToolCallNotification', {
        data: {
          page: testPage,
          messageId: msg1Id,
          toolCallId: 'tc-sem-1',
          title: 'mcp',
          status: 'completed',
          kind: 'other',
          detail: 'wiki_api_v1_SearchService_SemanticSearch',
        },
      });
      await page.request.post('/api.v1.ChatService/SendToolCallNotification', {
        data: {
          page: testPage,
          messageId: msg1Id,
          toolCallId: 'tc-read-1',
          title: 'ReadPage',
          status: 'completed',
          kind: 'read',
          detail: 'household_batteries',
        },
      });

      const call1 = {
        toolCallId: 'tc-sem-1',
        toolName: 'api_v1_SearchService_SemanticSearch',
        query: 'where are spare batteries stored',
        indexReady: true,
        results: [
          {
            rank: 1,
            identifier: 'household_batteries',
            title: 'Household Batteries',
            score: 0.874,
            chunkText: longChunk,
            headingPath: ['Storage', 'Batteries'],
            headingSlug: 'batteries',
            chunkOrdinal: 0,
            chunkCount: 2,
          },
        ],
      };
      const call2 = {
        toolCallId: 'tc-sem-2',
        toolName: 'api_v1_SearchService_SemanticSearch',
        query: 'spare 9V smoke detector batteries',
        indexReady: true,
        results: [
          {
            rank: 1,
            identifier: 'garage_organizer',
            title: 'Garage Organizer',
            score: 0.612,
            chunkText: 'Spare 9V batteries for smoke detectors and CR2032 coin cells are stored in bin B3 on the west wall shelf.',
            headingPath: ['Garage', 'West Shelf'],
            headingSlug: 'west-shelf',
            chunkOrdinal: 1,
            chunkCount: 3,
          },
        ],
      };

      // Emit first snapshot, then cumulative second snapshot with both searches.
      const mem1Resp = await page.request.post('/api.v1.ChatService/SendMemoriesNotification', {
        data: { page: testPage, messageId: msg1Id, calls: [call1] },
      });
      expect(mem1Resp.ok()).toBe(true);

      const mem2Resp = await page.request.post('/api.v1.ChatService/SendMemoriesNotification', {
        data: { page: testPage, messageId: msg1Id, calls: [call1, call2] },
      });
      expect(mem2Resp.ok()).toBe(true);

      // Turn 2: assistant turn with no SemanticSearch — must show no Memories disclosure.
      const reply2Resp = await page.request.post('/api.v1.ChatService/SendChatReply', {
        data: {
          page: testPage,
          content: 'Sure thing, let me know if you need anything else.',
        },
      });
      expect(reply2Resp.ok()).toBe(true);
      const reply2Body = (await reply2Resp.json()) as { messageId: string };
      const msg2Id = reply2Body.messageId;

      const bubble1 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg1Id}"]`);
      const bubble2 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg2Id}"]`);
      await expect(bubble1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(bubble2).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });

      // Turn 1 disclosure exists, starts collapsed, and shows accumulated counts.
      const disclosure = bubble1.locator('.memories-disclosure');
      await expect(disclosure).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(disclosure).not.toHaveAttribute('open', '');
      await expect(disclosure.locator('.memories-label')).toContainText('Memories (2 searches · 2 results)');

      // Generic tool pill remains for ReadPage, while SemanticSearch is not duplicated.
      await expect(bubble1.locator('.tool-call-pill')).toHaveCount(1);
      await expect(bubble1.locator('.tool-call-pill')).toHaveAttribute('title', /ReadPage/);

      // Turn 2 without searches renders nothing.
      await expect(bubble2.locator('.memories-disclosure')).toHaveCount(0);

      // Expand disclosure and verify queries, provenance metadata, and verbatim chunk text.
      await disclosure.locator('.memories-summary').click();
      await expect(disclosure).toHaveAttribute('open', '');
      await expect(disclosure.locator('.memory-call')).toHaveCount(2);
      await expect(disclosure.locator('.memory-query').nth(0)).toHaveText('where are spare batteries stored');
      await expect(disclosure.locator('.memory-query').nth(1)).toHaveText('spare 9V smoke detector batteries');
      await expect(disclosure.locator('.memory-title').nth(0)).toHaveText('Household Batteries');
      await expect(disclosure.locator('.memory-title').nth(0)).toHaveAttribute('href', '/household_batteries#batteries');
      await expect(disclosure.locator('.memory-id').nth(0)).toHaveText('household_batteries');
      await expect(disclosure.locator('.memory-score').nth(0)).toHaveText('score 0.874');
      await expect(disclosure.locator('.memory-chunk').nth(0)).toHaveText(longChunk);

      // Reload the page to confirm chatbuffer replay restores the Memories disclosure.
      await page.reload();
      await expect(page.locator('#rendered')).toBeAttached({ timeout: COMPONENT_LOAD_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel .panel.open')).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      const replayedDisclosure = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg1Id}"] .memories-disclosure`);
      await expect(replayedDisclosure).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(replayedDisclosure).not.toHaveAttribute('open', '');
      await expect(replayedDisclosure.locator('.memories-label')).toContainText('Memories (2 searches · 2 results)');
    });
  });
});

