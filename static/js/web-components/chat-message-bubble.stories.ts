import type { Meta, StoryObj } from '@storybook/web-components-vite';
import { html } from 'lit';
import { action } from 'storybook/actions';
import { Sender } from '../gen/api/v1/chat_pb.js';
import './chat-message-bubble.js';
import type { ReactionGroup } from './chat-message-bubble.js';
import type { ToolCallState, PlanEntryState, MemorySearchCallState } from './page-chat-panel.js';

const meta: Meta = {
  title: 'Chat/MessageBubble',
  component: 'chat-message-bubble',
  parameters: {
    layout: 'padded',
    backgrounds: { default: 'dark' },
    docs: {
      description: {
        component: 'A single chat message bubble supporting user/assistant styling, reactions, threading, edit state, live tool-use progress, and plan display.',
      },
    },
  },
};

export default meta;
type Story = StoryObj;

const assistantHtml = '<p>Of course! I can see this page has a <strong>checklist</strong> and some <em>frontmatter</em>. What would you like to change?</p>';
const editedHtml = "<p>I've updated the description. Let me know if you'd like further changes.</p>";
const reactionsHtml = '<p>Done! The page has been updated with the new inventory items.</p>';
const replyHtml = '<p>Regarding your earlier question about the frontmatter...</p>';
const longHtml = "<p>Here's a comprehensive analysis of your page structure:</p><ul><li>The frontmatter contains 12 fields including inventory tracking</li><li>There are 3 checklists with a total of 47 items</li><li>The blog section has 5 published articles</li><li>Several template macros are in use: LinkTo, Checklist, and Blog</li></ul><p>I'd recommend organizing the checklists by priority and archiving completed items to keep the page manageable.</p>";

export const UserMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-1"
      .sender=${Sender.USER}
      sender-name="Brendan"
      content="Hey Assistant, can you help me with this page?"
    ></chat-message-bubble>
  `,
};

export const AssistantMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-2"
      .sender=${Sender.ASSISTANT}
      .renderedHtml=${assistantHtml}
    ></chat-message-bubble>
  `,
};

export const EditedMessage: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-3"
      .sender=${Sender.ASSISTANT}
      .renderedHtml=${editedHtml}
      ?edited=${true}
    ></chat-message-bubble>
  `,
};

export const WithReactions: Story = {
  render: () => {
    const reactions: ReactionGroup[] = [
      { emoji: '👍', reactors: ['assistant'], count: 1 },
      { emoji: '🎉', reactors: ['assistant', 'user1'], count: 2 },
      { emoji: '❤️', reactors: ['assistant'], count: 1 },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-4"
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${reactionsHtml}
        .reactions=${reactions}
      ></chat-message-bubble>
    `;
  },
};

export const WithReplyLink: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-6"
      .sender=${Sender.ASSISTANT}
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
        .sender=${Sender.ASSISTANT}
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
        .sender=${Sender.ASSISTANT}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A tool call in the in_progress state renders as a live expanded row showing the title, detail path, and elapsed time. The elapsed timer ticks every second.',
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
        .sender=${Sender.ASSISTANT}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A pending tool call also renders in the live expanded view (not yet started but queued).',
      },
    },
  },
};

export const CompletedToolCall: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-done-1',
        title: 'Read InventoryPage',
        status: 'completed',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        completedAtMs: null, startedAtMs: Date.now() - 3000,
      },
      {
        toolCallId: 'tc-done-2',
        title: 'Search for matching items',
        status: 'completed',
        kind: 'search',
        detail: 'query: hammer',
        completedAtMs: null, startedAtMs: Date.now() - 1500,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-done-tc"
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${'<p>Done! Found 3 matching items in the inventory.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Completed tool calls collapse to compact single-line pills showing only the status icon and title.',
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
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${'<p>I encountered an error while trying to run the command.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A failed tool call renders as a compact pill with the ❌ icon.',
      },
    },
  },
};

export const MixedToolCalls: Story = {
  render: () => {
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-mix-1',
        title: 'Read InventoryPage',
        status: 'completed',
        kind: 'read',
        detail: '/wiki/InventoryPage',
        completedAtMs: null, startedAtMs: Date.now() - 8000,
      },
      {
        toolCallId: 'tc-mix-2',
        title: 'Search for hammer',
        status: 'completed',
        kind: 'search',
        detail: 'query: hammer',
        completedAtMs: null, startedAtMs: Date.now() - 6000,
      },
      {
        toolCallId: 'tc-mix-3',
        title: 'Updating frontmatter',
        status: 'in_progress',
        kind: 'edit',
        detail: 'wiki/InventoryPage — setting quantity: 5',
        completedAtMs: null, startedAtMs: Date.now() - 1200,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-mixed-tc"
        .sender=${Sender.ASSISTANT}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Mixed tool calls: completed ones collapse to pills, in-progress ones expand with detail and elapsed time.',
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
        .sender=${Sender.ASSISTANT}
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
        .sender=${Sender.ASSISTANT}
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
        .sender=${Sender.ASSISTANT}
        content=""
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A long-running tool call (elapsed > 30s) escalates to a prominent card with a pulsing status icon, accent border, and more visible elapsed time. The detail line shows queue position from the A2A server.',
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
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${'<p>The cluster is healthy. All 6 nodes are ready, 135 pods running, no critical issues detected.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When a long-running tool call completes, it shows an expanded result card with the title, duration, and detail — not a collapsed pill. This gives the user immediate visibility into what happened.',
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
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${'<p>I was unable to remediate gpu-box-2 — the SSH connection timed out. The node may be powered off or network-isolated.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'A failed long-running task shows the expanded result card with a red-tinted border, making the failure visible without requiring hover.',
      },
    },
  },
};

export const ExpandableToolCalls: Story = {
  render: () => {
    const now = Date.now();
    const toolCalls: ToolCallState[] = [
      {
        toolCallId: 'tc-exp-1',
        title: 'ReadPage',
        status: 'completed',
        kind: 'read',
        detail: 'grocery_list',
        arguments: '{"identifier":"grocery_list","includeFrontmatter":true}',
        result: '{"title":"Grocery List","items":12}',
        startedAtMs: now - 400,
        completedAtMs: now,
      },
      {
        toolCallId: 'tc-exp-2',
        title: 'EditFrontmatter',
        status: 'failed',
        kind: 'edit',
        detail: 'system_page',
        arguments: '{"identifier":"help_chat"}',
        errorMessage: 'system pages are read-only',
        startedAtMs: now - 200,
        completedAtMs: now,
      },
    ];
    return html`
      <chat-message-bubble
        message-id="msg-expandable-tools"
        .sender=${Sender.ASSISTANT}
        .renderedHtml=${'<p>I read the grocery list and attempted to update a system page. Click either tool pill below to inspect its JSON arguments, result, or error.</p>'}
        .toolCalls=${toolCalls}
      ></chat-message-bubble>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Completed and failed tool-call pills expand on click (or Enter/Space) to show pretty-printed JSON arguments, result output, and distinct error styling.',
      },
    },
  },
};

export const WithCollapsibleReasoning: Story = {
  render: () => html`
    <chat-message-bubble
      message-id="msg-reasoning"
      .sender=${Sender.ASSISTANT}
      .renderedHtml=${'<details><summary>Thinking...</summary><p>Comparing checklist items against recent receipts to avoid duplicates.</p></details><p>I added 3 missing items to your shopping list.</p>'}
    ></chat-message-bubble>
  `,
  parameters: {
    docs: {
      description: {
        story: 'Assistant messages with reasoning extract it into a dedicated collapsible Reasoning channel above the main response.',
      },
    },
  },
};

export const WithMemoriesInjected: Story = {
  render: () => {
    const memories: MemorySearchCallState[] = [
      {
        toolCallId: 'harness-memory-1',
        toolName: 'harness_semantic_search',
        query: 'where are spare batteries stored',
        indexReady: true,
        isError: false,
        error: '',
        results: [
          {
            rank: 1,
            identifier: 'household_batteries',
            title: 'Household Batteries',
            score: 0.874,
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
            score: 0.612,
            chunkText: 'Spare 9V batteries for smoke detectors and CR2032 coin cells are stored in bin B3 on the west wall shelf.',
            headingPath: ['Garage', 'West Shelf'],
            headingSlug: 'west-shelf',
            chunkOrdinal: 1,
            chunkCount: 3,
          },
        ],
      },
    ];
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
          .sender=${Sender.ASSISTANT}
          .renderedHtml=${'<details><summary>Thinking...</summary><p>The injected wiki memories returned two storage locations.</p></details><p>AA and AAA batteries are in the <strong>kitchen junk drawer</strong>, and spare 9V / CR2032 batteries are in <strong>bin B3 on the west garage shelf</strong>.</p>'}
          .memories=${memories}
          .toolCalls=${toolCalls}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Collapsed-by-default per-turn harness-injected Memories disclosure alongside the Reasoning channel and ordinary model tool calls (including model-initiated SemanticSearch). Expand the disclosure to inspect the query and verbatim injected chunks.',
      },
    },
  },
};

export const WithEmptyMemorySearch: Story = {
  render: () => {
    const memories: MemorySearchCallState[] = [
      {
        toolCallId: 'harness-memory-empty',
        toolName: 'harness_semantic_search',
        query: 'obscure topic with no wiki notes yet',
        indexReady: true,
        isError: false,
        error: '',
        results: [],
      },
    ];
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-empty"
          .sender=${Sender.ASSISTANT}
          .renderedHtml=${'<p>I did not find any existing notes on that topic yet, so here is a fresh answer.</p>'}
          .memories=${memories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When pre-inference SemanticSearch runs and returns 0 hits, nothing is injected into the prompt and the disclosure shows "Memories (0 results)" so users can distinguish a zero-hit search from a turn with no retrieval.',
      },
    },
  },
};

export const WithMultipleMemorySearchesAndBackfill: Story = {
  render: () => {
    const memories: MemorySearchCallState[] = [
      {
        toolCallId: 'harness-memory-m1',
        toolName: 'harness_semantic_search',
        query: 'curbside trash pickup schedule',
        indexReady: true,
        isError: false,
        error: '',
        results: [
          {
            rank: 1,
            identifier: 'trash_schedule',
            title: 'Trash Schedule',
            score: 14.918,
            chunkText: 'Trash and recycling bins go out Monday evening for Tuesday morning curbside pickup. Yard waste runs every other Wednesday.',
            headingPath: ['Weekly'],
            headingSlug: 'weekly',
            chunkOrdinal: 0,
            chunkCount: 1,
          },
        ],
      },
      {
        toolCallId: 'harness-memory-m2',
        toolName: 'harness_semantic_search',
        query: 'holiday trash delay schedule',
        indexReady: false,
        isError: false,
        error: '',
        results: [],
      },
    ];
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-multi"
          .sender=${Sender.ASSISTANT}
          .renderedHtml=${'<p>Bins go out Monday night for Tuesday morning pickup. I did not find a separate holiday delay note yet.</p>'}
          .memories=${memories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'Disclosure rendering multiple memory search records, including the index backfilling badge when indexReady is false.',
      },
    },
  },
};

export const WithMemorySearchError: Story = {
  render: () => {
    const memories: MemorySearchCallState[] = [
      {
        toolCallId: 'harness-memory-err',
        toolName: 'harness_semantic_search',
        query: 'router admin password',
        isError: true,
        error: 'failed_precondition: semantic search is not enabled; use SearchContent for keyword search',
        results: [],
      },
    ];
    return html`
      <div style="max-width: 350px;">
        <chat-message-bubble
          message-id="msg-memories-error"
          .sender=${Sender.ASSISTANT}
          .renderedHtml=${'<p>Here is my reply without injected wiki memories.</p>'}
          .memories=${memories}
        ></chat-message-bubble>
      </div>
    `;
  },
  parameters: {
    docs: {
      description: {
        story: 'When pre-inference SemanticSearch fails or times out, the turn still proceeds without injecting a memory block and the disclosure surfaces the error state.',
      },
    },
  },
};
