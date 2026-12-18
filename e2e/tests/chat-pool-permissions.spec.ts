import { test, expect, type Page } from '@playwright/test';

// Timeouts
const COMPONENT_LOAD_TIMEOUT_MS = 15000;
const PANEL_INTERACTION_TIMEOUT_MS = 5000;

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
  value: unknown,
): Promise<void> {
  await page.evaluate(
    ([p, v]) => {
      return customElements.whenDefined('page-chat-panel').then(() => {
        const el = document.querySelector('page-chat-panel');
        if (el) (el as HTMLElement & Record<string, unknown>)[p] = v;
      });
    },
    [prop, value] as [string, unknown],
  );
}

/**
 * Set the messages array on page-chat-panel.
 */
async function setChatPanelMessages(
  page: Page,
  messages: Array<{
    id: string;
    sender: 'user' | 'assistant' | 'system';
    content: string;
    reasoning?: string;
    renderedHtml: string;
    senderName: string;
    replyToId: string;
    edited: boolean;
    toolCalls: Array<{ toolCallId: string; title: string; status: string; kind?: string; detail?: string; startedAtMs?: number; completedAtMs?: number | null }>;
    plan?: Array<{ content: string; status: string; priority: string }>;
  }>,
): Promise<void> {
  await page.evaluate(
    (msgs) => {
      return customElements.whenDefined('page-chat-panel').then(() => {
        const el = document.querySelector('page-chat-panel');
        if (!el) return;
        const typedEl = el as HTMLElement & Record<string, unknown>;
        typedEl['messages'] = msgs.map((m) => ({
          ...m,
          reasoning: m.reasoning ?? '',
          agentDisplayName: '',
          systemEvent: false,
          timestamp: new Date(),
          toolCalls: (m.toolCalls ?? []).map((tc) => ({ kind: '', detail: '', startedAtMs: 0, completedAtMs: null, ...tc })),
          plan: m.plan ?? [],
          injectedMemories: null,
        }));
      });
    },
    messages,
  );
}

/** Wait for Lit to complete its update cycle on page-chat-panel. */
async function waitForUpdate(page: Page): Promise<void> {
  await page.evaluate(() => {
    return customElements.whenDefined('page-chat-panel').then(() => {
      const el = document.querySelector('page-chat-panel');
      if (el && 'updateComplete' in el) {
        return (el as HTMLElement & { updateComplete: Promise<boolean> }).updateComplete;
      }
    });
  });
}

test.describe('chat-pool: Chat Pool and Permissions', () => {
  test.setTimeout(60000);

  test.describe('Chat panel status states', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
    });

    test('should show FAB as disabled when agent is not connected', async ({ page }) => {
      const fab = page.locator('page-chat-panel .fab');
      await expect(fab).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(fab).toHaveClass(/disabled/, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show FAB without disabled class when agentConnected is true', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await waitForUpdate(page);

      const fab = page.locator('page-chat-panel .fab');
      await expect(fab).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(fab).not.toHaveClass(/disabled/, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should enable composer input and send button when agentConnected is true', async ({ page }) => {
      await openChatPanel(page);
      await setChatPanelProperty(page, 'agentConnected', true);
      await waitForUpdate(page);

      await expect(page.locator('page-chat-panel .composer-input')).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await page.locator('page-chat-panel .composer-input').fill('draft');
      await expect(page.locator('page-chat-panel .send-button')).toBeEnabled({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });
  });

  test.describe('Permission prompt rendering', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
      await openChatPanel(page);
    });

    test('should render permission prompt when pendingPermission is set', async ({ page }) => {
      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-1',
        title: 'File Access',
        description: 'Allow reading /etc/config?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant read access' },
          { optionId: 'allow-once', label: 'Allow Once', description: 'Grant one-time access' },
        ],
      });
      await waitForUpdate(page);

      const prompt = page.locator('page-chat-panel .permission-prompt');
      await expect(prompt).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show permission title text', async ({ page }) => {
      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-2',
        title: 'File Access',
        description: 'Allow reading /etc/config?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant read access' },
        ],
      });
      await waitForUpdate(page);

      const titleEl = page.locator('page-chat-panel .permission-title');
      await expect(titleEl).toContainText('Permission requested', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show permission description with title and description text', async ({ page }) => {
      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-3',
        title: 'File Access',
        description: 'Allow reading /etc/config?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant read access' },
        ],
      });
      await waitForUpdate(page);

      const descEl = page.locator('page-chat-panel .permission-description');
      await expect(descEl).toContainText('File Access', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(descEl).toContainText('Allow reading /etc/config?', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should render option buttons for each permission option', async ({ page }) => {
      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-4',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
          { optionId: 'allow-once', label: 'Allow Once', description: 'One-time access' },
        ],
      });
      await waitForUpdate(page);

      const optionBtns = page.locator('page-chat-panel .permission-btn:not(.cancel)');
      await expect(optionBtns).toHaveCount(2, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(optionBtns.nth(0)).toHaveText('Allow');
      await expect(optionBtns.nth(1)).toHaveText('Allow Once');
    });

    test('should render Deny button', async ({ page }) => {
      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-5',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
        ],
      });
      await waitForUpdate(page);

      const denyBtn = page.locator('page-chat-panel .permission-btn.cancel');
      await expect(denyBtn).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(denyBtn).toHaveText('Deny');
    });

    test('should clear permission prompt when an option button is clicked', async ({ page }) => {
      // Intercept POST /api/agui/run resume call so the click handler completes
      await page.route('**/api/agui/run', (route) => {
        void route.fulfill({
          status: 202,
          contentType: 'application/json',
          body: JSON.stringify({ threadId: 'home', runId: 'run-perm-6' }),
        });
      });

      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-6',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
        ],
      });
      await waitForUpdate(page);

      const optionBtn = page.locator('page-chat-panel .permission-btn:not(.cancel)').first();
      await optionBtn.click();

      await expect(page.locator('page-chat-panel .permission-prompt')).not.toBeAttached({
        timeout: PANEL_INTERACTION_TIMEOUT_MS,
      });
    });

    test('should clear permission prompt when Deny button is clicked', async ({ page }) => {
      await page.route('**/api/agui/run', (route) => {
        void route.fulfill({
          status: 202,
          contentType: 'application/json',
          body: JSON.stringify({ threadId: 'home', runId: 'run-perm-7' }),
        });
      });

      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-7',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
        ],
      });
      await waitForUpdate(page);

      const denyBtn = page.locator('page-chat-panel .permission-btn.cancel');
      await denyBtn.click();

      await expect(page.locator('page-chat-panel .permission-prompt')).not.toBeAttached({
        timeout: PANEL_INTERACTION_TIMEOUT_MS,
      });
    });

    test('should send AG-UI resume entry when an option is clicked', async ({ page }) => {
      let capturedBody: string | null = null;

      await page.route('**/api/agui/run', (route) => {
        capturedBody = route.request().postData();
        void route.fulfill({
          status: 202,
          contentType: 'application/json',
          body: JSON.stringify({ threadId: 'home', runId: 'run-perm-8' }),
        });
      });

      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-8',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
        ],
      });
      await waitForUpdate(page);

      const optionBtn = page.locator('page-chat-panel .permission-btn:not(.cancel)').first();

      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('/api/agui/run') && req.method() === 'POST',
        { timeout: PANEL_INTERACTION_TIMEOUT_MS },
      );

      await optionBtn.click();
      await requestPromise;

      expect(capturedBody).not.toBeNull();
      const parsed = JSON.parse(capturedBody!) as { threadId: string; resume: Array<{ interruptId: string; response: string }> };
      expect(parsed.threadId).toBe('home');
      expect(parsed.resume).toEqual([{ interruptId: 'perm-8', response: 'allow' }]);
    });

    test('should send AG-UI cancelled resume entry when Deny is clicked', async ({ page }) => {
      let capturedBody: string | null = null;

      await page.route('**/api/agui/run', (route) => {
        capturedBody = route.request().postData();
        void route.fulfill({
          status: 202,
          contentType: 'application/json',
          body: JSON.stringify({ threadId: 'home', runId: 'run-perm-9' }),
        });
      });

      await setChatPanelProperty(page, 'pendingPermission', {
        requestId: 'perm-9',
        title: 'Tool Use',
        description: 'Run shell command?',
        options: [
          { optionId: 'allow', label: 'Allow', description: 'Grant access' },
        ],
      });
      await waitForUpdate(page);

      const denyBtn = page.locator('page-chat-panel .permission-btn.cancel');

      const requestPromise = page.waitForRequest(
        (req) => req.url().includes('/api/agui/run') && req.method() === 'POST',
        { timeout: PANEL_INTERACTION_TIMEOUT_MS },
      );

      await denyBtn.click();
      await requestPromise;

      expect(capturedBody).not.toBeNull();
      const parsed = JSON.parse(capturedBody!) as { threadId: string; resume: Array<{ interruptId: string; response: string }> };
      expect(parsed.threadId).toBe('home');
      expect(parsed.resume).toEqual([{ interruptId: 'perm-9', response: 'cancelled' }]);
    });
  });

  test.describe('Tool call rendering', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
      await openChatPanel(page);
    });

    test('should group completed and failed tool calls in a collapsed-by-default tools section with compact chips', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-1',
          sender: 'assistant',
          content: 'Ran some tools...',
          renderedHtml: '<p>Ran some tools...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'read_file', status: 'completed' },
            { toolCallId: 'tc-2', title: 'write_file', status: 'failed' },
          ],
        },
      ]);
      await waitForUpdate(page);

      const toolsSection = page.locator('page-chat-panel chat-message-bubble .tools-disclosure');
      await expect(toolsSection).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(toolsSection).not.toHaveAttribute('open', '');
      await expect(toolsSection.locator('.tools-summary')).toContainText('Tools (2)');
      await expect(toolsSection.locator('.tools-summary')).toContainText('1 failed');

      await toolsSection.locator('.tools-summary').click();
      await expect(toolsSection).toHaveAttribute('open', '');

      const chips = toolsSection.locator('.tool-call-chip');
      await expect(chips).toHaveCount(2, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should render an in-progress tool call as a live compact chip inside the tools section', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-2',
          sender: 'assistant',
          content: 'Running...',
          renderedHtml: '<p>Running...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'read_file', status: 'in_progress', kind: 'read', detail: 'server/site.go:42' },
          ],
        },
      ]);
      await waitForUpdate(page);

      const toolsSection = page.locator('page-chat-panel chat-message-bubble .tools-disclosure');
      await expect(toolsSection).not.toHaveAttribute('open', '');
      await expect(toolsSection.locator('.tools-summary')).toContainText('Tools (1)');
      await expect(toolsSection.locator('.tools-summary')).toContainText('1 running');

      await toolsSection.locator('.tools-summary').click();
      await expect(toolsSection.locator('.tool-call-chip.live'))
        .toHaveCount(1, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show the hourglass icon for in_progress tool calls', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-3',
          sender: 'assistant',
          content: 'Running...',
          renderedHtml: '<p>Running...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'read_file', status: 'in_progress' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await page.locator('page-chat-panel chat-message-bubble .tools-summary').click();
      const statusIcon = page.locator('page-chat-panel chat-message-bubble .tool-call-chip.live .status-icon');
      await expect(statusIcon).toContainText('\u23F3', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show the check mark icon for completed tool calls', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-4',
          sender: 'assistant',
          content: 'Done.',
          renderedHtml: '<p>Done.</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'read_file', status: 'completed' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await page.locator('page-chat-panel chat-message-bubble .tools-summary').click();
      const statusIcon = page.locator('page-chat-panel chat-message-bubble .tool-call-chip .status-icon');
      await expect(statusIcon).toContainText('\u2705', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show the cross mark icon for failed tool calls', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-5',
          sender: 'assistant',
          content: 'Error occurred.',
          renderedHtml: '<p>Error occurred.</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'write_file', status: 'failed' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await page.locator('page-chat-panel chat-message-bubble .tools-summary').click();
      const statusIcon = page.locator('page-chat-panel chat-message-bubble .tool-call-chip.failed .status-icon');
      await expect(statusIcon).toContainText('\u274C', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should reveal the detail line when inspecting a live tool call chip', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-6',
          sender: 'assistant',
          content: 'Working...',
          renderedHtml: '<p>Working...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'search_code', status: 'in_progress', kind: 'search', detail: 'searching internal/...' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await page.locator('page-chat-panel chat-message-bubble .tools-summary').click();
      await page.locator('page-chat-panel chat-message-bubble .tool-call-chip.expandable').click();

      const modalDialog = page.locator('page-chat-panel chat-message-bubble chat-tool-call-dialog dialog');
      await expect(modalDialog).toBeVisible({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      const detail = modalDialog.locator('.tool-call-detail');
      await expect(detail).toContainText('searching internal/', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel chat-message-bubble .tool-call-inspector')).toHaveCount(0);
    });

    test('should display the tool call name and title attribute on the completed chip', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-7',
          sender: 'assistant',
          content: 'Done.',
          renderedHtml: '<p>Done.</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [
            { toolCallId: 'tc-1', title: 'search_code', status: 'completed' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await page.locator('page-chat-panel chat-message-bubble .tools-summary').click();
      const chip = page.locator('page-chat-panel chat-message-bubble .tool-call-chip');
      await expect(chip.locator('.tool-call-name')).toHaveText('search_code', { timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(chip).toHaveAttribute('title', /search_code/, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });
  });

  test.describe('Plan progress', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
      await openChatPanel(page);
    });

    test('should render the plan block with an entry per plan item', async ({ page }) => {
      await setChatPanelProperty(page, 'agentConnected', true);
      await setChatPanelMessages(page, [
        {
          id: 'msg-plan-1',
          sender: 'assistant',
          content: 'Working the plan...',
          renderedHtml: '<p>Working the plan...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [],
          plan: [
            { content: 'Investigate', status: 'completed', priority: 'high' },
            { content: 'Implement', status: 'in_progress', priority: 'high' },
            { content: 'Verify', status: 'pending', priority: 'medium' },
          ],
        },
      ]);
      await waitForUpdate(page);

      await expect(page.locator('page-chat-panel chat-message-bubble .plan-block'))
        .toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(page.locator('page-chat-panel chat-message-bubble .plan-entry'))
        .toHaveCount(3, { timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });
  });

  test.describe('Streaming edits', () => {
    test.beforeEach(async ({ page }) => {
      await navigateAndWait(page);
      await openChatPanel(page);
      await setChatPanelProperty(page, 'agentConnected', true);
    });

    test('should not show "(edited)" indicator when message edited flag is false', async ({ page }) => {
      await setChatPanelMessages(page, [
        {
          id: 'msg-stream-1',
          sender: 'assistant',
          content: 'Streaming content...',
          renderedHtml: '<p>Streaming content...</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: false,
          toolCalls: [],
        },
      ]);
      await waitForUpdate(page);

      const editedIndicator = page.locator('page-chat-panel chat-message-bubble .edited-indicator');
      await expect(editedIndicator).not.toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
    });

    test('should show "(edited)" indicator when message edited flag is true', async ({ page }) => {
      await setChatPanelMessages(page, [
        {
          id: 'msg-stream-2',
          sender: 'assistant',
          content: 'Final content after edit.',
          renderedHtml: '<p>Final content after edit.</p>',
          senderName: 'Bot',
          replyToId: '',
          edited: true,
          toolCalls: [],
        },
      ]);
      await waitForUpdate(page);

      const editedIndicator = page.locator('page-chat-panel chat-message-bubble .edited-indicator');
      await expect(editedIndicator).toBeAttached({ timeout: PANEL_INTERACTION_TIMEOUT_MS });
      await expect(editedIndicator).toContainText('(edited)');
    });
  });
});
