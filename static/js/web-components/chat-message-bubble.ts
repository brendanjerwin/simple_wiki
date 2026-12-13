import { LitElement, html, css, nothing } from 'lit';
import { property, state } from 'lit/decorators.js';
import { unsafeHTML } from 'lit/directives/unsafe-html.js';
import { colorCSS, typographyCSS } from './shared-styles.js';
import { Sender } from '../gen/api/v1/chat_pb.js';
import type { ToolCallState, PlanEntryState, BackgroundTaskState, MemorySearchCallState, MemorySearchResultState } from './page-chat-panel.js';
export interface ReactionGroup {
 emoji: string;
 reactors: string[];
 count: number;
}

export interface ScrollToMessageEventDetail {
 messageId: string;
}

declare global {
 interface HTMLElementTagNameMap {
  'chat-message-bubble': ChatMessageBubble;
 }
}

export class ChatMessageBubble extends LitElement {
 static override readonly styles = [
  colorCSS,
  typographyCSS,
  css`
      :host {
        display: block;
        margin-bottom: 8px;
      }

      .bubble {
        padding: 8px 12px;
        border-radius: 8px;
        max-width: 90%;
        word-wrap: break-word;
        overflow-wrap: break-word;
      }

      .bubble.user {
        background: var(--color-chat-user-bg);
        margin-left: auto;
        border-bottom-right-radius: 2px;
        color: var(--color-chat-user-text);
      }

      .bubble.assistant {
        background: var(--color-surface-elevated);
        border: 1px solid var(--color-border-default);
        margin-right: auto;
        border-bottom-left-radius: 2px;
      }

      .sender-name {
        font-size: 0.75rem;
        color: var(--color-text-muted);
        margin-bottom: 2px;
      }

      .agent-label {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        margin-top: 2px;
      }

      /* Synthetic system event rows (e.g. "Brendan switched the agent to X") */
      .bubble.system-event {
        background: transparent;
        border: none;
        max-width: 100%;
        text-align: center;
        padding: 2px 12px;
      }

      .bubble.system-event .content {
        font-size: 0.75rem;
        font-style: italic;
        color: var(--color-text-muted);
      }

      .content {
        font-size: 0.875rem;
        line-height: 1.4;
        color: var(--color-text-primary);
      }

      .content p:first-child {
        margin-top: 0;
      }

      .content p:last-child {
        margin-bottom: 0;
      }

      .edited-indicator {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        font-style: italic;
        margin-top: 2px;
      }

      .reply-link {
        font-size: 0.75rem;
        color: var(--color-text-muted);
        cursor: pointer;
        margin-bottom: 4px;
        display: flex;
        align-items: center;
        gap: 4px;
      }

      .reply-link:hover {
        color: var(--color-text-primary);
        text-decoration: underline;
      }

      .reactions {
        display: flex;
        flex-wrap: wrap;
        gap: 4px;
        margin-top: 4px;
      }

      .reaction-chip {
        display: inline-flex;
        align-items: center;
        gap: 2px;
        padding: 2px 6px;
        border-radius: 10px;
        background: rgba(255, 255, 255, 0.1);
        border: 1px solid var(--color-border-subtle);
        font-size: 0.8rem;
        cursor: default;
      }

      .reaction-count {
        font-size: 0.7rem;
        color: var(--color-text-muted);
      }

      .tool-calls {
        margin-top: 6px;
        display: flex;
        flex-wrap: wrap;
        align-items: flex-start;
        gap: 4px;
      }

      /* Finished tool call: collapsed to the kind glyph (primary) with the
         status as small subtext (full label on hover via the title attribute). */
      .tool-call-pill {
        display: inline-flex;
        align-items: flex-end;
        gap: 1px;
        padding: 2px 5px;
        border-radius: 10px;
        background: rgba(255, 255, 255, 0.08);
        border: 1px solid var(--color-border-subtle);
        color: var(--color-text-muted);
        cursor: default;
      }

      .tool-call-pill.expandable {
        cursor: pointer;
      }

      .tool-call-pill.expandable:hover {
        background: rgba(255, 255, 255, 0.14);
        border-color: var(--color-border-default);
      }

      .tool-call-pill.failed {
        border-color: rgba(255, 100, 100, 0.4);
      }

      .tool-call-inspector {
        flex: 1 1 100%;
        display: flex;
        flex-direction: column;
        gap: 6px;
        padding: 8px 10px;
        border-radius: 6px;
        background: rgba(255, 255, 255, 0.06);
        border: 1px solid var(--color-border-default);
        font-size: 0.75rem;
      }

      .tool-call-inspector.failed {
        border-color: rgba(220, 53, 69, 0.45);
        border-left: 3px solid var(--color-error, #dc3545);
        background: rgba(220, 53, 69, 0.08);
      }

      .tool-call-inspector-header {
        display: flex;
        align-items: center;
        gap: 6px;
      }

      .tool-call-inspector-title {
        flex: 1;
        font-weight: 600;
        color: var(--color-text-primary);
      }

      .tool-call-collapse-btn {
        background: none;
        border: none;
        color: var(--color-text-muted);
        cursor: pointer;
        font-size: 0.75rem;
        padding: 0 4px;
      }

      .tool-call-collapse-btn:hover {
        color: var(--color-text-primary);
      }

      .tool-call-section {
        display: flex;
        flex-direction: column;
        gap: 2px;
      }

      .tool-call-section-label {
        font-size: 0.65rem;
        font-weight: 600;
        text-transform: uppercase;
        letter-spacing: 0.04em;
        color: var(--color-text-muted);
      }

      .tool-call-section-label.error {
        color: var(--color-error, #ff6b6b);
      }

      .tool-call-code {
        margin: 0;
        padding: 6px 8px;
        border-radius: 4px;
        background: rgba(0, 0, 0, 0.25);
        color: var(--color-text-primary);
        font-family: monospace;
        font-size: 0.7rem;
        line-height: 1.4;
        max-height: 12em;
        overflow: auto;
        white-space: pre-wrap;
        word-break: break-word;
      }

      .tool-call-code.error {
        color: var(--color-error, #ff8585);
        background: rgba(220, 53, 69, 0.12);
      }

      /* Dedicated collapsible reasoning channel */
      .reasoning-channel {
        margin-bottom: 6px;
        border-left: 2px solid var(--color-border-default);
        padding-left: 8px;
        font-size: 0.78rem;
        color: var(--color-text-muted);
      }

      .reasoning-summary {
        cursor: pointer;
        font-size: 0.72rem;
        font-weight: 500;
        color: var(--color-text-muted);
        user-select: none;
      }

      .reasoning-summary:hover {
        color: var(--color-text-primary);
      }

      .reasoning-body {
        margin-top: 4px;
        font-size: 0.76rem;
        line-height: 1.4;
        opacity: 0.9;
      }

      .reasoning-body p:first-child {
        margin-top: 0;
      }

      .reasoning-body p:last-child {
        margin-bottom: 0;
      }

      /* Collapsible per-turn SemanticSearch memories disclosure */
      .memories-disclosure {
        margin-bottom: 6px;
        border-left: 2px solid var(--color-border-default);
        padding-left: 8px;
        font-size: 0.78rem;
        color: var(--color-text-muted);
      }

      .memories-summary {
        cursor: pointer;
        font-size: 0.72rem;
        font-weight: 500;
        color: var(--color-text-muted);
        user-select: none;
        line-height: 1.4;
      }

      .memories-summary:hover {
        color: var(--color-text-primary);
      }

      .memories-label {
        color: var(--color-text-primary);
        font-weight: 500;
      }

      .memories-preview {
        color: var(--color-text-muted);
        font-weight: 400;
      }

      .memories-body {
        margin-top: 6px;
        padding-right: 4px;
        padding-bottom: 4px;
        max-height: 360px;
        overflow-y: auto;
        display: flex;
        flex-direction: column;
        gap: 10px;
      }

      .memories-disclosure[open] {
        margin-bottom: 10px;
      }

      .memory-call {
        display: flex;
        flex-direction: column;
        gap: 6px;
      }

      .memory-call-header {
        display: flex;
        align-items: center;
        gap: 6px;
        flex-wrap: wrap;
        font-size: 0.72rem;
        color: var(--color-text-muted);
      }

      .memory-query {
        font-family: monospace;
        font-size: 0.7rem;
        color: var(--color-text-link);
        background: var(--color-surface-sunken);
        border: 1px solid var(--color-border-subtle);
        border-radius: 4px;
        padding: 1px 5px;
        word-break: break-word;
      }

      .memory-badge {
        font-family: monospace;
        font-size: 0.65rem;
        color: var(--color-text-muted);
        background: var(--color-surface-sunken);
        border: 1px solid var(--color-border-subtle);
        border-radius: 8px;
        padding: 1px 6px;
      }

      .memory-badge.warn {
        color: var(--color-warning);
        border-color: var(--color-warning);
        background: var(--color-warning-bg);
      }

      .memory-error {
        color: var(--color-error-text);
        background: var(--color-error-bg);
        border: 1px solid var(--color-error);
        border-radius: 4px;
        padding: 5px 8px;
        font-family: monospace;
        font-size: 0.7rem;
        white-space: pre-wrap;
        word-break: break-word;
      }

      .memory-empty {
        color: var(--color-text-muted);
        font-style: italic;
        font-size: 0.74rem;
      }

      .memory-hit {
        background: rgba(0, 0, 0, 0.18);
        border: 1px solid var(--color-border-subtle);
        border-radius: 6px;
        padding: 6px 8px;
        display: flex;
        flex-direction: column;
        gap: 5px;
      }

      .memory-hit-meta {
        display: flex;
        align-items: center;
        gap: 5px;
        flex-wrap: wrap;
        font-size: 0.72rem;
      }

      .memory-rank {
        font-family: monospace;
        font-weight: 600;
        color: var(--color-text-link);
      }

      .memory-title {
        font-weight: 600;
        color: var(--color-text-primary);
        text-decoration: none;
      }

      a.memory-title:hover {
        color: var(--color-text-link);
        text-decoration: underline;
      }

      .memory-id {
        font-family: monospace;
        font-size: 0.65rem;
        color: var(--color-text-muted);
        background: var(--color-surface-sunken);
        border: 1px solid var(--color-border-subtle);
        border-radius: 3px;
        padding: 0 4px;
      }

      .memory-path {
        font-size: 0.68rem;
        color: var(--color-text-muted);
      }

      .memory-chunk-pos {
        font-family: monospace;
        font-size: 0.65rem;
        color: var(--color-text-muted);
      }

      .memory-score {
        margin-left: auto;
        font-family: monospace;
        font-size: 0.68rem;
        color: var(--color-success);
      }

      .memory-chunk {
        margin: 0;
        font-size: 0.74rem;
        line-height: 1.45;
        color: var(--color-text-primary);
        white-space: pre-wrap;
        word-break: break-word;
        background: var(--color-surface-sunken);
        border-radius: 4px;
        padding: 6px 8px;
      }

      .tool-call-pill .kind-glyph {
        font-size: 0.9rem;
      }

      .tool-call-pill .status-icon {
        font-size: 0.6rem;
      }

      /* Live expanded tool call row — takes its own full-width line */
      .tool-call-live {
        flex: 1 1 100%;
        display: flex;
        flex-direction: column;
        gap: 2px;
        padding: 4px 8px;
        border-radius: 6px;
        background: rgba(255, 255, 255, 0.06);
        border: 1px solid var(--color-border-subtle);
        font-size: 0.75rem;
        color: var(--color-text-muted);
      }

      .tool-call-live-header {
        display: flex;
        align-items: center;
        gap: 6px;
      }

      .tool-call-live-header .status-icon {
        font-size: 0.8rem;
      }

      .tool-call-live-title {
        flex: 1;
        font-weight: 500;
        color: var(--color-text-primary);
      }

      .tool-call-elapsed {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        font-variant-numeric: tabular-nums;
      }

      .tool-call-detail {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        max-height: 4.2em;
        overflow: auto;
        white-space: pre-wrap;
        word-break: break-all;
        font-family: monospace;
        line-height: 1.4;
      }

      /* Long-running tool call — escalated card when elapsed > 30s */
      .tool-call-live.long-running {
        padding: 8px 12px;
        background: rgba(255, 255, 255, 0.09);
        border-color: var(--color-border-default);
        border-left: 3px solid var(--color-accent, #5b9bd5);
      }

      .tool-call-live.long-running .status-icon {
        animation: tool-call-pulse 2s ease-in-out infinite;
      }

      @keyframes tool-call-pulse {
        0%, 100% { opacity: 1; }
        50% { opacity: 0.4; }
      }

      .tool-call-live.long-running .tool-call-elapsed {
        font-size: 0.75rem;
        font-weight: 500;
        color: var(--color-text-primary);
      }

      .tool-call-live.long-running .tool-call-detail {
        max-height: 6em;
        font-size: 0.72rem;
      }

      /* Expanded completion card for long-running tasks that just finished */
      .tool-call-result {
        flex: 1 1 100%;
        display: flex;
        flex-direction: column;
        gap: 4px;
        padding: 8px 12px;
        border-radius: 6px;
        background: rgba(255, 255, 255, 0.06);
        border: 1px solid var(--color-border-subtle);
        font-size: 0.75rem;
      }

      .tool-call-result.failed {
        border-color: rgba(255, 100, 100, 0.3);
      }

      .tool-call-result-header {
        display: flex;
        align-items: center;
        gap: 6px;
      }

      .tool-call-result-title {
        flex: 1;
        font-weight: 500;
        color: var(--color-text-primary);
      }

      .tool-call-result-elapsed {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        font-variant-numeric: tabular-nums;
      }

      .tool-call-result-detail {
        font-size: 0.72rem;
        color: var(--color-text-muted);
        white-space: pre-wrap;
        word-break: break-all;
        font-family: monospace;
        line-height: 1.4;
        max-height: 8em;
        overflow: auto;
      }

      /* Plan block */
      .plan-block {
        margin-top: 6px;
        padding: 6px 10px;
        border-radius: 6px;
        background: rgba(255, 255, 255, 0.04);
        border: 1px solid var(--color-border-subtle);
        font-size: 0.75rem;
      }

      .plan-header {
        font-size: 0.7rem;
        font-weight: 600;
        color: var(--color-text-muted);
        text-transform: uppercase;
        letter-spacing: 0.05em;
        margin-bottom: 4px;
      }

      .plan-entry {
        display: flex;
        align-items: flex-start;
        gap: 6px;
        padding: 2px 0;
        color: var(--color-text-muted);
        line-height: 1.4;
      }

      .plan-entry.in-progress {
        color: var(--color-text-primary);
        font-weight: 500;
      }

      .plan-entry.completed {
        opacity: 0.6;
      }

      .plan-entry-icon {
        flex-shrink: 0;
        margin-top: 1px;
      }
    `,
 ];

 @property({ type: String, attribute: 'message-id' })
 declare messageId: string;

 @property({ type: Number })
 declare sender: Sender;

 @property({ type: String, attribute: 'sender-name' })
 declare senderName: string;

 /**
  * Display name of the agent that produced this message. Rendered as a small
  * muted label next to the sender name; empty on legacy messages.
  */
 @property({ type: String, attribute: 'agent-display-name' })
 declare agentDisplayName: string;

 /** True for synthetic system event rows (e.g. agent switch notices). */
 @property({ type: Boolean })
 declare systemEvent: boolean;

 @property({ type: String, attribute: 'rendered-html' })
 declare renderedHtml: string;

 @property({ type: String })
 declare content: string;

 @property({ type: String })
 declare reasoning: string;

 @property({ type: Boolean })
 declare edited: boolean;

 @property({ type: String, attribute: 'reply-to-id' })
 declare replyToId: string;

 @property({ attribute: false })
 declare reactions: ReactionGroup[];

 @property({ attribute: false })
 declare toolCalls: ToolCallState[];

 @property({ attribute: false })
 declare backgroundTask: BackgroundTaskState | null;
 @property({ attribute: false })
 declare plan: PlanEntryState[];

 @property({ attribute: false })
 declare memories: MemorySearchCallState[];
 @state()
 private declare _nowMs: number;

 @state()
 private declare _expandedToolCallIds: Set<string>;

 private _elapsedTimerId: ReturnType<typeof setInterval> | null = null;
 private readonly _longRunningThresholdMs = 30_000; // 30 seconds

 constructor() {
  super();
  this.messageId = '';
  this.sender = Sender.SENDER_UNSPECIFIED;
  this.senderName = '';
  this.agentDisplayName = '';
  this.systemEvent = false;
  this.renderedHtml = '';
  this.content = '';
  this.reasoning = '';
  this.edited = false;
  this.replyToId = '';
  this.reactions = [];
  this.toolCalls = [];
  this.plan = [];
  this.memories = [];
  this._nowMs = Date.now();
  this._expandedToolCallIds = new Set();
  this.backgroundTask = null;
 }
 private _hasLiveToolCall(): boolean {
  if (this.toolCalls.some((tc) => tc.status === 'pending' || tc.status === 'in_progress')) return true;
  if (this.backgroundTask) {
   const s = this.backgroundTask.status;
   if (s === 'promoted' || s === 'working') return true;
  }
  return false;
 }

 override connectedCallback() {
  super.connectedCallback();
  // Restart the timer if we are re-attached to the DOM with live tool calls
  // already set (a reconnect may not trigger updated()). _startElapsedTimer is
  // a no-op when there are no live tool calls or the timer is already running.
  this._startElapsedTimer();
 }

 override disconnectedCallback() {
  super.disconnectedCallback();
  this._stopElapsedTimer();
 }

 private _startElapsedTimer() {
  if (this._elapsedTimerId !== null) return;
  if (!this._hasLiveToolCall()) return;
  this._elapsedTimerId = setInterval(() => {
   this._nowMs = Date.now();
  }, 1000);
 }

 private _stopElapsedTimer() {
  if (this._elapsedTimerId !== null) {
   clearInterval(this._elapsedTimerId);
   this._elapsedTimerId = null;
  }
 }

 override updated() {
  // Start or stop the timer based on whether there are live tool calls
  if (this._hasLiveToolCall()) {
   this._startElapsedTimer();
  } else {
   this._stopElapsedTimer();
  }
 }

 override render() {
  const isUser = this.sender === Sender.USER;
  let bubbleClass: string;
  if (this.systemEvent) {
    bubbleClass = 'system-event';
  } else {
    bubbleClass = isUser ? 'user' : 'assistant';
  }

  const { reasoningHtml, bodyHtml, extracted } = this._splitReasoningFromRenderedHtml();
  const visibleContent = this.content.replaceAll('\u200B', '').trim();
  const hasReasoning = Boolean(reasoningHtml || this.reasoning);
  const showBodyContent = Boolean(bodyHtml) || (!extracted && visibleContent !== '');
  const isStreamingReasoningOnly = hasReasoning && !showBodyContent;

  return html`
      ${this.replyToId
    ? html`<div
            class="reply-link"
            role="link"
            tabindex="0"
            @click=${this._handleReplyClick}
            @keydown=${this._handleReplyKeydown}
          >
            ↩ Replying to a message
          </div>`
    : nothing}
      <div class="bubble ${bubbleClass}" data-message-id=${this.messageId}>
        ${this.senderName
    ? html`<div class="sender-name">${this.senderName}</div>`
    : nothing}
        ${this._renderReasoningChannel(reasoningHtml, isStreamingReasoningOnly)}
        ${this._renderMemoriesDisclosure()}
        ${showBodyContent
    ? html`<div class="content">
            ${bodyHtml
       ? unsafeHTML(bodyHtml)
       : html`${visibleContent}`}
          </div>`
    : nothing}
        ${this._renderAgentLabel()}
        ${this._renderToolCalls()}
        ${this._renderBackgroundTask()}
        ${this._renderPlan()}
        ${this.edited
    ? html`<div class="edited-indicator">(edited)</div>`
    : nothing}
      </div>
      ${this.reactions.length > 0
    ? html`<div class="reactions">
            ${this.reactions.map(
     (r) => html`
                <span class="reaction-chip">
                  <span>${r.emoji}</span>
                  ${r.count > 1
       ? html`<span class="reaction-count">${r.count}</span>`
       : nothing}
                </span>
              `,
    )}
          </div>`
    : nothing}
    `;
 }

 private _renderAgentLabel() {
  // Legacy messages carry no agent fields; render nothing rather than a
  // misleading label.
  if (!this.agentDisplayName) return nothing;
  return html`<div class="agent-label">via ${this.agentDisplayName}</div>`;
 }

 private _toolCallStatusIcon(status: string): string {
  switch (status) {
   case 'pending': return '•';   // bullet — neutral dot
   case 'in_progress': return '⏳'; // hourglass
   case 'completed': return '✅';  // check mark
   case 'failed': return '❌';     // cross mark
   default: return '•';           // bullet
  }
 }

 private _kindGlyph(kind: string): string {
  switch (kind) {
   case 'read': return '📄';
   case 'edit': return '✏️';
   case 'delete': return '🗑️';
   case 'move': return '↔️';
   case 'search': return '🔍';
   case 'execute': return '⚡';
   case 'think': return '💭';
   case 'fetch': return '🌐';
   case 'switch_mode': return '🔀';
   // ACP "other" (e.g. MCP tool calls) and unknown kinds get a generic glyph
   // so the collapsed pill always has a primary icon.
   default: return '🔧';
  }
 }

 private _formatElapsedMs(elapsedMs: number): string {
  const elapsedSec = Math.floor(elapsedMs / 1000);
  if (elapsedSec < 60) {
   return `${elapsedSec}s`;
  }
  const elapsedMin = Math.floor(elapsedSec / 60);
  const remainingSec = elapsedSec % 60;
  return `${elapsedMin}m${remainingSec}s`;
 }

 private _renderToolCalls() {
  if (this.toolCalls.length === 0) return nothing;

  // Suppress tool calls that have been promoted to background tasks or
  // surfaced in the dedicated Memories disclosure so showing both is avoided.
  const suppressedIds = new Set<string>();
  if (this.backgroundTask) {
   suppressedIds.add(this.backgroundTask.toolCallId);
  }
  if (this.memories) {
   for (const call of this.memories) {
    if (call.toolCallId) {
     suppressedIds.add(call.toolCallId);
    }
   }
  }
  const visible = this.toolCalls.filter((tc) => !suppressedIds.has(tc.toolCallId));
  if (visible.length === 0) return nothing;

  return html`
      <div class="tool-calls">
        ${visible.map((tc) => this._renderToolCall(tc))}
      </div>
    `;
 }

 private _isLongRunning(tc: ToolCallState): boolean {
  const elapsedMs = this._nowMs - tc.startedAtMs;
  return Number.isFinite(elapsedMs) && elapsedMs >= this._longRunningThresholdMs;
 }

  private _renderToolCall(tc: ToolCallState) {
   if (this._expandedToolCallIds.has(tc.toolCallId)) {
    return this._renderExpandedToolCallInspector(tc);
   }

   const isLive = tc.status === 'pending' || tc.status === 'in_progress';
   if (isLive) {
    return this._renderLiveToolCall(tc);
   }

   // Completed or failed: if the task was long-running, show an expanded
   // result card instead of immediately collapsing to a pill. The card
   // shows the title, elapsed duration, and detail so the user can see
   // what happened without hovering.
   // Use the recorded completion time to calculate duration, not the live
   // _nowMs — otherwise the duration of completed tool calls grows as long
   // as other live tool calls keep the elapsed timer ticking.
   const endTime = tc.completedAtMs ?? this._nowMs;
   const durationMs = tc.startedAtMs > 0 ? endTime - tc.startedAtMs : 0;
   if (Number.isFinite(durationMs) && durationMs >= this._longRunningThresholdMs) {
    return this._renderLongRunningCompletedToolCall(tc, durationMs);
   }

   return this._renderPillToolCall(tc);
  }

  private _hasInspectablePayload(tc: ToolCallState): boolean {
   return Boolean(tc.arguments || tc.result || tc.errorMessage || tc.detail);
  }

  private _toggleToolCallExpanded(toolCallId: string): void {
   const next = new Set(this._expandedToolCallIds);
   if (next.has(toolCallId)) {
    next.delete(toolCallId);
   } else {
    next.add(toolCallId);
   }
   this._expandedToolCallIds = next;
  }

  private _handleToolCallKeydown(e: KeyboardEvent, toolCallId: string): void {
   if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    this._toggleToolCallExpanded(toolCallId);
   }
  }

  private _formatStructuredPayload(raw: string): string {
   const trimmed = raw.trim();
   if (!trimmed) return '';
   if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
     return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
     return trimmed;
    }
   }
   return trimmed;
  }

  private _renderExpandedToolCallInspector(tc: ToolCallState) {
   const isFailed = tc.status === 'failed' || Boolean(tc.errorMessage);
   const inspectorClass = isFailed ? 'tool-call-inspector failed' : 'tool-call-inspector';
   const kindGlyph = this._kindGlyph(tc.kind);
   const formattedArgs = tc.arguments ? this._formatStructuredPayload(tc.arguments) : '';
   const formattedResult = tc.result ? this._formatStructuredPayload(tc.result) : '';
   const errorText = tc.errorMessage ? this._formatStructuredPayload(tc.errorMessage) : '';
   const showResult = Boolean(formattedResult) && formattedResult !== errorText;
   const showFallbackDetail = !formattedArgs && !formattedResult && !errorText && Boolean(tc.detail);

   return html`
      <div class="${inspectorClass}" data-tool-call-id=${tc.toolCallId}>
        <div class="tool-call-inspector-header">
          <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
          ${kindGlyph ? html`<span class="kind-glyph">${kindGlyph}</span>` : nothing}
          <span class="tool-call-inspector-title">${tc.title}</span>
          <button
            class="tool-call-collapse-btn"
            @click=${() => this._toggleToolCallExpanded(tc.toolCallId)}
            aria-label="Collapse tool call details"
            title="Collapse"
          >✕</button>
        </div>
        ${formattedArgs
     ? html`<div class="tool-call-section">
              <div class="tool-call-section-label">Arguments</div>
              <pre class="tool-call-code tool-call-arguments">${formattedArgs}</pre>
            </div>`
     : nothing}
        ${showResult
     ? html`<div class="tool-call-section">
              <div class="tool-call-section-label">Result</div>
              <pre class="tool-call-code tool-call-output">${formattedResult}</pre>
            </div>`
     : nothing}
        ${errorText
     ? html`<div class="tool-call-section">
              <div class="tool-call-section-label error">Error</div>
              <pre class="tool-call-code error tool-call-error">${errorText}</pre>
            </div>`
     : nothing}
        ${showFallbackDetail
     ? html`<div class="tool-call-section">
              <div class="tool-call-section-label">Detail</div>
              <pre class="tool-call-code">${tc.detail}</pre>
            </div>`
     : nothing}
      </div>
    `;
  }

  private _renderLiveToolCall(tc: ToolCallState) {
   // startedAtMs is absent for historical tool calls (not replayed with a
   // timestamp); only show elapsed when we have a sane, finite value so we
   // never render "NaNs".
   const elapsedMs = this._nowMs - tc.startedAtMs;
   const showElapsed = Number.isFinite(elapsedMs) && elapsedMs >= 0;
   const kindGlyph = this._kindGlyph(tc.kind);
   const longRunning = this._isLongRunning(tc);
   const liveClass = longRunning ? 'tool-call-live long-running' : 'tool-call-live';
   return html`
       <div class="${liveClass}">
         <div class="tool-call-live-header">
           <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
           ${kindGlyph ? html`<span class="kind-glyph">${kindGlyph}</span>` : nothing}
           <span class="tool-call-live-title">${tc.title}</span>
           ${showElapsed
    ? html`<span class="tool-call-elapsed">${this._formatElapsedMs(elapsedMs)}</span>`
    : nothing}
         </div>
         ${tc.detail
    ? html`<div class="tool-call-detail">${tc.detail}</div>`
    : nothing}
       </div>
     `;
  }

  private _renderLongRunningCompletedToolCall(tc: ToolCallState, durationMs: number) {
   const resultClass = tc.status === 'failed' ? 'tool-call-result failed' : 'tool-call-result';
   const kindGlyph = this._kindGlyph(tc.kind);
   return html`
       <div class="${resultClass}">
         <div class="tool-call-result-header">
           <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
           ${kindGlyph ? html`<span class="kind-glyph">${kindGlyph}</span>` : nothing}
           <span class="tool-call-result-title">${tc.title}</span>
           <span class="tool-call-result-elapsed">${this._formatElapsedMs(durationMs)}</span>
         </div>
         ${tc.detail
    ? html`<div class="tool-call-result-detail">${tc.detail}</div>`
    : nothing}
       </div>
     `;
  }

  private _renderPillToolCall(tc: ToolCallState) {
   // Short completed/failed: collapse to icons to save space — the tool kind glyph
   // as the primary mark with the status as small subtext. The full label (tool
   // name + args) is preserved in the title attribute so it shows on hover.
   // When inspectable payload is present, clicking expands the structured inspector.
   const label = tc.detail ? `${tc.title}: ${tc.detail}` : tc.title;
   const expandable = this._hasInspectablePayload(tc);
   const isFailed = tc.status === 'failed';
   let pillClass = 'tool-call-pill';
   if (expandable) pillClass += ' expandable';
   if (isFailed) pillClass += ' failed';

   if (!expandable) {
    return html`
      <span class="${pillClass}" title="${label}">
        <span class="kind-glyph">${this._kindGlyph(tc.kind)}</span>
        <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
      </span>
    `;
   }

   return html`
     <span
       class="${pillClass}"
       title="${label}"
       role="button"
       tabindex="0"
       aria-expanded="false"
       aria-label="Inspect tool call ${tc.title}"
       @click=${() => this._toggleToolCallExpanded(tc.toolCallId)}
       @keydown=${(e: KeyboardEvent) => this._handleToolCallKeydown(e, tc.toolCallId)}
     >
       <span class="kind-glyph">${this._kindGlyph(tc.kind)}</span>
       <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
     </span>
   `;
  }

  private _splitReasoningFromRenderedHtml(): { reasoningHtml: string; bodyHtml: string; extracted: boolean } {
   const sourceHtml = this.renderedHtml || (this.content.includes('<details') ? this.content : '');
   if (!sourceHtml || !sourceHtml.includes('<details')) {
    return { reasoningHtml: '', bodyHtml: this.renderedHtml, extracted: false };
   }
   try {
    const doc = new DOMParser().parseFromString(sourceHtml, 'text/html');
    const firstEl = doc.body.firstElementChild;
    if (!firstEl || firstEl.tagName.toLowerCase() !== 'details') {
     return { reasoningHtml: '', bodyHtml: this.renderedHtml, extracted: false };
    }
    const summary = firstEl.querySelector('summary');
    const summaryText = summary?.textContent?.trim().toLowerCase() ?? '';
    if (!summaryText.startsWith('thinking') && !summaryText.startsWith('reasoning')) {
     return { reasoningHtml: '', bodyHtml: this.renderedHtml, extracted: false };
    }
    summary?.remove();
    const reasoningHtml = firstEl.innerHTML.trim();
    firstEl.remove();
    return { reasoningHtml, bodyHtml: doc.body.innerHTML.trim(), extracted: true };
   } catch {
    return { reasoningHtml: '', bodyHtml: this.renderedHtml, extracted: false };
   }
  }

  private _renderReasoningChannel(extractedHtml: string, openByDefault = false) {
   if (!extractedHtml && !this.reasoning) return nothing;
   const label = openByDefault ? '💭 Thinking…' : '💭 Reasoning';
   return html`
      <details class="reasoning-channel" ?open=${openByDefault}>
        <summary class="reasoning-summary">${label}</summary>
        <div class="reasoning-body">
          ${extractedHtml ? unsafeHTML(extractedHtml) : html`${this.reasoning}`}
        </div>
      </details>
    `;
  }

  private _truncateMemoryPreview(text: string, maxChars: number): string {
   const clean = text.replaceAll(/\s+/g, ' ').trim();
   if (clean.length <= maxChars) return clean;
   let cut = clean.slice(0, maxChars);
   const lastSpace = cut.lastIndexOf(' ');
   if (lastSpace > Math.floor(maxChars * 0.6)) {
    cut = cut.slice(0, lastSpace);
   }
   return cut.replace(/[\s([{"',;:–—-]+$/, '') + '…';
  }

  private _memoriesSummaryLabel(calls: MemorySearchCallState[], totalHits: number, anyError: boolean): string {
   const resultsWord = totalHits === 1 ? 'result' : 'results';
   if (calls.length > 1) {
    return `🧠 Memories (${calls.length} searches · ${totalHits} ${resultsWord})`;
   }
   if (anyError && totalHits === 0) {
    return '🧠 Memories (error)';
   }
   return `🧠 Memories (${totalHits} ${resultsWord})`;
  }

  private _memoriesSummaryPreview(calls: MemorySearchCallState[], anyError: boolean): string {
   const previewParts: string[] = [];
   const firstCall = calls[0];
   if (firstCall?.query) {
    previewParts.push(`"${this._truncateMemoryPreview(firstCall.query, 40)}"`);
   }
   const firstHit = calls.flatMap((c) => c.results)[0];
   if (firstHit) {
    const hitTitle = firstHit.title || firstHit.identifier || 'result';
    const snippet = this._truncateMemoryPreview(firstHit.chunkText, 55);
    previewParts.push(`#${firstHit.rank} ${hitTitle}${snippet ? `: ${snippet}` : ''}`);
   } else if (anyError) {
    const errCall = calls.find((c) => c.error || c.isError);
    if (errCall?.error) {
     previewParts.push(this._truncateMemoryPreview(errCall.error, 60));
    }
   }
   return previewParts.length > 0 ? ` — ${previewParts.join(' · ')}` : '';
  }

  private _renderMemoryHit(hit: MemorySearchResultState) {
   const titleText = hit.title || hit.identifier || '(untitled)';
   let pageHref = '';
   if (hit.identifier) {
    pageHref = hit.headingSlug
     ? `/${encodeURIComponent(hit.identifier)}#${encodeURIComponent(hit.headingSlug)}`
     : `/${encodeURIComponent(hit.identifier)}`;
   }
   const scoreText = Number.isFinite(hit.score) ? `score ${hit.score.toFixed(3)}` : '';

   return html`
      <div class="memory-hit">
        <div class="memory-hit-meta">
          <span class="memory-rank">#${hit.rank}</span>
          ${pageHref
     ? html`<a class="memory-title" href=${pageHref}>${titleText}</a>`
     : html`<span class="memory-title">${titleText}</span>`}
          ${hit.identifier
     ? html`<code class="memory-id">${hit.identifier}</code>`
     : nothing}
          ${hit.headingPath.length > 0
     ? html`<span class="memory-path">${hit.headingPath.join(' › ')}</span>`
     : nothing}
          ${hit.chunkCount > 1
     ? html`<span class="memory-chunk-pos">${hit.chunkOrdinal + 1}/${hit.chunkCount}</span>`
     : nothing}
          ${scoreText
     ? html`<span class="memory-score">${scoreText}</span>`
     : nothing}
        </div>
        <div class="memory-chunk">${hit.chunkText}</div>
      </div>
    `;
  }

  private _renderMemoryCall(call: MemorySearchCallState) {
   const hits = call.results;
   const hasError = call.isError || Boolean(call.error);
   const countLabel = hasError && hits.length === 0
    ? 'error'
    : `${hits.length} ${hits.length === 1 ? 'result' : 'results'}`;

   return html`
      <div class="memory-call">
        <div class="memory-call-header">
          <span>Query:</span>
          <code class="memory-query">${call.query || '(empty query)'}</code>
          <span class="memory-badge">${countLabel}</span>
          ${call.indexReady === false
     ? html`<span class="memory-badge warn">index backfilling</span>`
     : nothing}
        </div>
        ${this._renderMemoryCallBody(call, hasError)}
      </div>
    `;
  }

  private _renderMemoryCallBody(call: MemorySearchCallState, hasError: boolean) {
   if (hasError) {
    return html`<div class="memory-error">${call.error || 'SemanticSearch failed'}</div>`;
   }
   if (call.results.length === 0) {
    return html`<div class="memory-empty">No matching memory chunks returned.</div>`;
   }
   return call.results.map((hit) => this._renderMemoryHit(hit));
  }

  private _renderMemoriesDisclosure() {
   if (!this.memories || this.memories.length === 0) return nothing;

   const calls = this.memories;
   const totalHits = calls.reduce((acc, c) => acc + c.results.length, 0);
   const anyError = calls.some((c) => c.isError || Boolean(c.error));
   const label = this._memoriesSummaryLabel(calls, totalHits, anyError);
   const preview = this._memoriesSummaryPreview(calls, anyError);

   return html`
      <details class="memories-disclosure">
        <summary class="memories-summary">
          <span class="memories-label">${label}</span>${preview
    ? html`<span class="memories-preview">${preview}</span>`
    : nothing}
        </summary>
        <div class="memories-body">
          ${calls.map((call) => this._renderMemoryCall(call))}
        </div>
      </details>
    `;
  }


 private _renderBackgroundTask() {
  if (!this.backgroundTask) return nothing;

  const bt = this.backgroundTask;
  const isLive = bt.status === 'promoted' || bt.status === 'working';
  const elapsedMs = this._nowMs - bt.startedAtMs;
  const showElapsed = Number.isFinite(elapsedMs) && elapsedMs >= 0;
  const kindGlyph = '🔧';

  if (isLive) {
   return html`
        <div class="tool-call-live long-running">
          <div class="tool-call-live-header">
            <span class="status-icon">⏳</span>
            <span class="kind-glyph">${kindGlyph}</span>
            <span class="tool-call-live-title">${bt.title}</span>
            ${showElapsed
     ? html`<span class="tool-call-elapsed">${this._formatElapsedMs(elapsedMs)}</span>`
     : nothing}
          </div>
          ${bt.detail
     ? html`<div class="tool-call-detail">${bt.detail}</div>`
     : nothing}
        </div>
      `;
  }

  // Completed or failed background task — show expanded result card
  const resultClass = bt.status === 'failed' ? 'tool-call-result failed' : 'tool-call-result';
  const statusIcon = bt.status === 'failed' ? '❌' : '✅';
  const durationMs = showElapsed ? elapsedMs : 0;
  return html`
        <div class="${resultClass}">
          <div class="tool-call-result-header">
            <span class="status-icon">${statusIcon}</span>
            <span class="kind-glyph">${kindGlyph}</span>
            <span class="tool-call-result-title">${bt.title}</span>
            ${showElapsed
    ? html`<span class="tool-call-result-elapsed">${this._formatElapsedMs(durationMs)}</span>`
    : nothing}
          </div>
          ${bt.detail
    ? html`<div class="tool-call-result-detail">${bt.detail}</div>`
    : nothing}
        </div>
      `;
 }
 private _planEntryIcon(status: string): string {
  switch (status) {
   case 'completed': return '☑';
   case 'in_progress': return '🔄';
   default: return '☐';
  }
 }

 private _renderPlan() {
  // A message legitimately may have no plan; tolerate an absent value rather
  // than dereferencing undefined (e.g. message state set without a plan field).
  if (!this.plan || this.plan.length === 0) return nothing;

  return html`
      <div class="plan-block">
        <div class="plan-header">Plan</div>
        ${this.plan.map(
   (entry) => html`
            <div class="plan-entry ${entry.status}">
              <span class="plan-entry-icon">${this._planEntryIcon(entry.status)}</span>
              <span class="plan-entry-content">${entry.content}</span>
            </div>
          `,
  )}
      </div>
    `;
 }

 private _handleReplyClick() {
  this.dispatchEvent(
   new CustomEvent('scroll-to-message', {
    detail: { messageId: this.replyToId },
    bubbles: true,
    composed: true,
   }),
  );
 }

 private _handleReplyKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' || e.key === ' ') {
   e.preventDefault();
   this._handleReplyClick();
  }
 }
}

customElements.define('chat-message-bubble', ChatMessageBubble);
