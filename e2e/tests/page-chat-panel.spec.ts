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

    test('should NOT open /api/agui/threads/.../events on page load (panel closed)', async ({ page }) => {
      // Install route handler before navigating to detect any unexpected SSE stream opens
      let eventsStreamCallCount = 0;
      await page.route('**/api/agui/threads/*/events', (route) => {
        eventsStreamCallCount++;
        void route.continue().catch(() => {});
      });

      await navigateAndWait(page);

      // Poll briefly to ensure no requests have been made
      await expect
        .poll(() => eventsStreamCallCount, { timeout: 2000 })
        .toBe(0);
    });

    test('should open /api/agui/threads/home/events when panel is opened for the first time', async ({ page }) => {
      await navigateAndWait(page);

      // Confirm no AG-UI thread stream requests before opening
      let eventsStreamCallCount = 0;
      page.on('request', (request) => {
        if (request.url().includes('/api/agui/threads/home/events')) eventsStreamCallCount++;
      });

      // Opening the panel should trigger startStream()
      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('/api/agui/threads/home/events'),
        { timeout: REQUEST_TIMEOUT_MS },
      );
      await openChatPanel(page);

      // Wait for the AG-UI events stream request to be made
      await requestPromise;

      expect(eventsStreamCallCount).toBeGreaterThan(0);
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

    test('should attempt to send a message via POST /api/agui/run when send button is clicked', async ({ page }) => {
      const runPayloads: string[] = [];

      await page.route('**/api/agui/run', (route) => {
        runPayloads.push(route.request().postData() ?? '');
        void route.fulfill({
          status: 202,
          contentType: 'application/json',
          body: JSON.stringify({ threadId: 'home', runId: 'run-send-1' }),
        });
      });

      await openChatPanel(page);

      // Simulate assistant becoming connected
      await setChatPanelProperty(page, 'agentConnected', true);

      const composerInput = page.locator('page-chat-panel .composer-input');
      await expect(composerInput).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await composerInput.fill('Hello!');

      // Wait for POST /api/agui/run when the button is clicked
      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('/api/agui/run') && req.method() === 'POST',
        { timeout: REQUEST_TIMEOUT_MS },
      );

      const sendBtn = page.locator('page-chat-panel .send-button');
      await sendBtn.click();

      await requestPromise;

      expect(runPayloads.length).toBeGreaterThan(0);
      expect(runPayloads[0]).toContain('"threadId":"home"');
      expect(runPayloads[0]).toContain('Hello!');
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
      await page.request.delete(`/api/agui/threads/${testPage}`);
      await navigateAndWait(page);
    });

    test.afterEach(async ({ page }) => {
      await page.request.delete(`/api/agui/threads/${testPage}`);
    });

    test('should stream, expand, and replay harness-injected memories (hits and zero-hit) while keeping model SemanticSearch as an ordinary tool pill', async ({ page }) => {
      const msg1Id = 'agui-msg-1';
      const msg2Id = 'agui-msg-2';
      const msg3Id = 'agui-msg-3';

      const longChunk =
        'AA and AAA alkaline batteries live in the kitchen junk drawer next to the flashlight. ' +
        'Rechargeable NiMH cells and the smart charger are kept in the top organizer bin so they are easy to grab during a power outage.';

      const turn1Memories = {
        query: 'where are spare batteries stored',
        indexReady: true,
        isError: false,
        error: '',
        chunks: [
          {
            rank: 1,
            identifier: 'household_batteries',
            title: 'Household Batteries',
            score: 14.874,
            chunkText: longChunk,
            headingPath: ['Storage', 'Batteries'],
            headingSlug: 'batteries',
            chunkOrdinal: 0,
            chunkCount: 2,
          },
          {
            rank: 2,
            identifier: 'garage_organizer',
            title: 'Garage Organizer',
            score: 11.612,
            chunkText: 'Spare 9V batteries for smoke detectors and CR2032 coin cells are stored in bin B3 on the west wall shelf.',
            headingPath: ['Garage', 'West Shelf'],
            headingSlug: 'west-shelf',
            chunkOrdinal: 1,
            chunkCount: 3,
          },
        ],
      };

      const turn2Memories = {
        query: 'obscure topic with no hits',
        indexReady: true,
        isError: false,
        error: '',
        chunks: [],
      };

      const encodeSSE = (events: unknown[]): string =>
        events.map((evt) => `data: ${JSON.stringify(evt)}\n\n`).join('');

      const liveStreamBody = encodeSSE([
        { type: 'MESSAGES_SNAPSHOT', messages: [] },
        // Turn 1: live streaming with ACTIVITY_SNAPSHOT memories_injected, REASONING, TOOL_CALL, TEXT_MESSAGE
        { type: 'RUN_STARTED', threadId: testPage, runId: 'run-1' },
        { type: 'ACTIVITY_SNAPSHOT', messageId: msg1Id, activityType: 'memories_injected', replace: true, content: turn1Memories },
        { type: 'REASONING_MESSAGE_START', messageId: msg1Id, role: 'reasoning' },
        { type: 'REASONING_MESSAGE_CONTENT', messageId: msg1Id, delta: 'Checking household storage notes.' },
        { type: 'TOOL_CALL_START', parentMessageId: msg1Id, toolCallId: 'tc-sem-model-1', toolCallName: 'wiki_api_v1_SearchService_SemanticSearch', timestamp: 1700000001000 },
        { type: 'TOOL_CALL_RESULT', messageId: msg1Id, toolCallId: 'tc-sem-model-1', content: '[]', timestamp: 1700000001500 },
        { type: 'TOOL_CALL_START', parentMessageId: msg1Id, toolCallId: 'tc-read-1', toolCallName: 'ReadPage', timestamp: 1700000002000 },
        { type: 'TOOL_CALL_RESULT', messageId: msg1Id, toolCallId: 'tc-read-1', content: 'ok', timestamp: 1700000002500 },
        { type: 'TEXT_MESSAGE_START', messageId: msg1Id, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: msg1Id, delta: 'AA and AAA batteries are in the **kitchen junk drawer**, and spare 9V batteries are in **bin B3** in the garage.' },
        { type: 'TEXT_MESSAGE_END', messageId: msg1Id },
        { type: 'RUN_FINISHED', threadId: testPage, runId: 'run-1', status: 'success' },
        // Turn 2: zero-hit memories
        { type: 'RUN_STARTED', threadId: testPage, runId: 'run-2' },
        { type: 'ACTIVITY_SNAPSHOT', messageId: msg2Id, activityType: 'memories_injected', replace: true, content: turn2Memories },
        { type: 'TEXT_MESSAGE_START', messageId: msg2Id, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: msg2Id, delta: 'I found no prior wiki notes on that topic.' },
        { type: 'TEXT_MESSAGE_END', messageId: msg2Id },
        { type: 'RUN_FINISHED', threadId: testPage, runId: 'run-2', status: 'success' },
        // Turn 3: no injected memories
        { type: 'RUN_STARTED', threadId: testPage, runId: 'run-3' },
        { type: 'TEXT_MESSAGE_START', messageId: msg3Id, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: msg3Id, delta: 'Sure thing, let me know if you need anything else.' },
        { type: 'TEXT_MESSAGE_END', messageId: msg3Id },
        { type: 'RUN_FINISHED', threadId: testPage, runId: 'run-3', status: 'success' },
      ]);

      const replaySnapshotBody = encodeSSE([
        {
          type: 'MESSAGES_SNAPSHOT',
          messages: [
            {
              id: msg1Id,
              role: 'assistant',
              content: 'AA and AAA batteries are in the **kitchen junk drawer**, and spare 9V batteries are in **bin B3** in the garage.',
              reasoning: 'Checking household storage notes.',
              toolCalls: [
                { id: 'tc-sem-model-1', type: 'function', function: { name: 'wiki_api_v1_SearchService_SemanticSearch', arguments: '' }, status: 'completed', startedAtMs: 1700000001000, completedAtMs: 1700000001500 },
                { id: 'tc-read-1', type: 'function', function: { name: 'ReadPage', arguments: '' }, status: 'completed', startedAtMs: 1700000002000, completedAtMs: 1700000002500 },
              ],
            },
            {
              id: msg2Id,
              role: 'assistant',
              content: 'I found no prior wiki notes on that topic.',
            },
            {
              id: msg3Id,
              role: 'assistant',
              content: 'Sure thing, let me know if you need anything else.',
            },
          ],
        },
        { type: 'ACTIVITY_SNAPSHOT', messageId: msg1Id, activityType: 'memories_injected', replace: true, content: turn1Memories },
        { type: 'ACTIVITY_SNAPSHOT', messageId: msg2Id, activityType: 'memories_injected', replace: true, content: turn2Memories },
      ]);

      let streamRequestCount = 0;
      await page.route(`**/api/agui/threads/${testPage}/events`, (route) => {
        streamRequestCount++;
        const body = streamRequestCount === 1 ? liveStreamBody : replaySnapshotBody;
        void route.fulfill({
          status: 200,
          headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' },
          body,
        });
      });

      const subscribeReady = page.waitForRequest(
        (req) => req.url().includes(`/api/agui/threads/${testPage}/events`),
        { timeout: REQUEST_TIMEOUT_MS },
      );
      await openChatPanel(page);
      await subscribeReady;

      const bubble1 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg1Id}"]`);
      const bubble2 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg2Id}"]`);
      const bubble3 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg3Id}"]`);
      await expect(bubble1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(bubble2).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(bubble3).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });

      // Turn 1 disclosure exists, starts collapsed, and shows injected chunk count.
      const disclosure1 = bubble1.locator('.memories-disclosure');
      await expect(disclosure1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(disclosure1).not.toHaveAttribute('open', '');
      await expect(disclosure1.locator('.memories-label')).toContainText('Memories (2 injected)');

      // Reasoning channel renders collapsed by default from AG-UI REASONING_MESSAGE_CONTENT directly.
      const reasoning1 = bubble1.locator('.reasoning-channel');
      await expect(reasoning1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(reasoning1).not.toHaveAttribute('open', '');
      await expect(bubble1.locator('.reasoning-body')).toContainText('Checking household storage notes.');

      // Tools section starts collapsed with count and reveals model-initiated SemanticSearch alongside ReadPage.
      const tools1 = bubble1.locator('.tools-disclosure');
      await expect(tools1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(tools1).not.toHaveAttribute('open', '');
      await expect(tools1.locator('.tools-label')).toContainText('Tools (2)');
      await tools1.locator('.tools-summary').click();
      await expect(tools1).toHaveAttribute('open', '');
      await expect(tools1.locator('.tool-call-chip')).toHaveCount(2);
      await expect(tools1.locator('.tool-call-chip').nth(0)).toHaveAttribute('title', /SemanticSearch/);
      await expect(tools1.locator('.tool-call-chip').nth(1)).toHaveAttribute('title', /ReadPage/);

      // Turn 2 zero-hit disclosure renders collapsed with 0 results and query preview.
      const disclosure2 = bubble2.locator('.memories-disclosure');
      await expect(disclosure2).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(disclosure2).not.toHaveAttribute('open', '');
      await expect(disclosure2.locator('.memories-label')).toContainText('Memories (0 results)');
      await expect(disclosure2.locator('.memories-preview')).toContainText('obscure topic with no hits');

      // Turn 3 without injection renders no Memories disclosure.
      await expect(bubble3.locator('.memories-disclosure')).toHaveCount(0);

      // Expand Turn 1 disclosure and verify query, provenance metadata, and verbatim chunk text.
      await disclosure1.locator('.memories-summary').click();
      await expect(disclosure1).toHaveAttribute('open', '');
      await expect(disclosure1.locator('.memories-payload')).toHaveCount(1);
      await expect(disclosure1.locator('.memory-query').nth(0)).toHaveText('where are spare batteries stored');
      await expect(disclosure1.locator('.memory-title').nth(0)).toHaveText('Household Batteries');
      await expect(disclosure1.locator('.memory-title').nth(0)).toHaveAttribute('href', '/household_batteries#batteries');
      await expect(disclosure1.locator('.memory-id').nth(0)).toHaveText('household_batteries');
      await expect(disclosure1.locator('.memory-score').nth(0)).toHaveText('score 14.874');
      await expect(disclosure1.locator('.memory-chunk').nth(0)).toHaveText(longChunk);

      // Reload the page to confirm AG-UI MESSAGES_SNAPSHOT + ACTIVITY_SNAPSHOT replay restores both disclosures.
      await page.reload();
      await expect(page.locator('#rendered')).toBeAttached({ timeout: COMPONENT_LOAD_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel .panel.open')).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      const replayedDisclosure1 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg1Id}"] .memories-disclosure`);
      await expect(replayedDisclosure1).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(replayedDisclosure1).not.toHaveAttribute('open', '');
      await expect(replayedDisclosure1.locator('.memories-label')).toContainText('Memories (2 injected)');

      const replayedDisclosure2 = page.locator(`page-chat-panel chat-message-bubble[message-id="${msg2Id}"] .memories-disclosure`);
      await expect(replayedDisclosure2).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(replayedDisclosure2.locator('.memories-label')).toContainText('Memories (0 results)');

      await expect(page.locator(`page-chat-panel chat-message-bubble[message-id="${msg3Id}"] .memories-disclosure`)).toHaveCount(0);
    });
  });

  test.describe('Turn sections order, collapsed defaults, flowed tools, and availability truth', () => {
    const testPage = 'home';
    const encodeSSE = (events: unknown[]): string =>
      events.map((evt) => `data: ${JSON.stringify(evt)}\n\n`).join('');

    test.beforeEach(async ({ page }) => {
      await page.request.delete(`/api/agui/threads/${testPage}`);
      await navigateAndWait(page);
    });

    test.afterEach(async ({ page }) => {
      await page.request.delete(`/api/agui/threads/${testPage}`);
    });

    test('should render Memories -> Thinking -> Tools -> Response in order, all collapsed on first render, with flowed wrapping tool chips and detail inspector', async ({ page }) => {
      const nowMs = Date.now();
      const msgId = 'turn-order-msg';
      const streamingMsgId = 'turn-streaming-msg';

      const memoriesPayload = {
        query: 'where are spare batteries stored',
        indexReady: true,
        isError: false,
        error: '',
        chunks: [
          {
            rank: 1,
            identifier: 'household_batteries',
            title: 'Household Batteries',
            score: 14.874,
            chunkText: 'AA and AAA alkaline batteries live in the kitchen junk drawer.',
            headingPath: ['Storage', 'Batteries'],
            headingSlug: 'batteries',
            chunkOrdinal: 0,
            chunkCount: 1,
          },
        ],
      };

      const sseBody = encodeSSE([
        {
          type: 'MESSAGES_SNAPSHOT',
          messages: [
            {
              id: msgId,
              role: 'assistant',
              content: 'AA and AAA batteries are in the **kitchen junk drawer**.',
              reasoning: 'Reviewing injected memory and verifying counts with tools.',
              toolCalls: [
                { id: 'tc-1', type: 'function', function: { name: 'ReadPage', arguments: '{"page":"batteries"}' }, status: 'completed', kind: 'read', detail: 'batteries', result: '{"ok":true}', startedAtMs: nowMs - 5000, completedAtMs: nowMs - 4860 },
                { id: 'tc-2', type: 'function', function: { name: 'Search', arguments: '{"q":"9V"}' }, status: 'completed', kind: 'search', detail: '9V', result: '{"hits":1}', startedAtMs: nowMs - 4800, completedAtMs: nowMs - 4500 },
                { id: 'tc-3', type: 'function', function: { name: 'ListPages', arguments: '{}' }, status: 'completed', kind: 'read', detail: '', result: '[]', startedAtMs: nowMs - 4400, completedAtMs: nowMs - 4250 },
                { id: 'tc-4', type: 'function', function: { name: 'GetMeta', arguments: '{}' }, status: 'completed', kind: 'read', detail: '', result: '{}', startedAtMs: nowMs - 4200, completedAtMs: nowMs - 4120 },
                { id: 'tc-5', type: 'function', function: { name: 'EditPage', arguments: '{"page":"garage"}' }, status: 'failed', kind: 'edit', detail: 'garage', errorMessage: 'permission denied', startedAtMs: nowMs - 4000, completedAtMs: nowMs - 3850 },
                { id: 'tc-6', type: 'function', function: { name: 'Verify', arguments: '{}' }, status: 'in_progress', kind: 'execute', detail: 'checking log', startedAtMs: nowMs - 2500 },
              ],
            },
            {
              id: streamingMsgId,
              role: 'assistant',
              content: '',
              reasoning: 'Still reasoning before emitting any response text.',
            },
          ],
        },
        { type: 'ACTIVITY_SNAPSHOT', messageId: msgId, activityType: 'memories_injected', replace: true, content: memoriesPayload },
      ]);

      await page.route(`**/api/agui/threads/${testPage}/events`, (route) => {
        void route.fulfill({
          status: 200,
          headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' },
          body: sseBody,
        });
      });

      await openChatPanel(page);

      const bubble = page.locator(`page-chat-panel chat-message-bubble[message-id="${msgId}"]`);
      const streamingBubble = page.locator(`page-chat-panel chat-message-bubble[message-id="${streamingMsgId}"]`);
      await expect(bubble).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(streamingBubble).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });

      const memories = bubble.locator('.memories-disclosure');
      const reasoning = bubble.locator('.reasoning-channel');
      const tools = bubble.locator('.tools-disclosure');
      const content = bubble.locator('.content');

      // 1. All three sections start collapsed on first render (including streaming reasoning-only!).
      await expect(memories).not.toHaveAttribute('open', '');
      await expect(reasoning).not.toHaveAttribute('open', '');
      await expect(tools).not.toHaveAttribute('open', '');
      await expect(tools.locator('.tools-summary')).toContainText('Tools (6)');
      await expect(tools.locator('.tools-summary')).toContainText('1 running');
      await expect(tools.locator('.tools-summary')).toContainText('1 failed');

      const streamingReasoning = streamingBubble.locator('.reasoning-channel');
      await expect(streamingReasoning).not.toHaveAttribute('open', '');
      await expect(streamingReasoning.locator('.reasoning-summary')).toContainText('Thinking…');

      // 2. Visual top-to-bottom order matches actual turn execution: Memories < Thinking < Tools < Response.
      const [memBox, reasonBox, toolsBox, contentBox] = await Promise.all([
        memories.boundingBox(),
        reasoning.boundingBox(),
        tools.boundingBox(),
        content.boundingBox(),
      ]);
      expect(memBox).not.toBeNull();
      expect(reasonBox).not.toBeNull();
      expect(toolsBox).not.toBeNull();
      expect(contentBox).not.toBeNull();
      expect(memBox!.y).toBeLessThan(reasonBox!.y);
      expect(reasonBox!.y).toBeLessThan(toolsBox!.y);
      expect(toolsBox!.y).toBeLessThan(contentBox!.y);

      // 3. Expanding Tools reveals compact flowing/wrapping chips (multiple chips per row, wrapping across rows).
      await tools.locator('.tools-summary').click();
      await expect(tools).toHaveAttribute('open', '');

      const chips = tools.locator('.tool-call-chip');
      await expect(chips).toHaveCount(6);
      await expect(chips.nth(0).locator('.tool-call-name')).toHaveText('ReadPage');
      await expect(chips.nth(0).locator('.tool-call-elapsed')).toHaveText('140ms');
      await expect(chips.nth(4).locator('.tool-call-name')).toHaveText('EditPage');
      await expect(chips.nth(5).locator('.tool-call-name')).toHaveText('Verify');

      const chipBoxes = await Promise.all(
        Array.from({ length: 6 }, (_, i) => chips.nth(i).boundingBox()),
      );
      for (const b of chipBoxes) {
        expect(b).not.toBeNull();
      }
      // At least two chips share the first row horizontally (flowing, not stacked full-width bars).
      expect(Math.abs(chipBoxes[0]!.y - chipBoxes[1]!.y)).toBeLessThan(6);
      expect(chipBoxes[1]!.x).toBeGreaterThan(chipBoxes[0]!.x);
      // Across 6 chips inside the 350px chat drawer, chips wrap onto subsequent rows.
      expect(chipBoxes[5]!.y).toBeGreaterThan(chipBoxes[0]!.y);

      // 4. Tapping an expandable chip opens the per-call modal dialog (never an inline inspector).
      await chips.nth(4).click();
      await expect(bubble.locator('.tool-call-inspector')).toHaveCount(0);
      const modal = bubble.locator('chat-tool-call-dialog dialog');
      await expect(modal).toBeVisible();
      await expect(modal).toHaveClass(/failed/);
      await expect(modal.locator('.dialog-title')).toHaveText('EditPage');
      await expect(modal.locator('.tool-call-error')).toContainText('permission denied');
      await expect(modal.locator('.tool-call-arguments')).toContainText('"page": "garage"');
      // Only the selected call's payload is shown (not sibling ReadPage payload).
      await expect(modal).not.toContainText('"page": "batteries"');

      // Closing via Escape closes the modal and returns focus to the originating chip.
      await page.keyboard.press('Escape');
      await expect(modal).not.toBeVisible();
      await expect
        .poll(
          () => page.evaluate((id) => {
            const panel = document.querySelector('page-chat-panel');
            const msgBubble = panel?.shadowRoot?.querySelector(`chat-message-bubble[message-id="${id}"]`);
            const active = msgBubble?.shadowRoot?.activeElement;
            return active?.getAttribute('data-tool-call-id') ?? null;
          }, msgId),
          { timeout: PANEL_INTERACTION_TIMEOUT_MS },
        )
        .toBe('tc-5');
    });

    test('should open per-call tool detail modal via click and keyboard, update live while open, and close via button, backdrop, and Escape', async ({ page }) => {
      const nowMs = Date.now();
      const msgId = 'tool-modal-msg';

      const sseBody = encodeSSE([
        {
          type: 'MESSAGES_SNAPSHOT',
          messages: [
            {
              id: msgId,
              role: 'assistant',
              content: 'Checked the page and running verification.',
              toolCalls: [
                {
                  id: 'tc-read',
                  type: 'function',
                  function: { name: 'ReadPage', arguments: '{"identifier":"household_batteries","includeFrontmatter":true}' },
                  status: 'completed',
                  kind: 'read',
                  detail: 'household_batteries',
                  result: '{"title":"Household Batteries","chunks":2}',
                  startedAtMs: nowMs - 4000,
                  completedAtMs: nowMs - 3650,
                },
                {
                  id: 'tc-live',
                  type: 'function',
                  function: { name: 'VerifyStock', arguments: '{"location":"pantry"}' },
                  status: 'in_progress',
                  kind: 'execute',
                  detail: 'checking pantry log',
                  startedAtMs: nowMs - 2000,
                },
                {
                  id: 'tc-empty',
                  type: 'function',
                  function: { name: 'NoPayloadOp', arguments: '' },
                  status: 'completed',
                  kind: 'other',
                  detail: '',
                  startedAtMs: nowMs - 1000,
                  completedAtMs: nowMs - 900,
                },
              ],
            },
          ],
        },
      ]);

      await page.route(`**/api/agui/threads/${testPage}/events`, (route) => {
        void route.fulfill({
          status: 200,
          headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' },
          body: sseBody,
        });
      });

      await openChatPanel(page);

      const bubble = page.locator(`page-chat-panel chat-message-bubble[message-id="${msgId}"]`);
      const tools = bubble.locator('.tools-disclosure');
      await expect(tools).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await tools.locator('.tools-summary').click();
      await expect(tools).toHaveAttribute('open', '');

      const readChip = tools.locator('.tool-call-chip[data-tool-call-id="tc-read"]');
      const liveChip = tools.locator('.tool-call-chip[data-tool-call-id="tc-live"]');
      const emptyChip = tools.locator('.tool-call-chip[data-tool-call-id="tc-empty"]');
      const modal = bubble.locator('chat-tool-call-dialog dialog');

      // Payload-less chip stays non-activatable (span, does not open modal).
      await expect(emptyChip).not.toHaveClass(/expandable/);
      await emptyChip.click();
      await expect(modal).not.toBeVisible();

      // 1. Click ReadPage chip -> modal opens with full payload and closes via Close button with focus return.
      await readChip.click();
      await expect(modal).toBeVisible();
      await expect(bubble.locator('.tool-call-inspector')).toHaveCount(0);
      await expect(modal.locator('.dialog-title')).toHaveText('ReadPage');
      await expect(modal.locator('.kind-glyph')).toHaveText('📄');
      await expect(modal.locator('.status-badge')).toContainText('Completed');
      await expect(modal.locator('.tool-call-timing-duration')).toHaveText('350ms');
      await expect(modal.locator('.tool-call-arguments')).toContainText('"identifier": "household_batteries"');
      await expect(modal.locator('.tool-call-output')).toContainText('"chunks": 2');
      await expect(modal.locator('.tool-call-detail')).toHaveText('household_batteries');
      await expect(modal).not.toContainText('VerifyStock');

      await modal.locator('.dialog-close-btn').click();
      await expect(modal).not.toBeVisible();
      await expect
        .poll(
          () => page.evaluate((id) => {
            const panel = document.querySelector('page-chat-panel');
            const msgBubble = panel?.shadowRoot?.querySelector(`chat-message-bubble[message-id="${id}"]`);
            return msgBubble?.shadowRoot?.activeElement?.getAttribute('data-tool-call-id') ?? null;
          }, msgId),
          { timeout: PANEL_INTERACTION_TIMEOUT_MS },
        )
        .toBe('tc-read');

      // 2. Open via Enter on focused chip -> close via backdrop click.
      await page.keyboard.press('Enter');
      await expect(modal).toBeVisible();
      // Click top-left corner of the viewport (outside centered desktop dialog -> backdrop).
      await page.mouse.click(5, 5);
      await expect(modal).not.toBeVisible();

      // 3. Open live tool call via Space -> verify modal reflects live state updates while open.
      await liveChip.focus();
      await page.keyboard.press('Space');
      await expect(modal).toBeVisible();
      await expect(modal.locator('.dialog-title')).toHaveText('VerifyStock');
      await expect(modal.locator('.status-badge')).toContainText('Running');

      // Push live completion update to the running tool call while modal stays open.
      await page.evaluate((id) => {
        const panel = document.querySelector('page-chat-panel') as (HTMLElement & {
          messages: Array<{ id: string; toolCalls: Array<Record<string, unknown>> }>;
        }) | null;
        if (!panel) return;
        const targetMsg = panel.messages.find((m) => m.id === id);
        const targetTc = targetMsg?.toolCalls.find((tc) => tc['toolCallId'] === 'tc-live');
        if (targetMsg && targetTc) {
          targetTc['status'] = 'completed';
          targetTc['result'] = '{"verified":true,"remaining":4}';
          targetTc['completedAtMs'] = Date.now();
          targetMsg.toolCalls = [...targetMsg.toolCalls];
          panel.messages = [...panel.messages];
        }
      }, msgId);

      await expect(modal).toBeVisible();
      await expect(modal.locator('.status-badge')).toContainText('Completed', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(modal.locator('.tool-call-output')).toContainText('"verified": true');
      await expect(modal.locator('.tool-call-output')).toContainText('"remaining": 4');

      // Close via footer Close button.
      await modal.locator('.dialog-footer-close-btn').click();
      await expect(modal).not.toBeVisible();
    });

    test('should render the tool detail modal as a near-full-screen sheet on mobile viewports', async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      const nowMs = Date.now();
      const msgId = 'tool-modal-mobile-msg';

      const sseBody = encodeSSE([
        {
          type: 'MESSAGES_SNAPSHOT',
          messages: [
            {
              id: msgId,
              role: 'assistant',
              content: 'Read the page.',
              toolCalls: [
                {
                  id: 'tc-mobile',
                  type: 'function',
                  function: { name: 'ReadPage', arguments: '{"identifier":"home"}' },
                  status: 'completed',
                  kind: 'read',
                  detail: 'home',
                  result: '{"ok":true}',
                  startedAtMs: nowMs - 1000,
                  completedAtMs: nowMs - 800,
                },
              ],
            },
          ],
        },
      ]);

      await page.route(`**/api/agui/threads/${testPage}/events`, (route) => {
        void route.fulfill({
          status: 200,
          headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' },
          body: sseBody,
        });
      });

      await openChatPanel(page);

      const bubble = page.locator(`page-chat-panel chat-message-bubble[message-id="${msgId}"]`);
      const tools = bubble.locator('.tools-disclosure');
      await tools.locator('.tools-summary').click();
      await tools.locator('.tool-call-chip.expandable').click();

      const modal = bubble.locator('chat-tool-call-dialog dialog');
      await expect(modal).toBeVisible();
      const box = await modal.boundingBox();
      expect(box).not.toBeNull();
      // Full mobile viewport width and near-full-screen height (~92dvh), leaving a top backdrop tap strip.
      expect(box!.width).toBeGreaterThanOrEqual(385);
      expect(box!.height).toBeGreaterThan(700);
      expect(box!.y).toBeGreaterThan(20);

      // In-flow <chat-tool-call-dialog> host must stay collapsed (0px height) so opening does not cause a scroll jump.
      const hostBox = await bubble.locator('chat-tool-call-dialog').boundingBox();
      expect(hostBox).not.toBeNull();
      expect(hostBox!.height).toBe(0);

      // Tapping the top backdrop strip closes the mobile sheet.
      await page.mouse.click(195, 15);
      await expect(modal).not.toBeVisible();
    });

    test('should derive agent selector availability from live thread status with no bound agent unavailable note', async ({ page }) => {
      await page.route(`**/api/agui/threads/${testPage}/status`, (route) => {
        void route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            threadId: testPage,
            connected: true,
            running: false,
            agentId: 'local-acp',
            agentDisplayName: 'Local Agent',
            messageCount: 0,
            pendingInterruptCount: 0,
          }),
        });
      });

      await page.goto('/home/view');
      await expect(page.locator('#rendered')).toBeAttached({ timeout: COMPONENT_LOAD_TIMEOUT_MS });
      await openChatPanel(page);

      // Wait for live thread status poll and any transition-triggered agent-selector load to settle.
      await expect(page.locator('page-chat-panel .composer-input')).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect
        .poll(
          () => page.evaluate(() => {
            const panel = document.querySelector('page-chat-panel');
            const selector = panel?.shadowRoot?.querySelector('agent-selector') as (HTMLElement & Record<string, unknown>) | null;
            return selector ? !selector['_loading'] : false;
          }),
          { timeout: PANEL_INTERACTION_TIMEOUT_MS },
        )
        .toBe(true);

      // Stub agent-selector's gRPC client test seam so inventory reports stale available=false
      // while live thread status reports connected=true, then refresh through the real _loadData() path.
      await page.evaluate(() => {
        const panel = document.querySelector('page-chat-panel');
        const selector = panel?.shadowRoot?.querySelector('agent-selector') as (HTMLElement & {
          client: {
            listAgents: () => Promise<{ agents: Array<{ id: string; displayName: string; description: string; available: boolean }> }>;
            getPageAgent: () => Promise<{ agent: { id: string; displayName: string; description: string; available: boolean }; updatedAt: string; explicitlySet: boolean }>;
          };
          refresh: () => void;
        }) | null;
        if (selector) {
          const staleAgent = {
            id: 'local-acp',
            displayName: 'Local Agent',
            description: 'Local ACP pool',
            available: false,
          };
          selector.client = {
            listAgents: () => Promise.resolve({ agents: [staleAgent] }),
            getPageAgent: () => Promise.resolve({ agent: staleAgent, updatedAt: '', explicitlySet: true }),
          };
          selector.refresh();
        }
      });

      await expect(page.locator('page-chat-panel .composer-input')).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel .status-banner.disconnected')).toHaveCount(0);
      await expect(page.locator('page-chat-panel agent-selector')).toBeVisible({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel agent-selector .desired-unavailable-hint')).toHaveCount(0);
      await expect(page.locator('page-chat-panel agent-selector .current-agent .availability-dot.available')).toHaveCount(1, { timeout: PANEL_INTERACTION_TIMEOUT_MS });

      // Opening the dropdown also reflects live availability for the active agent (no "Not connected").
      await page.locator('page-chat-panel agent-selector .current-agent').click();
      await expect(page.locator('page-chat-panel agent-selector .agent-option .availability-dot.available')).toHaveCount(1, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel agent-selector .agent-option-unavailable')).toHaveCount(0);
    });
  });
});

