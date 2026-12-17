import { LitElement, html, css, nothing } from 'lit';
import { property, state } from 'lit/decorators.js';
import { unsafeHTML } from 'lit/directives/unsafe-html.js';
import { colorCSS, typographyCSS } from './shared-styles.js';
import type { ChatMessageRole } from '../services/agui-chat-client.js';
import type { ToolCallState, PlanEntryState, InjectedMemoriesState, InjectedMemoryChunkState } from './page-chat-panel.js';

export interface ScrollToMessageEventDetail {
 messageId: string;
}

const ONE_DAY_MS = 86_400_000;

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

      .tool-calls {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 4px;
      }

      .tool-call-chip {
        display: inline-flex;
        align-items: center;
        gap: 4px;
        max-width: 100%;
        padding: 2px 7px;
        border-radius: 10px;
        background: rgba(255, 255, 255, 0.08);
        border: 1px solid var(--color-border-subtle);
        color: var(--color-text-primary);
        font-family: inherit;
        font-size: 0.72rem;
        line-height: 1.35;
        cursor: default;
        box-sizing: border-box;
      }

      .tool-call-chip.expandable {
        cursor: pointer;
      }

      .tool-call-chip.expandable:hover {
        background: rgba(255, 255, 255, 0.14);
        border-color: var(--color-border-default);
      }

      .tool-call-chip.live {
        border-color: var(--color-accent, #5b9bd5);
        background: rgba(91, 155, 213, 0.12);
      }

      .tool-call-chip.long-running .status-icon {
        animation: tool-call-pulse 2s ease-in-out infinite;
      }

      @keyframes tool-call-pulse {
        0%, 100% { opacity: 1; }
        50% { opacity: 0.4; }
      }

      .tool-call-chip.failed {
        border-color: rgba(220, 53, 69, 0.45);
        background: rgba(220, 53, 69, 0.1);
      }

      .tool-call-chip.expanded {
        background: rgba(255, 255, 255, 0.16);
        border-color: var(--color-accent, #5b9bd5);
        box-shadow: 0 0 0 1px var(--color-accent, #5b9bd5);
      }

      .tool-call-chip.failed.expanded {
        background: rgba(220, 53, 69, 0.18);
        border-color: var(--color-error, #dc3545);
        box-shadow: 0 0 0 1px var(--color-error, #dc3545);
      }

      .tool-call-chip .status-icon {
        font-size: 0.68rem;
        flex-shrink: 0;
      }

      .tool-call-chip .kind-glyph {
        font-size: 0.75rem;
        flex-shrink: 0;
      }

      .tool-call-chip .tool-call-name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        min-width: 0;
      }

      .tool-call-chip .tool-call-elapsed {
        font-size: 0.66rem;
        color: var(--color-text-muted);
        font-variant-numeric: tabular-nums;
        flex-shrink: 0;
      }

      .tool-call-inspector {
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
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        font-weight: 600;
        color: var(--color-text-primary);
      }

      .tool-call-inspector-elapsed {
        font-size: 0.7rem;
        color: var(--color-text-muted);
        font-variant-numeric: tabular-nums;
        flex-shrink: 0;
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

      /* Shared collapsible turn sections: Memories, Reasoning, Tools */
      .memories-disclosure,
      .reasoning-channel,
      .tools-disclosure {
        margin-bottom: 6px;
        border-left: 2px solid var(--color-border-default);
        padding-left: 8px;
        font-size: 0.78rem;
        color: var(--color-text-muted);
      }

      .memories-disclosure[open],
      .reasoning-channel[open],
      .tools-disclosure[open] {
        margin-bottom: 10px;
      }

      .memories-summary,
      .reasoning-summary,
      .tools-summary {
        cursor: pointer;
        font-size: 0.72rem;
        font-weight: 500;
        color: var(--color-text-muted);
        user-select: none;
        line-height: 1.4;
      }

      .memories-summary {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .memories-summary:hover,
      .reasoning-summary:hover,
      .tools-summary:hover {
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

      .memories-label,
      .reasoning-summary,
      .tools-label {
        color: var(--color-text-primary);
        font-weight: 500;
      }

      .memories-preview,
      .tools-status-summary {
        color: var(--color-text-muted);
        font-weight: 400;
      }

      .tools-status-summary.has-error {
        color: var(--color-error, #ff8585);
      }

      .tools-body {
        margin-top: 6px;
        display: flex;
        flex-direction: column;
        gap: 6px;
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

      .memories-payload {
        display: flex;
        flex-direction: column;
        gap: 6px;
      }

      .memories-header {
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

      .memory-item {
        background: rgba(0, 0, 0, 0.18);
        border: 1px solid var(--color-border-subtle);
        border-radius: 6px;
        padding: 6px 8px;
        display: flex;
        flex-direction: column;
        gap: 5px;
      }

      .memory-item-meta {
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

 @property({ type: String })
 declare sender: ChatMessageRole;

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
 declare toolCalls: ToolCallState[];

 @property({ attribute: false })
 declare plan: PlanEntryState[];

 @property({ attribute: false })
 declare injectedMemories: InjectedMemoriesState | null;
 @state()
 private declare _nowMs: number;

 @state()
 private declare _expandedToolCallIds: Set<string>;

 private _elapsedTimerId: ReturnType<typeof setInterval> | null = null;
 private readonly _longRunningThresholdMs = 30_000; // 30 seconds

 constructor() {
  super();
  this.messageId = '';
  this.sender = 'assistant';
  this.senderName = '';
  this.agentDisplayName = '';
  this.systemEvent = false;
  this.renderedHtml = '';
  this.content = '';
  this.reasoning = '';
  this.edited = false;
  this.replyToId = '';
  this.toolCalls = [];
  this.plan = [];
  this.injectedMemories = null;
  this._nowMs = Date.now();
  this._expandedToolCallIds = new Set();
 }

 private _isLiveToolCallStatus(status: string): boolean {
  return status === 'pending' || status === 'in_progress' || status === 'running';
 }

 private _hasLiveToolCall(): boolean {
  return this.toolCalls.some((tc) => this._isLiveToolCallStatus(tc.status));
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

 override willUpdate(changedProperties: Map<string, unknown>) {
  super.willUpdate(changedProperties);
  if (
   changedProperties.has('messageId')
   && changedProperties.get('messageId') !== undefined
   && changedProperties.get('messageId') !== this.messageId
  ) {
   this._expandedToolCallIds = new Set();
  }
 }

 override updated(changedProperties: Map<string, unknown>) {
  super.updated(changedProperties);
  if (
   changedProperties.has('messageId')
   && changedProperties.get('messageId') !== undefined
   && changedProperties.get('messageId') !== this.messageId
   && this.shadowRoot
  ) {
   for (const detailsEl of this.shadowRoot.querySelectorAll<HTMLDetailsElement>('details')) {
    detailsEl.open = false;
   }
  }
  // Start or stop the timer based on whether there are live tool calls
  if (this._hasLiveToolCall()) {
   this._startElapsedTimer();
  } else {
   this._stopElapsedTimer();
  }
 }

 override render() {
  const isUser = this.sender === 'user';
  let bubbleClass: string;
  if (this.systemEvent) {
    bubbleClass = 'system-event';
  } else {
    bubbleClass = isUser ? 'user' : 'assistant';
  }

  const visibleContent = this.content.replaceAll('\u200B', '').trim();
  const hasReasoning = Boolean(this.reasoning);
  const showBodyContent = Boolean(this.renderedHtml) || visibleContent !== '';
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
        ${this._renderMemoriesDisclosure()}
        ${this._renderReasoningChannel(isStreamingReasoningOnly)}
        ${this._renderToolCalls()}
        ${showBodyContent
    ? html`<div class="content">
            ${this.renderedHtml
       ? unsafeHTML(this.renderedHtml)
       : html`${visibleContent}`}
          </div>`
    : nothing}
        ${this._renderAgentLabel()}
        ${this._renderPlan()}
        ${this.edited
    ? html`<div class="edited-indicator">(edited)</div>`
    : nothing}
      </div>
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
   case 'in_progress':
   case 'running': return '⏳'; // hourglass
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
   default: return '';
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

 private _formatCompletedDurationMs(durationMs: number): string {
  if (durationMs < 1000) {
   return `${Math.round(durationMs)}ms`;
  }
  return this._formatElapsedMs(durationMs);
 }

 private _formatToolDuration(tc: ToolCallState): string {
  if (this._isLiveToolCallStatus(tc.status)) {
   // startedAtMs is absent (or 0 in real time) for historical tool calls
   // without a start timestamp; only format elapsed when we have a sane value
   // so we never render "NaNs" or epoch-1970 offsets.
   const hasValidStart = typeof tc.startedAtMs === 'number'
    && Number.isFinite(tc.startedAtMs)
    && (tc.startedAtMs > 0 || (tc.startedAtMs === 0 && this._nowMs < ONE_DAY_MS));
   if (!hasValidStart) return '';
   const elapsedMs = this._nowMs - tc.startedAtMs;
   if (!Number.isFinite(elapsedMs) || elapsedMs < 0) return '';
   return this._formatElapsedMs(elapsedMs);
  }

  if (
   typeof tc.startedAtMs === 'number'
   && tc.startedAtMs > 0
   && tc.completedAtMs !== null
   && typeof tc.completedAtMs === 'number'
  ) {
   const durationMs = tc.completedAtMs - tc.startedAtMs;
   if (Number.isFinite(durationMs) && durationMs >= 0) {
    return this._formatCompletedDurationMs(durationMs);
   }
  }
  return '';
 }

 private _toolsSummaryStatus(): { suffix: string; hasError: boolean } {
  let runningCount = 0;
  let failedCount = 0;
  for (const tc of this.toolCalls) {
   if (this._isLiveToolCallStatus(tc.status)) {
    runningCount++;
   } else if (tc.status === 'failed') {
    failedCount++;
   }
  }
  const parts: string[] = [];
  if (runningCount > 0) parts.push(`${runningCount} running`);
  if (failedCount > 0) parts.push(`${failedCount} failed`);
  return {
   suffix: parts.join(', '),
   hasError: failedCount > 0 && runningCount === 0,
  };
 }

 private _renderToolCalls() {
  if (this.toolCalls.length === 0) return nothing;

  const { suffix, hasError } = this._toolsSummaryStatus();
  const expandedCalls = this.toolCalls.filter((tc) => this._expandedToolCallIds.has(tc.toolCallId));

  return html`
      <details class="tools-disclosure">
        <summary class="tools-summary">
          <span class="tools-label">🔧 Tools (${this.toolCalls.length})</span>${suffix
    ? html`<span class="tools-status-summary ${hasError ? 'has-error' : ''}"> · ${suffix}</span>`
    : nothing}
        </summary>
        <div class="tools-body">
          <div class="tool-calls">
            ${this.toolCalls.map((tc) => this._renderToolCallChip(tc))}
          </div>
          ${expandedCalls.map((tc) => this._renderExpandedToolCallInspector(tc))}
        </div>
      </details>
    `;
 }

 private _isLongRunning(tc: ToolCallState): boolean {
  const elapsedMs = this._nowMs - tc.startedAtMs;
  return tc.startedAtMs > 0 && Number.isFinite(elapsedMs) && elapsedMs >= this._longRunningThresholdMs;
 }

 private _hasInspectablePayload(tc: ToolCallState): boolean {
  return Boolean(
   (tc.arguments ?? '').trim()
   || (tc.result ?? '').trim()
   || (tc.errorMessage ?? '').trim()
   || (tc.detail ?? '').trim(),
  );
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
  if (e.repeat) return;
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

 private _renderToolCallChip(tc: ToolCallState) {
  const isLive = this._isLiveToolCallStatus(tc.status);
  const isLongRunning = isLive && this._isLongRunning(tc);
  const isFailed = tc.status === 'failed';
  const expandable = this._hasInspectablePayload(tc);
  const isExpanded = this._expandedToolCallIds.has(tc.toolCallId);
  const kindGlyph = this._kindGlyph(tc.kind);
  const durationText = this._formatToolDuration(tc);
  const label = tc.detail ? `${tc.title}: ${tc.detail}` : tc.title;

  const classes = ['tool-call-chip'];
  if (isLive) classes.push('live');
  if (isLongRunning) classes.push('long-running');
  if (isFailed) classes.push('failed');
  if (expandable) classes.push('expandable');
  if (isExpanded) classes.push('expanded');
  const chipClass = classes.join(' ');

  const innerContent = html`
    <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
    ${kindGlyph ? html`<span class="kind-glyph">${kindGlyph}</span>` : nothing}
    <span class="tool-call-name">${tc.title}</span>
    ${durationText ? html`<span class="tool-call-elapsed">${durationText}</span>` : nothing}
  `;

  if (!expandable) {
   return html`
     <span class="${chipClass}" data-tool-call-id=${tc.toolCallId} title="${label}">
       ${innerContent}
     </span>
   `;
  }

  return html`
    <button
      type="button"
      class="${chipClass}"
      data-tool-call-id=${tc.toolCallId}
      title="${label}"
      aria-expanded=${isExpanded ? 'true' : 'false'}
      aria-label="Inspect tool call ${tc.title}"
      @click=${() => this._toggleToolCallExpanded(tc.toolCallId)}
      @keydown=${(e: KeyboardEvent) => this._handleToolCallKeydown(e, tc.toolCallId)}
    >
      ${innerContent}
    </button>
  `;
 }

 private _renderExpandedToolCallInspector(tc: ToolCallState) {
  const isFailed = tc.status === 'failed' || Boolean(tc.errorMessage);
  const inspectorClass = isFailed ? 'tool-call-inspector failed' : 'tool-call-inspector';
  const kindGlyph = this._kindGlyph(tc.kind);
  const durationText = this._formatToolDuration(tc);
  const formattedArgs = tc.arguments ? this._formatStructuredPayload(tc.arguments) : '';
  const formattedResult = tc.result ? this._formatStructuredPayload(tc.result) : '';
  const errorText = tc.errorMessage ? this._formatStructuredPayload(tc.errorMessage) : '';
  const showResult = Boolean(formattedResult) && formattedResult !== errorText;
  const trimmedDetail = (tc.detail ?? '').trim();
  const showDetail = Boolean(trimmedDetail)
   && trimmedDetail !== formattedArgs
   && trimmedDetail !== formattedResult
   && trimmedDetail !== errorText;

  return html`
      <div class="${inspectorClass}" data-tool-call-id=${tc.toolCallId}>
        <div class="tool-call-inspector-header">
          <span class="status-icon">${this._toolCallStatusIcon(tc.status)}</span>
          ${kindGlyph ? html`<span class="kind-glyph">${kindGlyph}</span>` : nothing}
          <span class="tool-call-inspector-title">${tc.title}</span>
          ${durationText
    ? html`<span class="tool-call-inspector-elapsed">${durationText}</span>`
    : nothing}
          <button
            type="button"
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
        ${showDetail
    ? html`<div class="tool-call-section">
              <div class="tool-call-section-label">Detail</div>
              <pre class="tool-call-code tool-call-detail">${trimmedDetail}</pre>
            </div>`
    : nothing}
      </div>
    `;
 }

 private _renderReasoningChannel(isStreamingOnly = false) {
  if (!this.reasoning) return nothing;
  const label = isStreamingOnly ? '💭 Thinking…' : '💭 Reasoning';
  return html`
      <details class="reasoning-channel">
        <summary class="reasoning-summary">${label}</summary>
        <div class="reasoning-body">${this.reasoning}</div>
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

  private _memoriesSummaryLabel(memories: InjectedMemoriesState, hasError: boolean): string {
   const count = memories.chunks.length;
   if (hasError && count === 0) {
    return '🧠 Memories (error)';
   }
   if (count === 0) {
    return '🧠 Memories (0 results)';
   }
   return `🧠 Memories (${count} injected)`;
  }

  private _memoriesSummaryPreview(memories: InjectedMemoriesState, hasError: boolean): string {
   const previewParts: string[] = [];
   if (memories.query) {
    previewParts.push(`"${this._truncateMemoryPreview(memories.query, 40)}"`);
   }
   const firstChunk = memories.chunks[0];
   if (firstChunk) {
    const chunkTitle = firstChunk.title || firstChunk.identifier || 'memory';
    const snippet = this._truncateMemoryPreview(firstChunk.chunkText, 55);
    const snippetSuffix = snippet ? `: ${snippet}` : '';
    previewParts.push(`#${firstChunk.rank} ${chunkTitle}${snippetSuffix}`);
   } else if (hasError && memories.error) {
    previewParts.push(this._truncateMemoryPreview(memories.error, 60));
   }
   return previewParts.length > 0 ? ` — ${previewParts.join(' · ')}` : '';
  }

  private _renderInjectedMemoryChunk(chunk: InjectedMemoryChunkState) {
   const titleText = chunk.title || chunk.identifier || '(untitled)';
   let pageHref = '';
   if (chunk.identifier) {
    pageHref = chunk.headingSlug
     ? `/${encodeURIComponent(chunk.identifier)}#${encodeURIComponent(chunk.headingSlug)}`
     : `/${encodeURIComponent(chunk.identifier)}`;
   }
   const scoreText = Number.isFinite(chunk.score) ? `score ${chunk.score.toFixed(3)}` : '';

   return html`
      <div class="memory-item">
        <div class="memory-item-meta">
          <span class="memory-rank">#${chunk.rank}</span>
          ${pageHref
     ? html`<a class="memory-title" href=${pageHref}>${titleText}</a>`
     : html`<span class="memory-title">${titleText}</span>`}
          ${chunk.identifier
     ? html`<code class="memory-id">${chunk.identifier}</code>`
     : nothing}
          ${chunk.headingPath.length > 0
     ? html`<span class="memory-path">${chunk.headingPath.join(' › ')}</span>`
     : nothing}
          ${chunk.chunkCount > 1
     ? html`<span class="memory-chunk-pos">${chunk.chunkOrdinal + 1}/${chunk.chunkCount}</span>`
     : nothing}
          ${scoreText
     ? html`<span class="memory-score">${scoreText}</span>`
     : nothing}
        </div>
        <div class="memory-chunk">${chunk.chunkText}</div>
      </div>
    `;
  }

  private _renderInjectedMemoriesPayload(memories: InjectedMemoriesState, hasError: boolean) {
   const count = memories.chunks.length;
   let countLabel = `${count} injected`;
   if (hasError && count === 0) {
    countLabel = 'error';
   } else if (count === 0) {
    countLabel = '0 results';
   }

   return html`
      <div class="memories-payload">
        <div class="memories-header">
          <span>Search query:</span>
          <code class="memory-query">${memories.query || '(empty query)'}</code>
          <span class="memory-badge">${countLabel}</span>
          ${memories.indexReady === false
     ? html`<span class="memory-badge warn">index backfilling</span>`
     : nothing}
        </div>
        ${this._renderInjectedMemoriesBody(memories, hasError)}
      </div>
    `;
  }

  private _renderInjectedMemoriesBody(memories: InjectedMemoriesState, hasError: boolean) {
   if (hasError) {
    return html`<div class="memory-error">${memories.error || 'Pre-inference search failed'}</div>`;
   }
   if (memories.chunks.length === 0) {
    return html`<div class="memory-empty">Pre-inference search returned 0 results — no memories injected.</div>`;
   }
   return memories.chunks.map((chunk) => this._renderInjectedMemoryChunk(chunk));
  }

  private _renderMemoriesDisclosure() {
   if (!this.injectedMemories) return nothing;

   const memories = this.injectedMemories;
   const hasError = memories.isError || Boolean(memories.error);
   const label = this._memoriesSummaryLabel(memories, hasError);
   const preview = this._memoriesSummaryPreview(memories, hasError);

   return html`
      <details class="memories-disclosure">
        <summary class="memories-summary">
          <span class="memories-label">${label}</span>${preview
    ? html`<span class="memories-preview">${preview}</span>`
    : nothing}
        </summary>
        <div class="memories-body">
          ${this._renderInjectedMemoriesPayload(memories, hasError)}
        </div>
      </details>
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
