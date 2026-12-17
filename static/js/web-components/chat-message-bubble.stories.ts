import type { Meta, StoryObj } from '@storybook/web-components-vite';
import { html } from 'lit';
import { action } from 'storybook/actions';
import './chat-message-bubble.js';
import type { ToolCallState, PlanEntryState, InjectedMemoriesState } from './page-chat-panel.js';

const meta: Meta = {
  title: 'Chat/MessageBubble',
  component: 'chat-message-bubble',
  parameters: {
    layout: 'padded',
    backgrounds: { default: 'dark' },
    docs: {
      description: {
        component: 'A single chat message bubble supporting user/assistant styling, native AG-UI reasoning, threading, edit state, live tool-use progress, harness-injected memories, and plan display.',
      },
    },
  },
};

export default meta;
type Story = StoryObj;

const assistantHtml = '<p>Of course! I can see this page has a <strong>checklist</strong> and some <em>frontmatter</em>. What would you like to change?</p>';
const editedHtml = "<p>I've updated the description. Let me know if you'd like further changes.</p>";
const replyHtml = '<p>Regarding your earlier question about the frontmatter...</p>';
const longHtml = "<p>Here's a comprehensive analysis of your page structure:</p><ul><li>The frontmatter contains 12 fields including inventory tracking</li><li>There are 3 checklists with a total of 47 items</li><li>The blog section has 5 published articles</li><li>Several template macros are in use: LinkTo, Checklist, and Blog</li></ul><p>I'd recommend organizing the checklists by priority and archiving completed items to keep the page manageable.</p>";

export const UserMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-1"
      .sender=${'user'}
      sender-name="Brendan"
      content="Hey Assistant, can you help me with this page?"
    ></chat-message-bubble>
  `,
};

export const AssistantMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-2"
      .sender=${'assistant'}
      .renderedHtml=${assistantHtml}
    ></chat-message-bubble>
  `,
};

export const EditedMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-3"
      .sender=${'assistant'}
      .renderedHtml=${editedHtml}
      ?edited=${true}
    ></chat-message-bubble>
  `,
};

export const WithReplyLink: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-6"
      .sender=${'assistant'}
      .renderedHtml=${replyHtml}
      reply-to-id="msg-1"
      @scroll-to-message=${action('scroll-to-message')}
    ></chat-message-bubble>
  `,
  parameters: {
    docs: {
      description: {
        story: 'Message with a reply-to link. Click the reply indicator to trigger a scroll-to-message event. Open browser dev tools to see the action log.',
      },
    },
  },
};

export const LongContent: Story = {
  render: () => html`
    <div style="max-width: 350px;">
      <chat-message-bubble
        message-id="msg-7"
        .sender=${'assistant'}
        .renderedHtml=${longHtml}
      ></chat-message-bubble>
    </div>
  `,
};

export const LiveToolCall: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-live-1',
        title: 'Reading page content',
        status: 'in_progress',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        completedAtMs: null, startedAtMs: Date.now() - 4200,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-live-tc"
        .sender=${'assistant'}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A tool call in the in_progress state renders inside the collapsed-by-default Tools section (showing "1 running" in the header). Expand Tools to see the compact live chip with title and ticking elapsed time; tap the chip to open its per-call detail modal.',
      },
    },
  },
};

export const PendingToolCall: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-pending-1',
        title: 'Searching wiki',
        status: 'pending',
        kind: 'search',
        detail: '',
        completedAtMs: null, startedAtMs: Date.now(),
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-pending-tc"
        .sender=${'assistant'}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A pending tool call renders inside the collapsed-by-default Tools section as a live compact chip.',
      },
    },
  },
};

export const CompletedToolCall: Story = {
  render: () => {
    const nowMs = Date.now();
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-done-1',
        title: 'Read InventoryPage',
        status: 'completed',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        startedAtMs: nowMs - 3000,
        completedAtMs: nowMs - 1200,
      },
      {
        toolCallId: 'tc-done-2',
        title: 'Search for matching items',
        status: 'completed',
        kind: 'search',
        detail: 'query: hammer',
        startedAtMs: nowMs - 1500,
        completedAtMs: nowMs - 800,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-done-tc"
        .sender=${'assistant'}
        .renderedHtml=${'<p>Done! Found 3 matching items in the inventory.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Completed tool calls live inside the collapsible Tools section before the response text and flow as compact chips showing status, kind glyph, tool name, and duration.',
      },
    },
  },
};

export const FailedToolCall: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-fail-1',
        title: 'Execute shell command',
        status: 'failed',
        kind: 'execute',
        detail: 'Exit code 127: command not found',
        completedAtMs: null, startedAtMs: Date.now() - 800,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-fail-tc"
        .sender=${'assistant'}
        .renderedHtml=${'<p>I encountered an error while trying to run the command.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A failed tool call highlights "1 failed" in the Tools header and renders as a failed compact chip with the ❌ icon.',
      },
    },
  },
};

export const MixedToolCalls: Story = {
  render: () => {
    const nowMs = Date.now();
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-mix-1',
        title: 'Read InventoryPage',
        status: 'completed',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        startedAtMs: nowMs - 8000,
        completedAtMs: nowMs - 6500,
      },
      {
        toolCallId: 'tc-mix-2',
        title: 'Search for hammer',
        status: 'completed',
        kind: 'search',
        detail: 'query: hammer',
        startedAtMs: nowMs - 6000,
        completedAtMs: nowMs - 5300,
      },
      {
        toolCallId: 'tc-mix-3',
        title: 'Updating frontmatter',
        status: 'in_progress',
        kind: 'edit',
        detail: 'wiki/InventoryPage — setting quantity: 5',
        completedAtMs: null, startedAtMs: nowMs - 1200,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-mixed-tc"
        .sender=${'assistant'}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Mixed tool calls flow side-by-side inside the single collapsible Tools section, each showing its name, status, and duration.',
      },
    },
  },
};

export const WithPlan: Story = {
  render: () => {
    const plan: PlanEntryState[] = [
      { content: 'Read the inventory page to understand the current structure', status: 'completed', priority: 'high' },
      { content: 'Search for the item matching "hammer"', status: 'completed', priority: 'high' },
      { content: 'Update the quantity field in frontmatter', status: 'in_progress', priority: 'high' },
      { content: 'Confirm the update was saved correctly', status: 'pending', priority: 'medium' },
      { content: 'Reply to the user with a summary', status: 'pending', priority: 'low' },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-plan"
        .sender=${'assistant'}
        content=""
        .plan=${plan}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'The plan block lists agent tasks with per-entry status glyphs: ☑ completed, 🔄 in_progress, ☐ pending.',
      },
    },
  },
};

export const LiveToolCallWithPlan: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-combo-1',
        title: 'Read InventoryPage',
        status: 'completed',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        completedAtMs: null, startedAtMs: Date.now() - 6000,
      },
      {
        toolCallId: 'tc-combo-2',
        title: 'Updating frontmatter',
        status: 'in_progress',
        kind: 'edit',
        detail: 'wiki/InventoryPage — quantity: 5',
        completedAtMs: null, startedAtMs: Date.now() - 900,
      },
    ];
    const plan: PlanEntryState[] = [
      { content: 'Read the inventory page', status: 'completed', priority: 'high' },
      { content: 'Update quantity field', status: 'in_progress', priority: 'high' },
      { content: 'Confirm and reply', status: 'pending', priority: 'medium' },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-combo"
        .sender=${'assistant'}
        content=""
        .toolCalls=${toolCalls}
        .plan=${plan}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Live tool call progress and a plan block together — the typical view during an active agent turn.',
      },
    },
  },
};

export const LongRunningToolCall: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-long-1',
        title: 'A2A Agent Call: Cluster Health Investigation',
        status: 'in_progress',
        kind: 'other',
        detail: 'Queued: position 2 of 3 (current task: cluster investigation, ~8 min remaining)',
        completedAtMs: null, startedAtMs: Date.now() - 135_000, // 2m15s elapsed
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-long-tc"
        .sender=${'assistant'}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A long-running tool call (elapsed > 30s) renders as a live chip with a pulsing status icon and elapsed time inside the Tools section; tap it to open its per-call detail modal.',
      },
    },
  },
};

export const LongRunningToolCallCompleted: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-long-done-1',
        title: 'A2A Agent Call: Cluster Health Investigation',
        status: 'completed',
        kind: 'other',
        detail: 'All nodes ready. No issues found. SEVERITY: info',
        completedAtMs: Date.now(), startedAtMs: Date.now() - 185_000, // ~3m5s duration
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-long-done"
        .sender=${'assistant'}
        .renderedHtml=${'<p>The cluster is healthy. All 6 nodes are ready, 135 pods running, no critical issues detected.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When a long-running tool call completes, its compact chip shows the total duration (e.g. 3m5s) and opens its per-call detail modal on click.',
      },
    },
  },
};

export const LongRunningToolCallFailed: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-long-fail-1',
        title: 'A2A Agent Call: Host Remediation',
        status: 'failed',
        kind: 'other',
        detail: 'Error: SSH connection to gpu-box-2 timed out after 30s',
        completedAtMs: Date.now(), startedAtMs: Date.now() - 95_000, // ~1m35s duration
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-long-fail"
        .sender=${'assistant'}
        .renderedHtml=${'<p>I was unable to remediate gpu-box-2 — the SSH connection timed out. The node may be powered off or network-isolated.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A failed long-running tool call shows a red-tinted compact chip with duration and opens the per-call error modal on click.',
      },
    },
  },
};

export const ExpandableToolCalls: Story = {
  render: () => {
    const nowMs = Date.now();
    const longGroceryResult = JSON.stringify({
      identifier: 'grocery_list',
      title: 'Grocery List',
      frontmatter: {
        category: 'household',
        owner: 'family',
        updated: '2026-12-17',
      },
      sections: [
        { name: 'Produce', items: ['Apples (Honeycrisp, 6)', 'Spinach (organic bag)', 'Avocados (3)', 'Lemons (4)', 'Carrots (2 lb)'] },
        { name: 'Dairy & Cold', items: ['Whole milk (1 gal)', 'Plain Greek yogurt', 'Sharp cheddar block', 'Unsalted butter', 'Eggs (18 ct)'] },
        { name: 'Pantry', items: ['Rolled oats', 'Extra virgin olive oil', 'San Marzano tomatoes (2 cans)', 'Black beans (2 cans)', 'Pasta (rigatoni)'] },
        { name: 'Household', items: ['AA alkaline batteries (8-pack)', 'Dishwasher pods', 'Paper towels'] },
      ],
      totalItems: 18,
    });
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-exp-1',
        title: 'ReadPage',
        status: 'completed',
        kind: 'read',
        detail: 'Read grocery_list with frontmatter and 4 checklist sections',
        arguments: JSON.stringify({
          identifier: 'grocery_list',
          includeFrontmatter: true,
          includeBacklinks: false,
          maxDepth: 2,
        }),
        result: longGroceryResult,
        startedAtMs: nowMs - 400,
        completedAtMs: nowMs,
      },
      {
        toolCallId: 'tc-exp-2',
        title: 'EditFrontmatter',
        status: 'failed',
        kind: 'edit',
        detail: 'Attempted to patch wiki.system metadata on help_chat',
        arguments: '{"identifier":"help_chat","patch":{"wiki":{"system":false}}}',
        errorMessage: 'permission denied: system pages are read-only and cannot be modified via tool calls',
        startedAtMs: nowMs - 200,
        completedAtMs: nowMs,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-expandable-tools"
        .sender=${'assistant'}
        .renderedHtml=${'<p>I read the grocery list and attempted to update a system page. Click either tool chip above to open its per-call modal with scrollable, pretty-printed JSON arguments, result, detail, or error.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Expand the Tools section and click (or press Enter/Space on) any tool chip to open its dedicated per-call modal dialog showing tool metadata, timing, pretty-printed JSON arguments, result output, detail, and distinct error styling. Close via close button, backdrop click, or Escape.',
      },
    },
  },
};

export const WithCollapsibleReasoning: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-reasoning"
      .sender=${'assistant'}
      .reasoning=${'Comparing checklist items against recent receipts to avoid duplicates.'}
      .renderedHtml=${'<p>I added 3 missing items to your shopping list.</p>'}
    ></chat-message-bubble>
  `,
  parameters: {
    docs: {
      description: {
        story: 'Assistant messages bind native AG-UI REASONING_* text into a collapsible Reasoning channel above the main response.',
      },
    },
  },
};

export const WithMemoriesInjected: Story = {
  render: () => {
    const injectedMemories: InjectedMemoriesState = {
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
          chunkText: 'AA and AAA alkaline batteries are kept in the kitchen junk drawer next to the flashlight. Rechargeable Eneloop cells and the charger live in the top bin.',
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
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-sem-model-1',
        title: 'mcp',
        status: 'completed',
        kind: 'other',
        detail: 'wiki_api_v1_SearchService_SemanticSearch',
        startedAtMs: Date.now() - 800,
        completedAtMs: Date.now() - 400,
      },
      {
        toolCallId: 'tc-read-story',
        title: 'ReadPage',
        status: 'completed',
        kind: 'read',
        detail: 'household_batteries',
        startedAtMs: Date.now() - 350,
        completedAtMs: Date.now() - 100,
      },
    ];
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-single"
          .sender=${'assistant'}
          .reasoning=${'The injected wiki memories returned two storage locations.'}
          .renderedHtml=${'<p>AA and AAA batteries are in the <strong>kitchen junk drawer</strong>, and spare 9V / CR2032 batteries are in <strong>bin B3 on the west garage shelf</strong>.</p>'}
          .injectedMemories=${injectedMemories}
          .toolCalls=${toolCalls}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Collapsed-by-default per-turn harness-injected Memories disclosure alongside the Reasoning channel and ordinary model tool calls (including model-initiated SemanticSearch). Expand the disclosure to inspect the pre-inference search query and verbatim injected memory chunks.',
      },
    },
  },
};

export const WithEmptyPreInferenceSearch: Story = {
  render: () => {
    const injectedMemories: InjectedMemoriesState = {
      query: 'obscure topic with no wiki notes yet',
      indexReady: true,
      isError: false,
      error: '',
      chunks: [],
    };
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-empty"
          .sender=${'assistant'}
          .renderedHtml=${'<p>I did not find any existing notes on that topic yet, so here is a fresh answer.</p>'}
          .injectedMemories=${injectedMemories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When the pre-inference search runs and returns 0 results, nothing is injected into the prompt and the disclosure shows "Memories (0 results)" so users can distinguish a zero-hit search from a turn with no injection.',
      },
    },
  },
};

export const WithIndexBackfilling: Story = {
  render: () => {
    const injectedMemories: InjectedMemoriesState = {
      query: 'holiday trash delay schedule',
      indexReady: false,
      isError: false,
      error: '',
      chunks: [],
    };
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-backfill"
          .sender=${'assistant'}
          .renderedHtml=${'<p>I did not find a separate holiday delay note yet while the semantic index is still backfilling.</p>'}
          .injectedMemories=${injectedMemories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Disclosure showing the index backfilling warning badge when the pre-inference search reports indexReady=false.',
      },
    },
  },
};

export const MultiToolTurn: Story = {
  render: () => {
    const nowMs = Date.now();
    const injectedMemories: InjectedMemoriesState = {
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
          chunkText: 'AA and AAA alkaline batteries are kept in the kitchen junk drawer next to the flashlight.',
          headingPath: ['Storage', 'Batteries'],
          headingSlug: 'batteries',
          chunkOrdinal: 0,
          chunkCount: 2,
        },
      ],
    };
    const toolCalls: ToolCallState[] = [
      { toolCallId: 'tc-1', title: 'ReadPage', status: 'completed', kind: 'read', detail: 'household_batteries', arguments: '{"identifier":"household_batteries"}', result: '{"ok":true}', startedAtMs: nowMs - 5000, completedAtMs: nowMs - 4860 },
      { toolCallId: 'tc-2', title: 'SemanticSearch', status: 'completed', kind: 'search', detail: 'bin B3 batteries', arguments: '{"query":"bin B3 batteries"}', result: '{"hits":2}', startedAtMs: nowMs - 4800, completedAtMs: nowMs - 4480 },
      { toolCallId: 'tc-3', title: 'GetFrontmatter', status: 'completed', kind: 'read', detail: 'garage_organizer', arguments: '{"identifier":"garage_organizer"}', result: '{"bin_b3_count":6}', startedAtMs: nowMs - 4400, completedAtMs: nowMs - 4315 },
      { toolCallId: 'tc-4', title: 'ListInventory', status: 'completed', kind: 'read', detail: 'garage_west_shelf', arguments: '{"container":"garage_west_shelf"}', result: '{"items":2}', startedAtMs: nowMs - 4200, completedAtMs: nowMs - 3990 },
      { toolCallId: 'tc-5', title: 'EditFrontmatter', status: 'failed', kind: 'edit', detail: 'garage_organizer', arguments: '{"identifier":"garage_organizer"}', errorMessage: 'permission denied', startedAtMs: nowMs - 3900, completedAtMs: nowMs - 3720 },
      { toolCallId: 'tc-6', title: 'VerifyStock', status: 'in_progress', kind: 'execute', detail: 'checking pantry log', startedAtMs: nowMs - 2500, completedAtMs: null },
    ];
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-multi-tool-turn"
          .sender=${'assistant'}
          sender-name="Assistant"
          agent-display-name="Local Agent"
          .injectedMemories=${injectedMemories}
          .reasoning=${'Checking injected memories and verifying inventory counts before replying.'}
          .toolCalls=${toolCalls}
          .renderedHtml=${'<p>AA and AAA batteries are in the <strong>kitchen junk drawer</strong>, and spare 9V / CR2032 cells are in <strong>bin B3 on the west garage shelf</strong>.</p>'}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Full multi-tool turn at mobile drawer width (350px): renders Memories → Reasoning → Tools (6) → Response text, all three sections collapsed by default. Expand Tools to see the compact wrapping chip layout and tap any chip to open its per-call detail modal.',
      },
    },
  },
};

export const WithPreInferenceSearchError: Story = {
  render: () => {
    const injectedMemories: InjectedMemoriesState = {
      query: 'router admin password',
      isError: true,
      error: 'failed_precondition: semantic search is not enabled; use SearchContent for keyword search',
      chunks: [],
    };
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-error"
          .sender=${'assistant'}
          .renderedHtml=${'<p>Here is my reply without injected wiki memories.</p>'}
          .injectedMemories=${injectedMemories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When the pre-inference search fails or times out, the turn still proceeds without injecting a memory block and the disclosure surfaces the error state.',
      },
    },
  },
};
