import { LitElement, html, css, nothing } from 'lit';
import { property, state } from 'lit/decorators.js';
import { ChatMarkdownRenderer } from './chat-markdown-renderer.js';
import { sharedStyles, colorCSS, typographyCSS, zIndexCSS, forceDarkTokensCSS } from './shared-styles.js';
import { DrawerMixin } from './drawer-mixin.js';
import { registerAmbientCTA, type AmbientCTA } from './drawer-coordinator.js';
import type { ScrollToMessageEventDetail } from './chat-message-bubble.js';
import './chat-message-bubble.js';
import './agent-selector.js';
import type { AgentSelector, AgentsLoadedEventDetail } from './agent-selector.js';
import {
 uploadChatAttachment,
 buildAttachmentMarkdown,
 revokePreviews,
 type ChatAttachment,
} from '../services/chat-attachment-service.js';
import {
 AGUIChatClient,
 AGUIHttpError,
 OPEN_CHAT_PANEL_EVENT,
 type AGUIActivitySnapshotEvent,
 type AGUICustomEvent,
 type AGUIEvent,
 type AGUIInterrupt,
 type AGUIMessagesSnapshotEvent,
 type AGUISnapshotMessage,
 type AGUITextMessageStartEvent,
 type AGUIToolCallResultEvent,
 type AGUIToolCallStartEvent,
 type ChatMessageRole,
} from '../services/agui-chat-client.js';

const STORAGE_KEY = 'chat-panel-open';
const MAX_INPUT_LENGTH = 2000;
const INITIAL_RECONNECT_DELAY_MS = 1000;
const MAX_RECONNECT_DELAY_MS = 30000;
const STATUS_POLL_INTERVAL_MS = 15000;
const STREAM_MARKDOWN_DEBOUNCE_MS = 60;

export interface ToolCallState {
 toolCallId: string;
 title: string;
 status: string;
 kind: string;
 detail: string;
 arguments?: string;
 result?: string;
 errorMessage?: string;
 startedAtMs: number;
 completedAtMs: number | null;
}

export type TurnOutcome = '' | 'success' | 'cancelled' | 'error';

export interface PlanEntryState {
 content: string;
 status: string;
 priority: string;
}

export interface InjectedMemoryChunkState {
 rank: number;
 identifier: string;
 title: string;
 score: number;
 chunkText: string;
 headingPath: string[];
 headingSlug: string;
 chunkOrdinal: number;
 chunkCount: number;
}

export interface InjectedMemoriesState {
 query: string;
 chunks: InjectedMemoryChunkState[];
 indexReady?: boolean;
 isError: boolean;
 error: string;
}

export interface PermissionRequestState {
 requestId: string;
 title: string;
 description: string;
 options: { optionId: string; label: string; description: string }[];
}

export interface ChatMessageState {
 id: string;
 sender: ChatMessageRole;
 content: string;
 reasoning: string;
 timestamp: Date;
 renderedHtml: string;
 senderName: string;
 /** Display name of the agent that produced this message (assistant only). */
 agentDisplayName: string;
 /** True for synthetic system event rows (e.g. agent switches). */
 systemEvent: boolean;
 replyToId: string;
 edited: boolean;
 toolCalls: ToolCallState[];
 plan: PlanEntryState[];
 injectedMemories: InjectedMemoriesState | null;
}

declare global {
 interface HTMLElementTagNameMap {
  'page-chat-panel': PageChatPanel;
 }
}

export class PageChatPanel extends DrawerMixin(LitElement) implements AmbientCTA {
 override readonly drawerId = 'page-chat';

 static override readonly styles = [
  colorCSS,
  typographyCSS,
  zIndexCSS,
  forceDarkTokensCSS,
  css`
      :host {
        display: block;
      }

      .fab {
        position: fixed;
        bottom: 70px;
        right: 16px;
        width: 48px;
        height: 48px;
        border-radius: 50%;
        background: var(--color-editor-surface);
        border: 1px solid var(--color-editor-border);
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
        z-index: var(--z-ambient);
        cursor: pointer;
        display: flex;
        align-items: center;
        justify-content: center;
        color: var(--color-text-muted);
        font-size: 1.2rem;
        transition: all 0.2s ease;
      }

      .fab:hover:not(.disabled) {
        color: var(--color-text-primary);
        box-shadow: 0 6px 16px rgba(0, 0, 0, 0.4);
      }

      .fab[hidden] {
        display: none;
      }

      .fab.disabled {
        opacity: 0.4;
        cursor: not-allowed;
      }

      .panel {
        position: fixed;
        top: 48px;
        right: 0;
        bottom: 0;
        width: 350px;
        background: var(--color-editor-surface);
        border-left: 1px solid var(--color-editor-border);
        display: flex;
        flex-direction: column;
        z-index: var(--z-drawer);
        transform: translateX(100%);
        transition: transform 0.3s ease;
      }

      .panel.open {
        transform: translateX(0);
      }

      .panel-header {
        padding: 12px 16px;
        border-bottom: 1px solid var(--color-editor-border);
        display: flex;
        align-items: center;
        justify-content: space-between;
        flex-shrink: 0;
      }

      .panel-title {
        font-size: 0.9rem;
        font-weight: 600;
        color: var(--color-text-primary);
      }

      .panel-actions {
        display: flex;
        align-items: center;
        gap: 6px;
      }

      .clear-button,
      .close-button {
        background: none;
        border: none;
        color: var(--color-text-muted);
        cursor: pointer;
        font-size: 1.1rem;
        padding: 4px;
      }

      .clear-button:hover,
      .close-button:hover {
        color: var(--color-text-primary);
      }

      .run-outcome-banner {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 8px;
        padding: 6px 12px;
        font-size: 0.75rem;
        flex-shrink: 0;
      }

      .run-outcome-banner.cancelled {
        background: rgba(255, 193, 7, 0.14);
        color: var(--color-warning, #f0ad4e);
        border-top: 1px solid rgba(255, 193, 7, 0.3);
      }

      .run-outcome-banner.error {
        background: rgba(220, 53, 69, 0.14);
        color: var(--color-error, #ff6b6b);
        border-top: 1px solid rgba(220, 53, 69, 0.3);
      }

      .run-outcome-dismiss {
        background: none;
        border: none;
        color: inherit;
        cursor: pointer;
        font-size: 0.85rem;
        padding: 0 4px;
        opacity: 0.8;
      }

      .run-outcome-dismiss:hover {
        opacity: 1;
      }

      .messages-container {
        flex: 1;
        overflow-y: auto;
        overscroll-behavior: contain;
        padding: 12px;
        display: flex;
        flex-direction: column;
      }

      .status-banner {
        padding: 8px 12px;
        font-size: 0.8rem;
        text-align: center;
        flex-shrink: 0;
        color: var(--color-text-muted);
      }

      .status-banner.reconnecting {
        background: rgba(255, 193, 7, 0.15);
        color: var(--color-warning);
      }

      .status-banner.disconnected {
        background: rgba(220, 53, 69, 0.15);
        color: var(--color-error);
      }

      .thinking-indicator {
        padding: 8px 12px;
        font-size: 0.8rem;
        color: var(--color-text-muted);
        display: flex;
        align-items: center;
        gap: 6px;
      }

      .stop-button {
        margin-left: auto;
        background: rgba(220, 53, 69, 0.15);
        border: 1px solid rgba(220, 53, 69, 0.4);
        border-radius: 4px;
        color: var(--color-error);
        padding: 2px 8px;
        cursor: pointer;
        font-size: 0.75rem;
        flex-shrink: 0;
      }

      .stop-button:hover {
        background: rgba(220, 53, 69, 0.3);
      }

      .thinking-dots {
        display: inline-flex;
        gap: 3px;
      }

      .thinking-dots span {
        width: 6px;
        height: 6px;
        border-radius: 50%;
        background: var(--color-text-muted);
        animation: thinking-bounce 1.4s ease-in-out infinite;
      }

      .thinking-dots span:nth-child(2) {
        animation-delay: 0.2s;
      }

      .thinking-dots span:nth-child(3) {
        animation-delay: 0.4s;
      }

      @keyframes thinking-bounce {
        0%, 80%, 100% {
          opacity: 0.3;
          transform: scale(0.8);
        }
        40% {
          opacity: 1;
          transform: scale(1);
        }
      }

      .composer {
        margin: 0 12px 8px;
        padding: 4px 8px;
        border: 1px solid var(--color-editor-border);
        border-radius: 12px;
        display: flex;
        flex-direction: column;
        gap: 6px;
        flex-shrink: 0;
      }

      .composer.drag-over {
        background: rgba(255, 255, 255, 0.05);
        border-color: var(--color-text-muted);
      }

      .attachment-chips {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
        padding: 0;
      }

      .attachment-chip {
        display: flex;
        align-items: center;
        gap: 4px;
        background: rgba(255, 255, 255, 0.1);
        border: 1px solid var(--color-editor-border);
        border-radius: 4px;
        padding: 3px 6px;
        font-size: 0.75rem;
        color: var(--color-text-primary);
        max-width: 160px;
      }

      .attachment-chip img {
        width: 20px;
        height: 20px;
        object-fit: cover;
        border-radius: 2px;
        flex-shrink: 0;
      }

      .attachment-chip .chip-name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        flex: 1;
        min-width: 0;
      }

      .attachment-chip .chip-remove {
        background: none;
        border: none;
        color: var(--color-text-muted);
        cursor: pointer;
        font-size: 0.8rem;
        padding: 0 2px;
        line-height: 1;
        flex-shrink: 0;
      }

      .attachment-chip .chip-remove:hover {
        color: var(--color-error);
      }

      .input-row {
        display: flex;
        gap: 8px;
        align-items: flex-end;
      }

      .attach-button {
        background: none;
        border: none;
        color: var(--color-text-muted);
        cursor: pointer;
        font-size: 1rem;
        padding: 8px;
        flex-shrink: 0;
        display: flex;
        align-items: center;
        justify-content: center;
        position: relative;
      }

      .attach-button:hover:not(:disabled) {
        color: var(--color-text-primary);
      }

      .attach-button:disabled {
        opacity: 0.4;
        cursor: not-allowed;
      }

      .attach-menu {
        position: absolute;
        bottom: calc(100% + 4px);
        left: 0;
        background: var(--color-editor-surface);
        border: 1px solid var(--color-editor-border);
        border-radius: 6px;
        padding: 4px 0;
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
        min-width: 160px;
        z-index: 10;
      }

      .attach-menu-item {
        display: flex;
        align-items: center;
        gap: 8px;
        background: none;
        border: none;
        color: var(--color-text-primary);
        cursor: pointer;
        font-size: 0.85rem;
        padding: 8px 14px;
        width: 100%;
        text-align: left;
        white-space: nowrap;
      }

      .attach-menu-item:hover {
        background: rgba(255, 255, 255, 0.08);
      }

      .composer .composer-input {
        flex: 1;
        min-width: 0;
        width: 100%;
        border: none;
        border-radius: 0;
        background: transparent;
        color: var(--color-text-primary);
        padding: 8px 4px;
        font-size: 0.9rem;
        font-family: inherit;
        line-height: 1.4;
        min-height: 44px;
        max-height: 120px;
        overflow-y: auto;
        white-space: pre-wrap;
        word-break: break-word;
        outline: none;
        box-sizing: border-box;
        -webkit-tap-highlight-color: transparent;
        touch-action: manipulation;
      }

      .composer .composer-input[data-empty="true"]::before {
        content: attr(data-placeholder);
        color: var(--color-text-muted);
        pointer-events: none;
      }

      .composer .composer-input.disabled {
        opacity: 0.5;
        cursor: not-allowed;
      }

      .attachment-chip.uploading {
        color: var(--color-text-muted);
        font-style: italic;
      }

      .composer:focus-within {
        border-color: var(--color-text-muted);
      }

      .send-button {
        background: var(--color-chat-user-bg);
        border: none;
        border-radius: 50%;
        color: var(--color-chat-user-text);
        padding: 8px;
        cursor: pointer;
        font-size: 0.85rem;
        flex-shrink: 0;
        display: flex;
        align-items: center;
        justify-content: center;
        width: 34px;
        height: 34px;
      }

      .send-button:hover:not(:disabled) {
        background: var(--color-chat-user-bg-hover);
      }

      .send-button:disabled {
        opacity: 0.5;
        cursor: not-allowed;
      }

      .empty-state {
        flex: 1;
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: 12px;
        color: var(--color-text-muted);
        font-size: 0.85rem;
        text-align: center;
        padding: 24px;
      }

      .suggestion-chip {
        border: 1px solid var(--color-text-muted);
        border-radius: 16px;
        background: transparent;
        color: var(--color-text-muted);
        font-size: 0.8rem;
        padding: 6px 14px;
        cursor: pointer;
      }

      .suggestion-chip:hover {
        color: var(--color-text);
        border-color: var(--color-text);
      }

      .permission-prompt {
        padding: 10px 12px;
        margin: 0;
        background: rgba(255, 193, 7, 0.1);
        border-top: 1px solid rgba(255, 193, 7, 0.3);
        flex-shrink: 0;
      }

      .permission-title {
        font-size: 0.8rem;
        font-weight: 600;
        color: var(--color-warning);
        margin-bottom: 4px;
      }

      .permission-description {
        font-size: 0.8rem;
        color: var(--color-text-primary);
        margin-bottom: 8px;
        line-height: 1.4;
      }

      .permission-options {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
      }

      .permission-btn {
        background: var(--color-chat-user-bg);
        border: 1px solid var(--color-editor-border);
        border-radius: 4px;
        color: var(--color-chat-user-text);
        padding: 4px 10px;
        cursor: pointer;
        font-size: 0.8rem;
      }

      .permission-btn:hover {
        background: var(--color-chat-user-bg-hover);
      }

      .permission-btn.cancel {
        background: rgba(220, 53, 69, 0.15);
        border-color: rgba(220, 53, 69, 0.4);
        color: var(--color-error);
      }

      .permission-btn.cancel:hover {
        background: rgba(220, 53, 69, 0.3);
      }

      @media (max-width: 768px) {
        .panel {
          top: 0;
          bottom: 0;
          left: 0;
          right: 0;
          width: 100%;
          height: 100dvh;
          max-height: none;
          border-left: none;
          border-radius: 0;
          transform: translateY(100%);
        }

        .panel.open {
          transform: translateY(0);
        }
      }
    `,
 ];

 @property({ type: String })
 declare page: string;

 @property({ type: String })
 declare persona: string;

 @state()
 declare _fabVisible: boolean;

 @state()
 declare messages: ChatMessageState[];

 @state()
 declare streamState: 'connected' | 'reconnecting' | 'disconnected';

 @state()
 declare waitingForAssistant: boolean;

 // True for the whole active turn (prompt start until completion), driven by the
 // backend turn-status event. Gates the Stop button so it stays available during
 // thinking and tool use, not just while awaiting the first token.
 @state()
 declare turnActive: boolean;

 @state()
 declare lastTurnOutcome: TurnOutcome;

 @state()
 private declare _hasRegisteredAgents: boolean;

 @state()
 declare error: Error | null;

 @state()
 declare agentConnected: boolean;

 @state()
 declare effectiveAgentId: string;

 @state()
 declare effectiveAgentDisplayName: string;

 @state()
 declare pendingPermission: PermissionRequestState | null;

 @state()
 declare _pendingAttachments: ChatAttachment[];

 @state()
 declare _hasDraftText: boolean;

 @state()
 declare _attachMenuOpen: boolean;

 @state()
 declare _attachUploadError: string | null;

 @state()
 declare _uploadingCount: number;

 @state()
 declare _dragOver: boolean;

 private pendingMessage: string | null = null;
 private readonly messagesById = new Map<string, ChatMessageState>();
 private readonly toolCallToMessageId = new Map<string, string>();
 private readonly pendingToolCallsByMsgId = new Map<string, ToolCallState[]>();
 private readonly pendingPlansByMsgId = new Map<string, PlanEntryState[]>();
 private readonly pendingInjectedMemoriesByMsgId = new Map<string, InjectedMemoriesState>();
 private readonly markdownTimersByMsgId = new Map<string, ReturnType<typeof setTimeout>>();
 private activeAssistantMsgId = '';
 private streamSubscription: AbortController | undefined;
 private statusPollTimer: ReturnType<typeof setInterval> | undefined;
 private readonly aguiClient: AGUIChatClient;
 private readonly markdownRenderer: ChatMarkdownRenderer;
 private readonly _handleVisibilityChange: () => void;
 private readonly _handleViewportChange: () => void;
 private readonly _handleGlobalKeydown: (e: KeyboardEvent) => void;
 private readonly _handleGlobalClick: () => void;
 private readonly _handleOpenChatPanel: (e: Event) => void;
 private userHasScrolled = false;
 private _viewportFrame: number | undefined;

 private _restoreOpen = false;
 private _panelEverOpened = false;

 constructor() {
  super();
  this.page = '';
  this.persona = '';
  this._fabVisible = true;
  this.messages = [];
  this.streamState = 'disconnected';
  this.waitingForAssistant = false;
  this.turnActive = false;
  this.lastTurnOutcome = '';
  this._hasRegisteredAgents = false;
  this.error = null;
  this.agentConnected = false;
  this.effectiveAgentId = '';
  this.effectiveAgentDisplayName = '';
  this.pendingPermission = null;
  this._pendingAttachments = [];
  this._attachMenuOpen = false;
  this._attachUploadError = null;
  this._uploadingCount = 0;
  this._dragOver = false;
  this._hasDraftText = false;
  this.aguiClient = new AGUIChatClient();
  this.markdownRenderer = new ChatMarkdownRenderer();
  this._handleVisibilityChange = this.handleVisibilityChange.bind(this);
  this._handleViewportChange = this.handleViewportChange.bind(this);
  this._handleGlobalKeydown = this.handleGlobalKeydown.bind(this);
  this._handleGlobalClick = this._closeAttachMenu.bind(this);
  this._handleOpenChatPanel = this.handleOpenChatPanelEvent.bind(this);

  // Read localStorage flag; actual open deferred to connectedCallback
  try {
   this._restoreOpen = localStorage.getItem(STORAGE_KEY) === 'true';
  } catch {
   // localStorage unavailable
  }
 }

 private _ctaCleanup: (() => void) | undefined;

 override connectedCallback() {
  super.connectedCallback();
  this._ctaCleanup = registerAmbientCTA(this);
  document.addEventListener('visibilitychange', this._handleVisibilityChange);
  document.addEventListener('keydown', this._handleGlobalKeydown);
  document.addEventListener('click', this._handleGlobalClick);
  window.addEventListener(OPEN_CHAT_PANEL_EVENT, this._handleOpenChatPanel);
  const viewport = window.visualViewport;
  viewport?.addEventListener('resize', this._handleViewportChange);
  viewport?.addEventListener('scroll', this._handleViewportChange);
  if (this._restoreOpen) {
   this.openDrawer();
   this._restoreOpen = false;
  }
  void this.pollChatStatus();
  this.statusPollTimer = setInterval(() => this.pollChatStatus(), STATUS_POLL_INTERVAL_MS);
 }

 override disconnectedCallback() {
  super.disconnectedCallback();
  this._ctaCleanup?.();
  this._ctaCleanup = undefined;
  document.removeEventListener('visibilitychange', this._handleVisibilityChange);
  document.removeEventListener('keydown', this._handleGlobalKeydown);
  document.removeEventListener('click', this._handleGlobalClick);
  window.removeEventListener(OPEN_CHAT_PANEL_EVENT, this._handleOpenChatPanel);
  const viewport = window.visualViewport;
  viewport?.removeEventListener('resize', this._handleViewportChange);
  viewport?.removeEventListener('scroll', this._handleViewportChange);
  this.cancelPendingViewportSync();
  this.clearMarkdownTimers();
  revokePreviews(this._pendingAttachments);
  this.stopStream();
  if (this.statusPollTimer) {
   clearInterval(this.statusPollTimer);
   this.statusPollTimer = undefined;
  }
 }

 override updated(changedProperties: Map<string, unknown>) {
  super.updated(changedProperties);

  if (changedProperties.has('page')) {
   const oldPage = changedProperties.get('page');
   if (oldPage !== undefined && oldPage !== this.page) {
    this.stopStream();
    this.clearVisibleChat();
    this._hasRegisteredAgents = false;
    if (this.page && this._panelEverOpened) {
     void this.startStream();
    }
   }
  }
 }

 private get _emptyStateMessage(): string {
  return this.persona
   ? 'Send a message to start chatting with ' + this.persona + ' about this page.'
   : 'Send a message to start chatting about this page.';
 }

 private get _thinkingText(): string {
  return this.persona ? this.persona + ' is thinking' : 'Thinking...';
 }

 private get _chatAvailable(): boolean {
  return this.agentConnected;
 }

 private _renderFab() {
  const fabClass = this._chatAvailable ? 'fab' : 'fab disabled';
  const fabHidden = !this._fabVisible || this.drawerOpen;
  return html`
      <button
        class="${fabClass}"
        ?hidden=${fabHidden}
        @click=${this.toggleDrawer}
        aria-label=${this.persona ? 'Chat with ' + this.persona : 'Open chat'}
        aria-controls="chat-panel"
        aria-expanded=${this.drawerOpen ? 'true' : 'false'}
      >
        <i class="fa-solid fa-robot"></i>
      </button>
    `;
 }

 private _renderDisconnectedBanner() {
  if (!this._chatAvailable) {
   const disconnectedText = this.persona ? this.persona + ' is not connected' : 'Not connected';
   return html`<div class="status-banner disconnected">${disconnectedText}</div>`;
  }
  if (this.streamState === 'disconnected' && this.error) {
   return html`<div class="status-banner disconnected">${this.error.message}</div>`;
  }
  return nothing;
 }

 override render() {
  const notConnectedText = this.persona ? this.persona + ' is not connected' : 'Not connected';
  const inputEnabled = this._chatAvailable;
  const placeholder = inputEnabled ? 'Type a message...' : notConnectedText;
  const thinkingContent = this.waitingForAssistant
   ? html`<span class="thinking-dots">
                  <span></span><span></span><span></span>
                </span>
                ${this._thinkingText}`
   : html`<span class="working-label">Working…</span>`;
  return html`
      ${sharedStyles}
      ${this._renderFab()}

      <div
        id="chat-panel"
        class="panel force-dark ${this.drawerOpen ? 'open' : ''}"
        ?inert=${!this.drawerOpen}
        @paste=${this._handlePaste}
      >
        <div class="panel-header">
          ${this._hasRegisteredAgents
    ? nothing
    : html`<span class="panel-title">${this.persona}</span>`}
          <agent-selector
            ?hidden=${!this._hasRegisteredAgents}
            .page=${this.page}
            .agentConnected=${this.agentConnected}
            .effectiveAgentId=${this.effectiveAgentId}
            .effectiveAgentDisplayName=${this.effectiveAgentDisplayName}
            @agents-loaded=${this._handleAgentsLoaded}
            @agent-selected=${this._handleAgentSelected}
          ></agent-selector>
          <div class="panel-actions">
            <button
              class="clear-button"
              @click=${this._handleClearClick}
              aria-label="Clear chat"
              title="Clear chat"
            >
              <i class="fa-solid fa-trash-can"></i>
            </button>
            <button class="close-button" @click=${this.closeDrawer} aria-label="Close chat">
              <i class="fa-solid fa-xmark"></i>
            </button>
          </div>
        </div>

        ${this.streamState === 'reconnecting'
    ? html`<div class="status-banner reconnecting">Reconnecting...</div>`
    : nothing}
        ${this._renderDisconnectedBanner()}

        <div
          class="messages-container"
          role="log"
          aria-live="polite"
          aria-label="Chat messages"
          @scroll=${this._handleScroll}
        >
          ${this.messages.length === 0
    ? html`<div class="empty-state">
                <span>${this._emptyStateMessage}</span>
                <button
                  class="suggestion-chip"
                  @click=${this._handleMakeAppSuggestion}
                  title="Asks the agent to convert this page into an page app (it will create a new page for the app and link to it, leaving this page's content alone)"
                >
                  Make an app out of this page
                </button>
              </div>`
    : this.messages.map(
     (msg) => html`
                  <chat-message-bubble
                    message-id=${msg.id}
                    .sender=${msg.sender}
                    .senderName=${msg.senderName}
                    .systemEvent=${msg.systemEvent}
                    .agentDisplayName=${msg.agentDisplayName}
                    .content=${msg.content}
                    .reasoning=${msg.reasoning}
                    .renderedHtml=${msg.renderedHtml}
                    ?edited=${msg.edited}
                    reply-to-id=${msg.replyToId}
                    .toolCalls=${msg.toolCalls}
                    .plan=${msg.plan}
                    .injectedMemories=${msg.injectedMemories}
                    @scroll-to-message=${this._handleScrollToMessage}
                  ></chat-message-bubble>
                `,
    )}
        </div>
        ${this.turnActive
    ? html`<div class="thinking-indicator">
              ${thinkingContent}
              <button class="stop-button" @click=${this._handleStopClick} aria-label="Stop">
                Stop
              </button>
            </div>`
    : nothing}

        ${this._renderRunOutcomeBanner()}

        ${this._renderPermissionPrompt()}

        <div
          class="composer ${this._dragOver ? 'drag-over' : ''}"
          @dragover=${this._handleDragOver}
          @dragleave=${this._handleDragLeave}
          @drop=${this._handleDrop}
        >
          ${this._pendingAttachments.length > 0 || this._uploadingCount > 0
    ? html`<div class="attachment-chips" role="list" aria-label="Pending attachments">
                ${this._pendingAttachments.map(
     (a, i) => html`
                  <div class="attachment-chip" role="listitem" aria-label="${a.filename}">
                    ${a.mimeType.startsWith('image/')
       ? html`<img src=${a.previewUrl} alt=${a.filename} />`
       : html`<i class="fa-solid fa-paperclip" aria-hidden="true"></i>`}
                    <span class="chip-name" title=${a.filename}>${a.filename}</span>
                    <button
                      class="chip-remove"
                      @click=${() => this._removeAttachment(i)}
                      aria-label="Remove ${a.filename}"
                      title="Remove"
                    >×</button>
                  </div>
                `,
    )}
                ${this._uploadingCount > 0
     ? html`<div class="attachment-chip uploading" role="status">Uploading…</div>`
     : nothing}
              </div>`
    : nothing}
          ${this._attachUploadError
    ? html`<div class="status-banner disconnected" role="alert">${this._attachUploadError}</div>`
    : nothing}
          <div class="input-row" @click=${this._focusTextarea}>
            <!-- Hidden file inputs for the attach menu actions -->
            <input
              type="file"
              class="attach-input-file"
              accept="*/*"
              style="display:none"
              @change=${this._handleFileInputChange}
            />
            <input
              type="file"
              class="attach-input-image"
              accept="image/*"
              style="display:none"
              @change=${this._handleFileInputChange}
            />
            <input
              type="file"
              class="attach-input-camera"
              accept="image/*"
              capture="environment"
              style="display:none"
              @change=${this._handleFileInputChange}
            />
            <button
              class="attach-button"
              ?disabled=${!inputEnabled}
              @click=${this._toggleAttachMenu}
              aria-label="Attach file"
              aria-expanded=${this._attachMenuOpen ? 'true' : 'false'}
              aria-haspopup="menu"
              title="Attach file"
            >
              <i class="fa-solid fa-plus" aria-hidden="true"></i>
              ${this._attachMenuOpen
    ? html`<div class="attach-menu" role="menu" @click=${(e: Event) => e.stopPropagation()}>
                    <button
                      class="attach-menu-item"
                      role="menuitem"
                      @click=${this._handleMenuUploadFile}
                    >
                      <i class="fa-solid fa-folder-open" aria-hidden="true"></i> Upload file
                    </button>
                    <button
                      class="attach-menu-item"
                      role="menuitem"
                      @click=${this._handleMenuUploadImage}
                    >
                      <i class="fa-solid fa-image" aria-hidden="true"></i> Photo library
                    </button>
                    <button
                      class="attach-menu-item"
                      role="menuitem"
                      @click=${this._handleMenuCamera}
                    >
                      <i class="fa-solid fa-camera" aria-hidden="true"></i> Camera
                    </button>
                    ${this._supportsClipboardRead()
      ? html`<button
                      class="attach-menu-item"
                      role="menuitem"
                      @click=${this._handleMenuPasteClipboard}
                    >
                      <i class="fa-solid fa-paste" aria-hidden="true"></i> Paste from clipboard
                    </button>`
      : nothing}
                  </div>`
    : nothing}
            </button>
            <div
              class="composer-input ${!inputEnabled ? 'disabled' : ''}"
              role="textbox"
              aria-multiline="true"
              aria-label="Message input"
              aria-disabled=${!inputEnabled ? 'true' : 'false'}
              contenteditable=${inputEnabled ? 'true' : 'false'}
              tabindex=${inputEnabled ? '0' : '-1'}
              data-placeholder="${placeholder}"
              data-empty=${this._hasDraftText ? 'false' : 'true'}
              enterkeyhint="send"
              @keydown=${this._handleKeydown}
              @beforeinput=${this._handleBeforeInput}
              @paste=${this._handlePaste}
              @input=${this._handleComposerInput}
            ></div>
           ${this._hasDraftText || this._pendingAttachments.length > 0
    ? html`<button
            class="send-button"
            @click=${this._handleSendClick}
            ?disabled=${!inputEnabled}
            aria-label="Send message"
          >
            <i class="fa-solid fa-arrow-up" aria-hidden="true"></i>
          </button>`
    : nothing}
          </div>
        </div>
      </div>
    `;
 }

 override openDrawer(): void {
  super.openDrawer();
  this.resizePanel();
  try { localStorage.setItem(STORAGE_KEY, 'true'); } catch { /* */ }
  if (!this._panelEverOpened) {
   this._panelEverOpened = true;
   if (this.page) {
    void this.startStream();
   }
  }
  void this.updateComplete.then(() => {
   this.scrollToBottom();
   this.focusInput();
  });
 }

 override closeDrawer(): void {
  super.closeDrawer();
  try { localStorage.setItem(STORAGE_KEY, 'false'); } catch { /* */ }
  void this.updateComplete.then(() => {
   const fab = this.shadowRoot?.querySelector<HTMLElement>('.fab');
   if (fab && !fab.hidden) {
    fab.focus();
   }
  });
 }

 setAmbientVisible(visible: boolean): void {
  this._fabVisible = visible;
 }

 private _getComposerInput(): HTMLElement | null {
  return this.shadowRoot?.querySelector<HTMLElement>('.composer-input') ?? null;
 }

 private _getComposerText(): string {
  const el = this._getComposerInput();
  if (!el) return '';
  return (el.innerText ?? el.textContent ?? '').replaceAll('\u00A0', ' ');
 }

 private _setComposerText(text: string): void {
  const el = this._getComposerInput();
  if (!el) return;
  el.textContent = text;
  this._hasDraftText = text.trim() !== '';
 }

 private _handleKeydown(e: KeyboardEvent) {
  if (!this._chatAvailable) return;
  if (e.key === 'Enter' && !e.shiftKey) {
   e.preventDefault();
   void this.sendMessage();
  }
 }

 private _handleBeforeInput(e: InputEvent) {
  if (!this._chatAvailable) {
   e.preventDefault();
   return;
  }
  const files = extractClipboardFiles(e.dataTransfer);
  if (files.length > 0) {
   e.preventDefault();
   void this._uploadFiles(files);
  }
 }

 private _handleComposerInput() {
  const el = this._getComposerInput();
  if (!el) return;

  // Android IMEs (e.g. Gboard) may insert an <img src="data:image/..."> node
  // directly into contenteditable instead of populating ClipboardEvent.files.
  const embeddedImages = Array.from(el.querySelectorAll('img'));
  if (embeddedImages.length > 0) {
   const extracted: File[] = [];
   for (const img of embeddedImages) {
    const src = img.getAttribute('src') ?? '';
    const file = dataUrlToFile(src);
    if (file) {
     extracted.push(file);
    }
    img.remove();
   }
   if (extracted.length > 0) {
    void this._uploadFiles(extracted);
   }
  }

  let text = this._getComposerText();
  if (text.length > MAX_INPUT_LENGTH) {
   text = text.slice(0, MAX_INPUT_LENGTH);
   el.textContent = text;
   placeCaretAtEnd(el, this.shadowRoot);
  }
  if (text.trim() === '') {
   this._hasDraftText = false;
   if (text === '' && el.innerHTML !== '') {
    el.innerHTML = '';
   }
  } else {
   this._hasDraftText = true;
  }
 }

 private _focusTextarea(e: Event) {
  if (e.target instanceof HTMLButtonElement) return; // Don't steal focus from send button
  if (e.target instanceof HTMLInputElement) return; // Don't steal focus from file inputs
  this.focusInput();
 }

 private _handleSendClick() {
  void this.sendMessage();
 }

 /**
  * "Make an app out of this page" — pre-fills the input with an
  * unambiguous page app-app ask: the app is FOR this page's content and
  * should render attached above the existing prose (composition keeps
  * the content; nothing is deleted). The chatPreamble +
  * help-page apps-lang teach the placement rules for less specific asks
  * ("make me a pomodoro" → new page + link).
  */
 private _handleMakeAppSuggestion() {
  if (!this._getComposerInput()) return;
  this._setComposerText(`Make an app for this page ("${this.page || 'this page'}") — attach it above this page's existing content; keep the page's prose.`);
  void this.sendMessage();
 }

  private async _handleStopClick() {
   try {
    await this.aguiClient.cancelThread(this.page);
    this.waitingForAssistant = false;
    this.turnActive = false;
    this.pendingPermission = null;
    this.lastTurnOutcome = 'cancelled';
   } catch (err) {
    this.error = err instanceof Error ? err : new Error(String(err));
   }
  }

  private _handleAgentsLoaded(e: CustomEvent<AgentsLoadedEventDetail>): void {
   this._hasRegisteredAgents = (e.detail?.count ?? 0) > 0;
  }

  private _handleAgentSelected(): void {
   void this.pollChatStatus();
  }

  private _dismissRunOutcome(): void {
   this.lastTurnOutcome = '';
  }

  private _renderRunOutcomeBanner() {
   if (this.turnActive) return nothing;
   if (this.lastTurnOutcome !== 'cancelled' && this.lastTurnOutcome !== 'error') {
    return nothing;
   }
   const isCancelled = this.lastTurnOutcome === 'cancelled';
   const label = isCancelled ? '⏹ Run cancelled' : '⚠️ Run ended with an error';
   return html`
      <div class="run-outcome-banner ${this.lastTurnOutcome}" role="status">
        <span>${label}</span>
        <button
          class="run-outcome-dismiss"
          @click=${this._dismissRunOutcome}
          aria-label="Dismiss run status"
        >×</button>
      </div>
    `;
  }

 private async _handleClearClick() {
  try {
   await this.aguiClient.clearThread(this.page);
   this.clearVisibleChat();
  } catch (err) {
   this.error = err instanceof Error ? err : new Error(String(err));
  }
 }

 private _handleScroll(e: Event) {
  if (!(e.target instanceof HTMLElement)) return;
  const container = e.target;
  const threshold = 50;
  this.userHasScrolled =
   container.scrollTop + container.clientHeight < container.scrollHeight - threshold;
 }

 private _handleScrollToMessage(e: CustomEvent<ScrollToMessageEventDetail>) {
  const target = this.shadowRoot?.querySelector(
   `chat-message-bubble[message-id="${CSS.escape(e.detail.messageId)}"]`,
  );
  if (target) {
   target.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }
 }

 private _renderPermissionPrompt() {
  if (!this.pendingPermission) return nothing;
  const { title, description, options } = this.pendingPermission;
  return html`
      <div class="permission-prompt">
        <div class="permission-title">🔐 Permission requested</div>
        <div class="permission-description">${title}: ${description}</div>
        <div class="permission-options">
          ${options.map(
   (opt) => html`
              <button
                class="permission-btn"
                @click=${() => this._respondToPermission(opt.optionId)}
                title=${opt.description}
              >
                ${opt.label}
              </button>
            `,
  )}
          <button class="permission-btn cancel" @click=${() => this._respondToPermission('')}>
            Deny
          </button>
        </div>
      </div>
    `;
 }

 private setPermissionFromInterrupt(interrupt: AGUIInterrupt): void {
  this.pendingPermission = {
   requestId: interrupt.id,
   title: interrupt.reason || 'Permission requested',
   description: interrupt.message || '',
   options: (interrupt.options ?? []).map((opt) => ({
    optionId: opt.optionId,
    label: opt.label,
    description: opt.description ?? '',
   })),
  };
 }

 private async _respondToPermission(optionId: string): Promise<void> {
  if (!this.pendingPermission) return;
  const requestId = this.pendingPermission.requestId;
  this.pendingPermission = null;

  try {
   await this.aguiClient.resumeInterrupt(this.page, requestId, optionId || 'cancelled');
  } catch (err) {
   this.error = err instanceof Error ? err : new Error(String(err));
  }
 }

 // ─────────────────────────────── Attachment handling ───────────────────────

 private _toggleAttachMenu(e: Event) {
  e.stopPropagation();
  this._attachMenuOpen = !this._attachMenuOpen;
 }

 private _closeAttachMenu() {
  this._attachMenuOpen = false;
 }

 private _handleMenuUploadFile(e: Event) {
  e.stopPropagation();
  this._closeAttachMenu();
  const input = this.shadowRoot?.querySelector<HTMLInputElement>('.attach-input-file');
  input?.click();
 }

 private _handleMenuUploadImage(e: Event) {
  e.stopPropagation();
  this._closeAttachMenu();
  const input = this.shadowRoot?.querySelector<HTMLInputElement>('.attach-input-image');
  input?.click();
 }

 private _handleMenuCamera(e: Event) {
  e.stopPropagation();
  this._closeAttachMenu();
  const input = this.shadowRoot?.querySelector<HTMLInputElement>('.attach-input-camera');
  input?.click();
 }

 private _supportsClipboardRead(): boolean {
  return typeof navigator !== 'undefined' && typeof navigator.clipboard?.read === 'function';
 }

 private async _handleMenuPasteClipboard(e: Event) {
  e.stopPropagation();
  this._closeAttachMenu();
  if (!this._supportsClipboardRead()) return;

  this._attachUploadError = null;
  try {
   const clipboardItems = await navigator.clipboard.read();
   const files: File[] = [];
   for (const item of clipboardItems) {
    const imageType = item.types.find((t) => t.startsWith('image/'));
    if (imageType) {
     // eslint-disable-next-line no-await-in-loop -- clipboard items are read sequentially
     const blob = await item.getType(imageType);
     files.push(new File([blob], '', { type: imageType }));
    }
   }
   if (files.length === 0) {
    this._attachUploadError = 'No image found on clipboard';
    return;
   }
   await this._uploadFiles(files);
  } catch (err) {
   this._attachUploadError = err instanceof Error ? err.message : 'Unable to read clipboard';
  }
 }

 private _handleFileInputChange(e: Event) {
  if (!(e.target instanceof HTMLInputElement)) return;
  const files = e.target.files;
  if (!files || files.length === 0) return;
  void this._uploadFiles(Array.from(files));
  // Reset so the same file can be re-selected if removed
  e.target.value = '';
 }

 private _handlePaste(e: ClipboardEvent) {
  if (e.defaultPrevented || !this._chatAvailable) return;

  const files = extractClipboardFiles(e.clipboardData);
  if (files.length > 0) {
   e.preventDefault();
   void this._uploadFiles(files);
   return;
  }

  // Fallback for clipboards that place an inline data:image/... <img> in text/html
  const htmlData = e.clipboardData?.getData?.('text/html') ?? '';
  if (htmlData) {
   const htmlImages = extractDataUrlImagesFromHtml(htmlData);
   if (htmlImages.length > 0) {
    e.preventDefault();
    void this._uploadFiles(htmlImages);
    return;
   }
  }

  // Strip rich HTML formatting when pasting plain text into the contenteditable composer
  const composerInput = this._getComposerInput();
  if (composerInput && e.target instanceof Node && composerInput.contains(e.target)) {
   const plainText = e.clipboardData?.getData?.('text/plain') ?? '';
   if (plainText) {
    e.preventDefault();
    const currentLen = this._getComposerText().length;
    const remaining = Math.max(0, MAX_INPUT_LENGTH - currentLen);
    if (remaining > 0) {
     insertPlainTextAtCaret(composerInput, plainText.slice(0, remaining), this.shadowRoot);
     this._hasDraftText = this._getComposerText().trim() !== '';
    }
   }
  }
 }

 private _handleDragOver(e: DragEvent) {
  e.preventDefault();
  if (!this._dragOver) {
   this._dragOver = true;
  }
 }

 private _handleDragLeave(e: DragEvent) {
  // Only clear drag-over when leaving the composer entirely (not a child)
  const related = e.relatedTarget;
  const composer = this.shadowRoot?.querySelector('.composer');
  if (composer && related instanceof Node && composer.contains(related)) return;
  this._dragOver = false;
 }

 private _handleDrop(e: DragEvent) {
  e.preventDefault();
  this._dragOver = false;

  const files = e.dataTransfer?.files;
  if (!files || files.length === 0) return;
  void this._uploadFiles(Array.from(files));
 }

 private async _uploadFiles(files: File[]) {
  this._attachUploadError = null;
  this._uploadingCount += files.length;
  const results: ChatAttachment[] = [];

  try {
   for (const file of files) {
    try {
     // eslint-disable-next-line no-await-in-loop -- sequential uploads provide per-file error recovery; parallelising would change behaviour
     const attachment = await uploadChatAttachment(file);
     results.push(attachment);
    } catch (err) {
     this._attachUploadError = err instanceof Error ? err.message : 'Upload failed';
     // Continue with successfully uploaded files
    }
   }
  } finally {
   this._uploadingCount = Math.max(0, this._uploadingCount - files.length);
  }

  if (results.length > 0) {
   this._pendingAttachments = [...this._pendingAttachments, ...results];
  }
 }

 private _removeAttachment(index: number) {
  const removed = this._pendingAttachments[index];
  if (removed) {
   revokePreviews([removed]);
  }
  this._pendingAttachments = this._pendingAttachments.filter((_, i) => i !== index);
 }

 // ──────────────────────────────── Send message ──────────────────────────────

 private _buildMessageContent(textContent: string, attachments: ChatAttachment[]): string {
  const attachmentMarkdown = buildAttachmentMarkdown(attachments);
  if (attachmentMarkdown) {
   return textContent ? `${textContent}\n\n${attachmentMarkdown}` : attachmentMarkdown;
  }
  return textContent;
 }

 private async sendMessage() {
  const composerInput = this._getComposerInput();
  if (!composerInput) return;

  const textContent = this._getComposerText().trim();
  const attachments = this._pendingAttachments;

  if (!textContent && attachments.length === 0) return;

  const content = this._buildMessageContent(textContent, attachments);

  if (!content) return;

  composerInput.innerHTML = '';
  this._hasDraftText = false;
  const sentAttachments = this._pendingAttachments;
  this._pendingAttachments = [];
  this._attachUploadError = null;
  this.waitingForAssistant = true;
  this.turnActive = true;

  try {
   await this.aguiClient.sendMessage(this.page, content);
   revokePreviews(sentAttachments);
   this.pendingMessage = null;
  } catch (err) {
   if (err instanceof AGUIHttpError && err.statusCode === 503) {
    this.pendingMessage = content;
    this._pendingAttachments = sentAttachments;
    this.error = null;
   } else {
    this.error = err instanceof Error ? err : new Error(String(err));
    this._pendingAttachments = sentAttachments;
   }
   this.waitingForAssistant = false;
   this.turnActive = false;
  }

  this.focusInput();
 }

 private handleGlobalKeydown(e: KeyboardEvent): void {
  if (e.ctrlKey && e.code === 'Space') {
   e.preventDefault();
   this.toggleDrawer();
  }
 }

 private handleOpenChatPanelEvent(e: Event): void {
  const detail = e instanceof CustomEvent && isRecord(e.detail) ? e.detail : null;
  const targetPage = typeof detail?.['page'] === 'string' ? detail['page'] : '';
  if (targetPage && this.page && targetPage !== this.page) {
   return;
  }
  e.preventDefault();
  if (!this.drawerOpen) {
   this.openDrawer();
  }
 }

 private async pollChatStatus(): Promise<void> {
  if (!this.page) return;
  const wasConnected = this.agentConnected;
  try {
   const response = await this.aguiClient.getThreadStatus(this.page);
   this.agentConnected = response.connected;
   this.effectiveAgentId = response.agentId ?? '';
   this.effectiveAgentDisplayName = response.agentDisplayName ?? '';

   if (wasConnected !== this.agentConnected) {
    this.refreshAgentSelector();
   }

   if (!wasConnected && response.connected && this.pendingMessage) {
    const content = this.pendingMessage;
    this.pendingMessage = null;
    this.waitingForAssistant = true;
    this.turnActive = true;
    try {
     await this.aguiClient.sendMessage(this.page, content);
    } catch (err) {
     this.pendingMessage = content;
     this.error = err instanceof Error ? err : new Error(String(err));
     this.waitingForAssistant = false;
     this.turnActive = false;
    }
   }

   if (!wasConnected && response.connected && this.drawerOpen) {
    this.focusInput();
   }
  } catch {
   this.agentConnected = false;
   this.effectiveAgentId = '';
   this.effectiveAgentDisplayName = '';
   if (wasConnected !== this.agentConnected) {
    this.refreshAgentSelector();
   }
  }
 }

 private resizePanel(): void {
  const panel = this.shadowRoot?.querySelector<HTMLElement>('.panel');
  if (!panel) return;

  const viewport = window.visualViewport;
  if (!viewport) return;

  // Only apply inline sizing when the visual viewport differs from the window
  // (e.g., mobile keyboard is open). On desktop, let CSS handle layout.
  const keyboardOpen = viewport.height < window.innerHeight * 0.85;
  if (!keyboardOpen) {
   panel.style.removeProperty('height');
   panel.style.removeProperty('top');
   return;
  }

  panel.style.height = `${viewport.height}px`;
  // offsetTop changes are delivered as `scroll` on the visual viewport, and it
  // can return to 0 while the keyboard is still open. Clear the inline top in
  // that case instead of leaving a stale offset behind.
  if (viewport.offsetTop > 0) {
   panel.style.top = `${viewport.offsetTop}px`;
  } else {
   panel.style.removeProperty('top');
  }
 }

 /**
  * Coalesce visual-viewport changes into one sizing pass on the next painted
  * frame. Opening the keyboard delivers a burst of `resize` (height) and
  * `scroll` (offsetTop) events while the panel slides in; measuring every one
  * of them leaves the panel at whichever intermediate frame fired last.
  */
 private handleViewportChange(): void {
  if (!window.visualViewport) return;
  if (this._viewportFrame !== undefined) return;
  this._viewportFrame = requestAnimationFrame(() => {
   this._viewportFrame = undefined;
   if (!this.isConnected) return;
   this.resizePanel();
  });
 }

 private cancelPendingViewportSync(): void {
  if (this._viewportFrame === undefined) return;
  cancelAnimationFrame(this._viewportFrame);
  this._viewportFrame = undefined;
 }

 private handleVisibilityChange(): void {
  if (document.visibilityState !== 'visible') return;

  // Frames are paused while the tab is hidden, so a pending sizing frame may
  // never have run. Drop it and measure again for the restored viewport.
  this.cancelPendingViewportSync();
  this.handleViewportChange();

  if (this.drawerOpen && !this.userHasScrolled) {
   void this.updateComplete.then(() => this.scrollToBottom());
  }

  if (this.page && this._panelEverOpened && this.streamState !== 'connected') {
   void this.startStream();
  }
 }

 private async waitForReconnectDelay(signal: AbortSignal, delayMs: number): Promise<void> {
  if (signal.aborted) return;
  await new Promise<void>((resolve) => {
   const timer = setTimeout(resolve, delayMs);
   signal.addEventListener(
    'abort',
    () => {
     clearTimeout(timer);
     resolve();
    },
    { once: true },
   );
  });
 }

 private async startStream(): Promise<void> {
  this.stopStream();
  this.streamSubscription = new AbortController();
  const signal = this.streamSubscription.signal;
  let reconnectDelayMs = INITIAL_RECONNECT_DELAY_MS;

  while (!signal.aborted) {
   try {
    await this.runStreamIteration(signal, () => { reconnectDelayMs = INITIAL_RECONNECT_DELAY_MS; });
    break; // Stream ended cleanly
   } catch (err) {
    if (isAbortError(err) || signal.aborted) break;
    reconnectDelayMs = await this.prepareStreamReconnect(err, signal, reconnectDelayMs); // NOSONAR — intentional sequential back-off delay; parallelising would race reconnect attempts
   }
  }

  if (this.streamState !== 'disconnected') {
   this.streamState = 'disconnected';
  }
 }

 private async runStreamIteration(
  signal: AbortSignal,
  onResetDelay: () => void,
 ): Promise<void> {
  this.streamState = 'connected';
  this.error = null;

  for await (const event of this.aguiClient.subscribeThreadEvents(this.page, signal)) {
   await this.handleAGUIEvent(event);
   onResetDelay();
  }
 }

 private async prepareStreamReconnect(
  err: unknown,
  signal: AbortSignal,
  reconnectDelayMs: number,
 ): Promise<number> {
  this.streamState = 'reconnecting';
  this.error = err instanceof Error ? err : new Error(String(err));
  const jitteredDelayMs = this.aguiClient.jitteredReconnectDelayMs(reconnectDelayMs);
  await this.waitForReconnectDelay(signal, jitteredDelayMs);
  return this.aguiClient.nextReconnectDelayMs(reconnectDelayMs, MAX_RECONNECT_DELAY_MS);
 }

 private stopStream(): void {
  if (this.streamSubscription) {
   this.streamSubscription.abort();
   this.streamSubscription = undefined;
   this.streamState = 'disconnected';
  }
 }

 private clearMarkdownTimers(): void {
  for (const timer of this.markdownTimersByMsgId.values()) {
   clearTimeout(timer);
  }
  this.markdownTimersByMsgId.clear();
 }

 private async handleAGUIEvent(event: AGUIEvent): Promise<void> {
  switch (event.type) {
   case 'MESSAGES_SNAPSHOT':
    await this.applyMessagesSnapshot(event);
    break;
   case 'RUN_STARTED':
    this.turnActive = true;
    this.waitingForAssistant = true;
    this.lastTurnOutcome = '';
    this.error = null;
    break;
   case 'RUN_FINISHED':
    await this.handleRunFinished(event.status ?? 'success', event.interrupts);
    break;
   case 'RUN_ERROR':
    this.waitingForAssistant = false;
    this.turnActive = false;
    this.pendingPermission = null;
    this.lastTurnOutcome = 'error';
    this.error = new Error(event.message || 'Agent turn failed');
    break;
   case 'TEXT_MESSAGE_START':
    this.handleTextMessageStart(event);
    break;
   case 'TEXT_MESSAGE_CONTENT':
   case 'TEXT_MESSAGE_CHUNK':
    await this.handleTextMessageDelta(event.messageId, event.delta);
    break;
   case 'TEXT_MESSAGE_END':
    await this.flushMessageMarkdown(event.messageId);
    break;
   case 'REASONING_START':
   case 'REASONING_MESSAGE_START':
    this.ensureAssistantMessage(event.messageId);
    this.waitingForAssistant = false;
    break;
   case 'REASONING_MESSAGE_CONTENT':
   case 'REASONING_MESSAGE_CHUNK':
    await this.handleReasoningDelta(event.messageId, event.delta);
    break;
   case 'TOOL_CALL_START':
    await this.handleToolCallStart(event);
    break;
   case 'TOOL_CALL_ARGS':
    this.handleToolCallArgs(event.toolCallId, event.delta);
    break;
   case 'TOOL_CALL_RESULT':
    await this.handleToolCallResult(event);
    break;
   case 'ACTIVITY_SNAPSHOT':
    this.handleActivitySnapshot(event);
    break;
   case 'CUSTOM':
    this.handleCustomEvent(event);
    break;
   default:
    break;
  }
 }

 private async handleRunFinished(status: string, interrupts?: AGUIInterrupt[]): Promise<void> {
  if (this.activeAssistantMsgId) {
   await this.flushMessageMarkdown(this.activeAssistantMsgId);
  }
  this.waitingForAssistant = false;

  if (status === 'interrupt' && interrupts && interrupts.length > 0) {
   this.turnActive = true;
   this.setPermissionFromInterrupt(interrupts[0]!);
   return;
  }

  this.turnActive = false;
  this.pendingPermission = null;
  this.lastTurnOutcome = normalizeTurnOutcome(status);
 }

 private async applyMessagesSnapshot(event: AGUIMessagesSnapshotEvent): Promise<void> {
  this.clearMarkdownTimers();
  this.messagesById.clear();
  this.toolCallToMessageId.clear();

  const nextMessages: ChatMessageState[] = await Promise.all(
   event.messages.map((snap) => this.snapshotToMessageState(snap)),
  );

  for (const msg of nextMessages) {
   this.messagesById.set(msg.id, msg);
   for (const tc of msg.toolCalls) {
    this.toolCallToMessageId.set(tc.toolCallId, msg.id);
   }
   if (msg.sender === 'assistant') {
    this.activeAssistantMsgId = msg.id;
   }
  }

  this.messages = nextMessages;
  await this.updateComplete;
  if (!this.userHasScrolled) {
   this.scrollToBottom();
  }
 }

 private async snapshotToMessageState(snap: AGUISnapshotMessage): Promise<ChatMessageState> {
  const role = normalizeRole(snap.role);
  const systemEvent = Boolean(snap.systemEvent);
  const content = systemEvent
   ? formatAgentSwitchText(snap.agentId || snap.content, snap.agentDisplayName || '', snap.name || '')
   : snap.content;

  let renderedHtml = '';
  const visibleContent = content.replaceAll('\u200B', '').trim();
  if (role === 'assistant' && !systemEvent && visibleContent !== '') {
   try {
    renderedHtml = await this.markdownRenderer.renderMarkdown(content, this.page);
   } catch {
    // Fall back to raw content on render failure
   }
  }

  const bufferedToolCalls = this.pendingToolCallsByMsgId.get(snap.id) ?? [];
  this.pendingToolCallsByMsgId.delete(snap.id);
  const bufferedPlan = this.pendingPlansByMsgId.get(snap.id) ?? [];
  this.pendingPlansByMsgId.delete(snap.id);
  const bufferedMemories = this.pendingInjectedMemoriesByMsgId.get(snap.id) ?? null;
  this.pendingInjectedMemoriesByMsgId.delete(snap.id);

  let toolCalls: ToolCallState[] = (snap.toolCalls ?? []).map((tc) => ({
   toolCallId: tc.id,
   title: tc.function?.name || tc.id,
   status: tc.status || 'completed',
   kind: tc.kind || '',
   detail: tc.detail || '',
   ...(tc.function?.arguments ? { arguments: tc.function.arguments } : {}),
   ...(tc.result ? { result: tc.result } : {}),
   ...(tc.errorMessage ? { errorMessage: tc.errorMessage } : {}),
   startedAtMs: tc.startedAtMs ?? 0,
   completedAtMs: tc.completedAtMs ?? null,
  }));
  for (const buffered of bufferedToolCalls) {
   toolCalls = this.upsertToolCallList(toolCalls, buffered);
  }

  const fallbackSenderName = role === 'assistant' && !systemEvent ? this.persona : '';
  return {
   id: snap.id,
   sender: role,
   content,
   reasoning: snap.reasoning ?? '',
   renderedHtml,
   timestamp: snap.timestamp ? new Date(snap.timestamp) : new Date(),
   senderName: systemEvent ? '' : (snap.name || fallbackSenderName),
   agentDisplayName: systemEvent ? '' : (snap.agentDisplayName ?? ''),
   systemEvent,
   replyToId: snap.replyToId ?? '',
   edited: Boolean(snap.edited),
   toolCalls,
   plan: bufferedPlan,
   injectedMemories: bufferedMemories,
  };
 }

 private handleTextMessageStart(event: AGUITextMessageStartEvent): void {
  const role = normalizeRole(event.role);
  if (role === 'assistant') {
   this.waitingForAssistant = false;
   this.activeAssistantMsgId = event.messageId;
  }

  const existing = this.messagesById.get(event.messageId);
  if (existing) {
   if (event.agentDisplayName) existing.agentDisplayName = event.agentDisplayName;
   if (event.replyToId) existing.replyToId = event.replyToId;
   if (event.name) existing.senderName = event.name;
   this.messages = [...this.messages];
   return;
  }

  const msg = this.createAndRegisterMessage(
   event.messageId,
   role,
   event.name || (role === 'assistant' ? this.persona : ''),
   event.agentDisplayName ?? '',
   event.replyToId ?? '',
   event.timestamp,
  );
  if (msg.sender === 'user') {
   void this.updateComplete.then(() => {
    if (!this.userHasScrolled) this.scrollToBottom();
   });
  }
 }

 private ensureAssistantMessage(messageId: string): ChatMessageState {
  const existing = this.messagesById.get(messageId);
  if (existing) {
   this.activeAssistantMsgId = messageId;
   return existing;
  }
  this.activeAssistantMsgId = messageId;
  return this.createAndRegisterMessage(
   messageId,
   'assistant',
   this.persona,
   this.effectiveAgentDisplayName,
   '',
  );
 }

 private createAndRegisterMessage(
  id: string,
  sender: ChatMessageRole,
  senderName: string,
  agentDisplayName: string,
  replyToId: string,
  timestampMs?: number,
 ): ChatMessageState {
  const bufferedToolCalls = this.pendingToolCallsByMsgId.get(id) ?? [];
  this.pendingToolCallsByMsgId.delete(id);
  const bufferedPlan = this.pendingPlansByMsgId.get(id) ?? [];
  this.pendingPlansByMsgId.delete(id);
  const bufferedMemories = this.pendingInjectedMemoriesByMsgId.get(id) ?? null;
  this.pendingInjectedMemoriesByMsgId.delete(id);

  const msgState: ChatMessageState = {
   id,
   sender,
   content: '',
   reasoning: '',
   renderedHtml: '',
   timestamp: timestampMs ? new Date(timestampMs) : new Date(),
   senderName,
   agentDisplayName,
   systemEvent: false,
   replyToId,
   edited: false,
   toolCalls: bufferedToolCalls,
   plan: bufferedPlan,
   injectedMemories: bufferedMemories,
  };
  this.messagesById.set(id, msgState);
  for (const tc of bufferedToolCalls) {
   this.toolCallToMessageId.set(tc.toolCallId, id);
  }
  this.messages = [...this.messages, msgState];
  return msgState;
 }

 private async handleTextMessageDelta(messageId: string, delta: string): Promise<void> {
  if (!delta) return;
  let msg = this.messagesById.get(messageId);
  if (!msg) {
   msg = this.ensureAssistantMessage(messageId);
   this.waitingForAssistant = false;
  }
  msg.content += delta;
  this.messages = [...this.messages];

  if (msg.sender === 'assistant') {
   this.scheduleMessageMarkdownRender(messageId);
  }

  if (!this.userHasScrolled) {
   await this.updateComplete;
   this.scrollToBottom();
  }
 }

 private scheduleMessageMarkdownRender(messageId: string): void {
  if (this.markdownTimersByMsgId.has(messageId)) return;
  const timer = setTimeout(() => {
   this.markdownTimersByMsgId.delete(messageId);
   void this.flushMessageMarkdown(messageId);
  }, STREAM_MARKDOWN_DEBOUNCE_MS);
  this.markdownTimersByMsgId.set(messageId, timer);
 }

 private async flushMessageMarkdown(messageId: string): Promise<void> {
  const pendingTimer = this.markdownTimersByMsgId.get(messageId);
  if (pendingTimer !== undefined) {
   clearTimeout(pendingTimer);
   this.markdownTimersByMsgId.delete(messageId);
  }

  const msg = this.messagesById.get(messageId);
  if (!msg || msg.sender !== 'assistant') return;

  const contentSnapshot = msg.content;
  const visibleContent = contentSnapshot.replaceAll('\u200B', '').trim();
  if (visibleContent === '') return;

  try {
   const renderedHtml = await this.markdownRenderer.renderMarkdown(contentSnapshot, this.page);
   const current = this.messagesById.get(messageId);
   if (!current) return;
   current.renderedHtml = renderedHtml;
   this.messages = [...this.messages];
   if (!this.userHasScrolled) {
    await this.updateComplete;
    this.scrollToBottom();
   }
  } catch {
   // Fall back to raw content on render failure
  }
 }

 private async handleReasoningDelta(messageId: string, delta: string): Promise<void> {
  if (!delta) return;
  const msg = this.ensureAssistantMessage(messageId);
  this.waitingForAssistant = false;
  msg.reasoning += delta;
  this.messages = [...this.messages];

  if (!this.userHasScrolled) {
   await this.updateComplete;
   this.scrollToBottom();
  }
 }

 private async handleToolCallStart(event: AGUIToolCallStartEvent): Promise<void> {
  const messageId = event.parentMessageId || this.activeAssistantMsgId;
  if (!messageId) return;
  this.ensureAssistantMessage(messageId);
  this.waitingForAssistant = false;
  this.toolCallToMessageId.set(event.toolCallId, messageId);
  await this.updateToolCall(
   messageId,
   event.toolCallId,
   event.toolCallName,
   'running',
   '',
   '',
   '',
   '',
   '',
   event.timestamp || Date.now(),
  );
 }

 private handleToolCallArgs(toolCallId: string, delta: string): void {
  if (!delta) return;
  const messageId = this.toolCallToMessageId.get(toolCallId);
  if (!messageId) return;
  const msg = this.messagesById.get(messageId);
  if (!msg) return;
  const existing = msg.toolCalls.find((tc) => tc.toolCallId === toolCallId);
  if (!existing) return;
  existing.arguments = (existing.arguments ?? '') + delta;
  msg.toolCalls = [...msg.toolCalls];
  this.messages = [...this.messages];
 }

 private async handleToolCallResult(event: AGUIToolCallResultEvent): Promise<void> {
  const messageId = event.messageId || this.toolCallToMessageId.get(event.toolCallId) || this.activeAssistantMsgId;
  if (!messageId) return;
  const status = event.isError ? 'failed' : 'completed';
  await this.updateToolCall(
   messageId,
   event.toolCallId,
   '',
   status,
   '',
   '',
   '',
   event.isError ? '' : event.content,
   event.isError ? event.content : '',
   0,
   event.timestamp || Date.now(),
  );
 }

 private handleActivitySnapshot(event: AGUIActivitySnapshotEvent): void {
  if (event.activityType === 'memories_injected') {
   const parsed = parseInjectedMemoriesActivity(event.content);
   if (parsed) {
    this.ensureAssistantMessage(event.messageId);
    this.updateInjectedMemories(event.messageId, parsed);
   }
   return;
  }
  if (event.activityType === 'PLAN') {
   const entries = parsePlanActivity(event.content);
   if (entries) {
    this.updatePlan(event.messageId, entries);
   }
  }
 }

 private handleCustomEvent(event: AGUICustomEvent): void {
  if (event.name === 'chat_cleared') {
   this.clearVisibleChat();
   return;
  }
  if (event.name === 'interrupt_resolved') {
   const val = isRecord(event.value) ? event.value : null;
   const resolvedId = typeof val?.['interruptId'] === 'string' ? val['interruptId'] : '';
   if (!resolvedId || this.pendingPermission?.requestId === resolvedId) {
    this.pendingPermission = null;
   }
   return;
  }
  if (event.name === 'agent_changed') {
   const val = isRecord(event.value) ? event.value : {};
   const agentId = typeof val['agentId'] === 'string' ? val['agentId'] : '';
   const agentDisplayName = typeof val['agentDisplayName'] === 'string' ? val['agentDisplayName'] : '';
   const switchedBy = typeof val['switchedBy'] === 'string' ? val['switchedBy'] : '';
   this.handleAgentChanged(agentId, agentDisplayName, switchedBy);
  }
 }

 private handleAgentChanged(agentId: string, agentDisplayName: string, switchedBy: string): void {
  const text = formatAgentSwitchText(agentId, agentDisplayName, switchedBy);
  this.messages = [
   ...this.messages,
   {
    id: `agent-change-${crypto.randomUUID()}`,
    sender: 'system',
    content: text,
    reasoning: '',
    renderedHtml: '',
    timestamp: new Date(),
    senderName: '',
    agentDisplayName: '',
    systemEvent: true,
    replyToId: '',
    edited: false,
    toolCalls: [],
    plan: [],
    injectedMemories: null,
   },
  ];
  this.effectiveAgentId = agentId;
  this.effectiveAgentDisplayName = agentDisplayName;
  this.refreshAgentSelector();
 }

 private refreshAgentSelector(): void {
  const selector = this.shadowRoot?.querySelector<AgentSelector>('agent-selector');
  selector?.refresh();
 }

 private clearVisibleChat(): void {
  this.clearMarkdownTimers();
  this.messages = [];
  this.messagesById.clear();
  this.toolCallToMessageId.clear();
  this.pendingToolCallsByMsgId.clear();
  this.pendingPlansByMsgId.clear();
  this.pendingInjectedMemoriesByMsgId.clear();
  this.activeAssistantMsgId = '';
  this.waitingForAssistant = false;
  this.turnActive = false;
  this.lastTurnOutcome = '';
  this.pendingPermission = null;
  this.pendingMessage = null;
 }

 private upsertToolCallList(list: ToolCallState[], incoming: ToolCallState): ToolCallState[] {
  const isTerminal = incoming.status === 'completed' || incoming.status === 'failed';
  const existing = list.find((tc) => tc.toolCallId === incoming.toolCallId);
  if (existing) {
   existing.title = incoming.title || existing.title;
   existing.status = incoming.status || existing.status;
   existing.kind = incoming.kind || existing.kind;
   existing.detail = incoming.detail || existing.detail;
   if (incoming.arguments) existing.arguments = incoming.arguments;
   if (incoming.result) existing.result = incoming.result;
   if (incoming.errorMessage) existing.errorMessage = incoming.errorMessage;
   if (incoming.startedAtMs > 0 && existing.startedAtMs === 0) {
    existing.startedAtMs = incoming.startedAtMs;
   }
   if (isTerminal && existing.completedAtMs === null) {
    existing.completedAtMs = incoming.completedAtMs ?? Date.now();
   }
   return [...list];
  }
  return [...list, incoming];
 }

 private async updateToolCall(
  messageId: string,
  toolCallId: string,
  title: string,
  status: string,
  kind = '',
  detail = '',
  toolArgs = '',
  result = '',
  errorMessage = '',
  startedAtMs = Date.now(),
  completedAtMs: number | null = null,
 ): Promise<void> {
  const isTerminal = status === 'completed' || status === 'failed';
  const entry: ToolCallState = {
   toolCallId,
   title,
   status,
   kind,
   detail,
   startedAtMs,
   completedAtMs: isTerminal ? (completedAtMs ?? Date.now()) : null,
  };
  if (toolArgs) entry.arguments = toolArgs;
  if (result) entry.result = result;
  if (errorMessage) entry.errorMessage = errorMessage;

  const msg = this.messagesById.get(messageId);
  if (!msg) {
   const buffered = this.pendingToolCallsByMsgId.get(messageId) ?? [];
   this.pendingToolCallsByMsgId.set(messageId, this.upsertToolCallList(buffered, entry));
   return;
  }

  msg.toolCalls = this.upsertToolCallList(msg.toolCalls, entry);
  this.messages = [...this.messages];

  if (!this.userHasScrolled) {
   await this.updateComplete;
   this.scrollToBottom();
  }
 }

 private updatePlan(messageId: string, entries: PlanEntryState[]): void {
  const msg = this.messagesById.get(messageId);
  if (!msg) {
   this.pendingPlansByMsgId.set(messageId, entries);
   return;
  }
  msg.plan = entries;
  this.messages = [...this.messages];
 }

 private updateInjectedMemories(messageId: string, memories: InjectedMemoriesState): void {
  const msg = this.messagesById.get(messageId);
  if (!msg) {
   this.pendingInjectedMemoriesByMsgId.set(messageId, memories);
   return;
  }
  msg.injectedMemories = memories;
  this.messages = [...this.messages];
 }

 private scrollToBottom(): void {
  const container = this.shadowRoot?.querySelector('.messages-container');
  if (container) {
   container.scrollTop = container.scrollHeight;
  }
 }

 private focusInput(): void {
  const composerInput = this._getComposerInput();
  if (composerInput && this._chatAvailable) {
   composerInput.focus();
  }
 }
}

export function extractClipboardFiles(dt: DataTransfer | null | undefined): File[] {
 if (!dt) return [];
 const files: File[] = [];
 if (dt.items) {
  for (const item of Array.from(dt.items)) {
   if (item.kind === 'file') {
    const file = item.getAsFile();
    if (file) {
     files.push(file);
    }
   }
  }
 }
 if (files.length === 0 && dt.files && dt.files.length > 0) {
  return Array.from(dt.files);
 }
 return files;
}

export function dataUrlToFile(dataUrl: string): File | null {
 const match = /^data:(image\/[a-z0-9.+-]+);base64,([a-z0-9+/=\s]+)$/i.exec(dataUrl.trim());
 if (!match) return null;
 const mimeType = match[1]!.toLowerCase();
 const base64 = match[2]!.replaceAll(/\s+/g, '');
 try {
  const binary = atob(base64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
   bytes[i] = binary.charCodeAt(i);
  }
  return new File([bytes], '', { type: mimeType });
 } catch {
  return null;
 }
}

function extractDataUrlImagesFromHtml(htmlContent: string): File[] {
 const files: File[] = [];
 const prefix = 'data:image/';
 const lower = htmlContent.toLowerCase();
 let searchFrom = 0;

 while (searchFrom < lower.length) {
  const start = lower.indexOf(prefix, searchFrom);
  if (start === -1) break;
  // Data URLs in HTML attributes terminate at quote, whitespace, or tag close.
  let end = start + prefix.length;
  while (end < htmlContent.length) {
   const ch = htmlContent[end];
   if (ch === '"' || ch === "'" || ch === '>' || ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r') {
    break;
   }
   end += 1;
  }
  const candidate = htmlContent.slice(start, end);
  const file = dataUrlToFile(candidate);
  if (file) {
   files.push(file);
  }
  searchFrom = end;
 }

 return files;
}

function getShadowSelection(root: ShadowRoot | null): Selection | null {
 if (root) {
  const getSel: unknown = Reflect.get(root, 'getSelection');
  if (typeof getSel === 'function') {
   const sel: unknown = Reflect.apply(getSel, root, []);
   if (sel instanceof Selection) {
    return sel;
   }
  }
 }
 return window.getSelection();
}

function insertPlainTextAtCaret(target: HTMLElement, text: string, root: ShadowRoot | null): void {
 const selection = getShadowSelection(root);
 if (selection && selection.rangeCount > 0) {
  const range = selection.getRangeAt(0);
  if (target.contains(range.commonAncestorContainer)) {
   range.deleteContents();
   const textNode = document.createTextNode(text);
   range.insertNode(textNode);
   range.setStartAfter(textNode);
   range.collapse(true);
   selection.removeAllRanges();
   selection.addRange(range);
   return;
  }
 }
 target.appendChild(document.createTextNode(text));
}

function placeCaretAtEnd(target: HTMLElement, root: ShadowRoot | null): void {
 const selection = getShadowSelection(root);
 if (!selection) return;
 const range = document.createRange();
 range.selectNodeContents(target);
 range.collapse(false);
 selection.removeAllRanges();
 selection.addRange(range);
}

function isAbortError(err: unknown): boolean {
 return err instanceof Error && err.name === 'AbortError';
}

function normalizeTurnOutcome(outcome: string): TurnOutcome {
 switch (outcome) {
  case 'cancelled':
   return 'cancelled';
  case 'error':
   return 'error';
  case 'success':
   return 'success';
  default:
   return '';
 }
}

function normalizeRole(role: string): ChatMessageRole {
 if (role === 'user') return 'user';
 if (role === 'system') return 'system';
 return 'assistant';
}

function formatAgentSwitchText(agentId: string, agentDisplayName: string, switchedBy: string): string {
 const target = agentDisplayName || agentId;
 return switchedBy ? `${switchedBy} switched the agent to ${target}` : `Agent switched to ${target}`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
 return typeof value === 'object' && value !== null;
}

function parseInjectedMemoriesActivity(content: unknown): InjectedMemoriesState | null {
 if (!isRecord(content)) return null;
 const rawChunks = Array.isArray(content['chunks']) ? content['chunks'] : [];
 const chunks: InjectedMemoryChunkState[] = [];
 for (const item of rawChunks) {
  if (!isRecord(item)) continue;
  const headingPath = Array.isArray(item['headingPath'])
   ? item['headingPath'].filter((h): h is string => typeof h === 'string')
   : [];
  chunks.push({
   rank: typeof item['rank'] === 'number' ? item['rank'] : chunks.length + 1,
   identifier: typeof item['identifier'] === 'string' ? item['identifier'] : '',
   title: typeof item['title'] === 'string' ? item['title'] : '',
   score: typeof item['score'] === 'number' ? item['score'] : 0,
   chunkText: typeof item['chunkText'] === 'string' ? item['chunkText'] : '',
   headingPath,
   headingSlug: typeof item['headingSlug'] === 'string' ? item['headingSlug'] : '',
   chunkOrdinal: typeof item['chunkOrdinal'] === 'number' ? item['chunkOrdinal'] : 0,
   chunkCount: typeof item['chunkCount'] === 'number' ? item['chunkCount'] : 0,
  });
 }
 const out: InjectedMemoriesState = {
  query: typeof content['query'] === 'string' ? content['query'] : '',
  chunks,
  isError: Boolean(content['isError']),
  error: typeof content['error'] === 'string' ? content['error'] : '',
 };
 if (typeof content['indexReady'] === 'boolean') {
  out.indexReady = content['indexReady'];
 }
 return out;
}

function parsePlanActivity(content: unknown): PlanEntryState[] | null {
 if (!isRecord(content) || !Array.isArray(content['entries'])) return null;
 const entries: PlanEntryState[] = [];
 for (const item of content['entries']) {
  if (!isRecord(item)) continue;
  entries.push({
   content: typeof item['content'] === 'string' ? item['content'] : '',
   status: typeof item['status'] === 'string' ? item['status'] : 'pending',
   priority: typeof item['priority'] === 'string' ? item['priority'] : '',
  });
 }
 return entries;
}

customElements.define('page-chat-panel', PageChatPanel);
