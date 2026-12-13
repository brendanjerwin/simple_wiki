import { LitElement, html, css, nothing } from 'lit';
import { property, state } from 'lit/decorators.js';
import { createClient, ConnectError, Code, type Client } from '@connectrpc/connect';
import { create } from '@bufbuild/protobuf';
import { getGrpcWebTransport } from './grpc-transport.js';
import {
 ChatService,
 ClearChatRequestSchema,
 GetChatStatusRequestSchema,
 SendChatMessageRequestSchema,
 SubscribeChatRequestSchema,
 CancelAgentPromptRequestSchema,
 RespondToPermissionRequestSchema,
 Sender,
 type ChatMessage,
 type ChatEvent,
 type ChatAgentChanged,
 type ChatPermissionRequest,
 type Reaction,
} from '../gen/api/v1/chat_pb.js';
import {
 AgentMetadataService,
 GetChatContextRequestSchema,
 type ChatContext,
} from '../gen/api/v1/agent_metadata_pb.js';
import { ChatMarkdownRenderer } from './chat-markdown-renderer.js';
import { sharedStyles, colorCSS, typographyCSS, zIndexCSS, forceDarkTokensCSS } from './shared-styles.js';
import { DrawerMixin } from './drawer-mixin.js';
import { registerAmbientCTA, type AmbientCTA } from './drawer-coordinator.js';
import type { ReactionGroup, ScrollToMessageEventDetail } from './chat-message-bubble.js';
import './chat-message-bubble.js';
import './agent-selector.js';
import type { AgentSelector } from './agent-selector.js';
import {
 uploadChatAttachment,
 buildAttachmentMarkdown,
 revokePreviews,
 type ChatAttachment,
} from '../services/chat-attachment-service.js';

const STORAGE_KEY = 'chat-panel-open';
const MAX_INPUT_LENGTH = 2000;
const INITIAL_RECONNECT_DELAY_MS = 1000;
const MAX_RECONNECT_DELAY_MS = 30000;
const STATUS_POLL_INTERVAL_MS = 15000;
const STATUS_POLL_STARTING_MS = 3000;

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

export interface AgentStateSummary {
 lastConversationSummary: string;
 userGoals: string[];
 pendingItems: string[];
 keyContext: string;
}

export type TurnOutcome = '' | 'success' | 'cancelled' | 'error';

export interface BackgroundTaskState {
 toolCallId: string;
 title: string;
 status: string;
 detail: string;
 startedAtMs: number;
}

export interface PlanEntryState {
 content: string;
 status: string;
 priority: string;
}

export interface MemorySearchResultState {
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

export interface MemorySearchCallState {
 toolCallId: string;
 toolName: string;
 query: string;
 results: MemorySearchResultState[];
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
 sender: Sender;
 content: string;
 timestamp: Date;
 renderedHtml: string;
 backgroundTask?: BackgroundTaskState | null;
 senderName: string;
 /** Display name of the agent that produced this message (assistant only). */
 agentDisplayName: string;
 /** True for synthetic system event rows (e.g. agent switches). */
 systemEvent: boolean;
 replyToId: string;
 reactions: ReactionGroup[];
 edited: boolean;
 sequence: bigint;
 toolCalls: ToolCallState[];
 plan: PlanEntryState[];
 memories: MemorySearchCallState[];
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

      .context-toggle-button {
        display: inline-flex;
        align-items: center;
        gap: 4px;
        background: rgba(255, 255, 255, 0.08);
        border: 1px solid var(--color-border-subtle);
        border-radius: 10px;
        color: var(--color-text-muted);
        cursor: pointer;
        font-size: 0.7rem;
        padding: 2px 7px;
      }

      .context-toggle-button:hover,
      .context-toggle-button[aria-expanded="true"] {
        color: var(--color-text-primary);
        border-color: var(--color-border-default);
        background: rgba(255, 255, 255, 0.14);
      }

      .agent-state-drawer {
        padding: 10px 14px;
        border-bottom: 1px solid var(--color-editor-border);
        background: rgba(0, 0, 0, 0.2);
        font-size: 0.75rem;
        color: var(--color-text-primary);
        max-height: 220px;
        overflow-y: auto;
        flex-shrink: 0;
        display: flex;
        flex-direction: column;
        gap: 8px;
      }

      .agent-state-section-title {
        font-size: 0.65rem;
        font-weight: 600;
        text-transform: uppercase;
        letter-spacing: 0.05em;
        color: var(--color-text-muted);
        margin-bottom: 2px;
      }

      .agent-state-list {
        margin: 0;
        padding-left: 16px;
        line-height: 1.4;
      }

      .agent-state-text {
        margin: 0;
        line-height: 1.4;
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
 declare agentState: AgentStateSummary | null;

 @state()
 declare _stateDrawerOpen: boolean;

 @state()
 declare error: Error | null;

 @state()
 declare agentConnected: boolean;

 @state()
 declare poolConnected: boolean;

 @state()
 declare agentStarting: boolean;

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
 private readonly pendingToolCallsByMsgId = new Map<string, ToolCallState[]>();
 private readonly pendingPlansByMsgId = new Map<string, PlanEntryState[]>();
 private readonly pendingMemoriesByMsgId = new Map<string, MemorySearchCallState[]>();
 private streamSubscription: AbortController | undefined;
 private statusPollTimer: ReturnType<typeof setInterval> | undefined;
 private readonly chatClient: Client<typeof ChatService>;
 private readonly agentMetadataClient: Client<typeof AgentMetadataService>;
 private readonly markdownRenderer: ChatMarkdownRenderer;
 private readonly _handleVisibilityChange: () => void;
 private readonly _handleViewportChange: () => void;
 private readonly _handleGlobalKeydown: (e: KeyboardEvent) => void;
 private readonly _handleGlobalClick: () => void;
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
  this.agentState = null;
  this._stateDrawerOpen = false;
  this.error = null;
  this.agentConnected = false;
  this.poolConnected = false;
  this.agentStarting = false;
  this.effectiveAgentId = '';
  this.effectiveAgentDisplayName = '';
  this.pendingPermission = null;
  this._pendingAttachments = [];
  this._attachMenuOpen = false;
  this._attachUploadError = null;
  this._uploadingCount = 0;
  this._dragOver = false;
  this._hasDraftText = false;
  this.chatClient = createClient(ChatService, getGrpcWebTransport());
  this.agentMetadataClient = createClient(AgentMetadataService, getGrpcWebTransport());
  this.markdownRenderer = new ChatMarkdownRenderer();
  this._handleVisibilityChange = this.handleVisibilityChange.bind(this);
  this._handleViewportChange = this.handleViewportChange.bind(this);
  this._handleGlobalKeydown = this.handleGlobalKeydown.bind(this);
  this._handleGlobalClick = this._closeAttachMenu.bind(this);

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
  const viewport = window.visualViewport;
  viewport?.removeEventListener('resize', this._handleViewportChange);
  viewport?.removeEventListener('scroll', this._handleViewportChange);
  this.cancelPendingViewportSync();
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
    // Navigating between pages or setting the page after initial render:
    // reset messages and restart the stream if the panel has ever been opened.
    // On true initial render (oldPage === undefined), openDrawer() handles starting
    // the stream when the panel is restored open; otherwise the stream starts the
    // first time the panel is opened.
    this.stopStream();
    this.messages = [];
    this.messagesById.clear();
    this.pendingToolCallsByMsgId.clear();
    this.pendingPlansByMsgId.clear();
    this.pendingMemoriesByMsgId.clear();
    this.lastTurnOutcome = '';
    this.agentState = null;
    this._stateDrawerOpen = false;
    if (this.page && this._panelEverOpened) {
     void this.startStream();
     void this.loadChatContext();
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
  return this.poolConnected || this.agentConnected;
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
  if (this.agentStarting) {
   return html`<div class="status-banner reconnecting">Starting assistant...</div>`;
  }
  if (!this._chatAvailable) {
   const disconnectedText = this.persona ? this.persona + ' is not connected' : 'Not connected';
   return html`<div class="status-banner disconnected">${disconnectedText}</div>`;
  }
  if (this.poolConnected && !this.agentConnected && !this.agentStarting) {
   return html`<div class="status-banner">Send a message to start</div>`;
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
          <span class="panel-title">${this.persona}</span>
          <agent-selector
            .page=${this.page}
            .effectiveAgentId=${this.effectiveAgentId}
            .effectiveAgentDisplayName=${this.effectiveAgentDisplayName}
          ></agent-selector>
          <div class="panel-actions">
            ${this._hasAgentState()
    ? html`<button
                class="context-toggle-button"
                @click=${this._toggleStateDrawer}
                aria-expanded=${this._stateDrawerOpen ? 'true' : 'false'}
                aria-label="Toggle agent state"
                title="Agent memory and goals for this page"
              >
                <i class="fa-solid fa-brain" aria-hidden="true"></i>
                <span>State</span>
              </button>`
    : nothing}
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

        ${this._renderAgentStateDrawer()}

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
                    .renderedHtml=${msg.renderedHtml}
                    ?edited=${msg.edited}
                    reply-to-id=${msg.replyToId}
                    .reactions=${msg.reactions}
                    .backgroundTask=${msg.backgroundTask}
                    .toolCalls=${msg.toolCalls}
                    .plan=${msg.plan}
                    .memories=${msg.memories}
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
    void this.loadChatContext();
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
    const request = create(CancelAgentPromptRequestSchema, {
     page: this.page,
    });
    await this.chatClient.cancelAgentPrompt(request);
    this.waitingForAssistant = false;
    this.turnActive = false;
    this.lastTurnOutcome = 'cancelled';
   } catch (err) {
    this.error = err instanceof Error ? err : new Error(String(err));
   }
  }

  private _hasAgentState(): boolean {
   const s = this.agentState;
   if (!s) return false;
   return Boolean(
    s.lastConversationSummary ||
    s.keyContext ||
    s.userGoals.length > 0 ||
    s.pendingItems.length > 0,
   );
  }

  private _toggleStateDrawer(): void {
   this._stateDrawerOpen = !this._stateDrawerOpen;
  }

  private _dismissRunOutcome(): void {
   this.lastTurnOutcome = '';
  }

  private _renderAgentStateDrawer() {
   if (!this._stateDrawerOpen || !this._hasAgentState() || !this.agentState) {
    return nothing;
   }
   const s = this.agentState;
   return html`
      <div class="agent-state-drawer" role="region" aria-label="Agent state">
        ${s.userGoals.length > 0
     ? html`<div>
              <div class="agent-state-section-title">Goals</div>
              <ul class="agent-state-list">
                ${s.userGoals.map((goal) => html`<li>${goal}</li>`)}
              </ul>
            </div>`
     : nothing}
        ${s.pendingItems.length > 0
     ? html`<div>
              <div class="agent-state-section-title">Pending</div>
              <ul class="agent-state-list">
                ${s.pendingItems.map((item) => html`<li>${item}</li>`)}
              </ul>
            </div>`
     : nothing}
        ${s.lastConversationSummary
     ? html`<div>
              <div class="agent-state-section-title">Summary</div>
              <p class="agent-state-text">${s.lastConversationSummary}</p>
            </div>`
     : nothing}
        ${s.keyContext
     ? html`<div>
              <div class="agent-state-section-title">Key context</div>
              <p class="agent-state-text">${s.keyContext}</p>
            </div>`
     : nothing}
      </div>
    `;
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

  private async loadChatContext(): Promise<void> {
   if (!this.page) return;
   try {
    const req = create(GetChatContextRequestSchema, { page: this.page });
    const resp = await this.agentMetadataClient.getChatContext(req);
    this.agentState = chatContextToSummary(resp.chatContext);
   } catch {
    // Best-effort: absence of chat context or unavailable RPC leaves the drawer hidden.
   }
  }

 private async _handleClearClick() {
  try {
   const request = create(ClearChatRequestSchema, {
    page: this.page,
   });
   await this.chatClient.clearChat(request);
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

 private setPermissionRequest(request: ChatPermissionRequest): void {
  this.pendingPermission = {
   requestId: request.requestId,
   title: request.title,
   description: request.description,
   options: request.options.map((opt) => ({
    optionId: opt.optionId,
    label: opt.label,
    description: opt.description,
   })),
  };
 }

 private async _respondToPermission(optionId: string): Promise<void> {
  if (!this.pendingPermission) return;
  const requestId = this.pendingPermission.requestId;
  this.pendingPermission = null;

  try {
   const request = create(RespondToPermissionRequestSchema, {
    requestId,
    selectedOptionId: optionId,
   });
   await this.chatClient.respondToPermission(request);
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
   const request = create(SendChatMessageRequestSchema, {
    page: this.page,
    content,
   });
   await this.chatClient.sendMessage(request);
   revokePreviews(sentAttachments);
   this.pendingMessage = null;
  } catch (err) {
   if (err instanceof ConnectError && err.code === Code.Unavailable) {
    // Instance may be starting — queue message for auto-retry
    this.pendingMessage = content;
    // Restore attachments so the user can retry
    this._pendingAttachments = sentAttachments;
    this.error = null;
   } else {
    this.error = err instanceof Error ? err : new Error(String(err));
    // Restore attachments so the user can retry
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

 private async pollChatStatus(): Promise<void> {
  try {
   const request = create(GetChatStatusRequestSchema, {
    page: this.page,
   });
   const response = await this.chatClient.getChatStatus(request);
   const wasConnected = this.agentConnected;
   const wasStarting = this.agentStarting;
   this.agentConnected = response.connected;
   this.poolConnected = response.poolConnected;
   this.agentStarting = response.starting;
   this.effectiveAgentId = response.effectiveAgentId;
   this.effectiveAgentDisplayName = response.effectiveAgentDisplayName;

   // Adjust poll rate based on state
   this.adjustPollRate();

   // If agent just connected and we have a pending message, auto-send it
   if (!wasConnected && response.connected && this.pendingMessage) {
    const content = this.pendingMessage;
    this.pendingMessage = null;
    this.waitingForAssistant = true;
    this.turnActive = true;
    try {
     const sendRequest = create(SendChatMessageRequestSchema, {
      page: this.page,
      content,
     });
     await this.chatClient.sendMessage(sendRequest);
    } catch (err) {
     this.pendingMessage = content;
     this.error = err instanceof Error ? err : new Error(String(err));
     this.waitingForAssistant = false;
     this.turnActive = false;
    }
   }

   // If agent just connected and panel was open, re-focus input
   if (!wasConnected && response.connected && this.drawerOpen) {
    this.focusInput();
   }

   // Clear starting state message when no longer starting
   if (wasStarting && !response.starting) {
    this.error = null;
   }
  } catch {
   this.agentConnected = false;
   this.poolConnected = false;
   this.agentStarting = false;
   this.effectiveAgentId = '';
   this.effectiveAgentDisplayName = '';
  }
 }

 private adjustPollRate(): void {
  const desiredIntervalMs = this.agentStarting ? STATUS_POLL_STARTING_MS : STATUS_POLL_INTERVAL_MS;

  // Only restart the timer if the interval needs to change
  if (this.statusPollTimer) {
   clearInterval(this.statusPollTimer);
  }
  this.statusPollTimer = setInterval(() => this.pollChatStatus(), desiredIntervalMs);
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
  const request = create(SubscribeChatRequestSchema, { page: this.page });
  this.streamState = 'connected';
  this.error = null;

  for await (const event of this.chatClient.subscribeChat(request, { signal })) {
   await this.handleChatEvent(event);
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
  await this.waitForReconnectDelay(signal, reconnectDelayMs);
  return Math.min(reconnectDelayMs * 2, MAX_RECONNECT_DELAY_MS);
 }

 private stopStream(): void {
  if (this.streamSubscription) {
   this.streamSubscription.abort();
   this.streamSubscription = undefined;
   this.streamState = 'disconnected';
  }
 }

 private async handleChatEvent(event: ChatEvent): Promise<void> {
  switch (event.event.case) {
   case 'newMessage':
    await this.addMessage(event.event.value);
    break;
   case 'edit':
    await this.editMessage(event.event.value.messageId, event.event.value.newContent, event.event.value.streaming);
    break;
   case 'toolCall':
    await this.updateToolCall(
     event.event.value.messageId,
     event.event.value.toolCallId,
     event.event.value.title,
     event.event.value.status,
     event.event.value.kind,
     event.event.value.detail,
     event.event.value.arguments,
     event.event.value.result,
     event.event.value.errorMessage,
    );
    break;
   case 'plan':
    this.updatePlan(
     event.event.value.messageId,
     event.event.value.entries.map((e) => ({
      content: e.content,
      status: e.status,
      priority: e.priority,
     })),
    );
    break;
   case 'backgroundTask':
    this.updateBackgroundTask(
     event.event.value.messageId,
     event.event.value.toolCallId,
     event.event.value.title,
     event.event.value.status,
     event.event.value.detail,
     Number(event.event.value.startedAtMs),
    );
    break;
   case 'reaction':
    this.addReaction(
     event.event.value.messageId,
     event.event.value.emoji,
     event.event.value.reactor,
    );
    break;
   case 'permissionRequest':
    this.setPermissionRequest(event.event.value);
    break;
   case 'turnStatus':
    this.turnActive = event.event.value.active;
    if (event.event.value.active) {
     this.lastTurnOutcome = '';
    } else {
     // Turn finished: also clear the first-token "thinking" indicator.
     this.waitingForAssistant = false;
     this.lastTurnOutcome = normalizeTurnOutcome(event.event.value.outcome);
     void this.loadChatContext();
    }
    break;
   case 'chatCleared':
    this.clearVisibleChat();
    break;
   case 'agentChanged':
    this.handleAgentChanged(event.event.value);
    break;
   case 'memories':
    this.updateMemories(
     event.event.value.messageId,
     event.event.value.calls.map((c) => {
      const callState: MemorySearchCallState = {
       toolCallId: c.toolCallId,
       toolName: c.toolName,
       query: c.query,
       results: c.results.map((r) => ({
        rank: r.rank,
        identifier: r.identifier,
        title: r.title,
        score: r.score,
        chunkText: r.chunkText,
        headingPath: [...r.headingPath],
        headingSlug: r.headingSlug,
        chunkOrdinal: r.chunkOrdinal,
        chunkCount: r.chunkCount,
       })),
       isError: c.isError,
       error: c.error,
      };
      if (c.indexReady !== undefined) {
       callState.indexReady = c.indexReady;
      }
      return callState;
     }),
    );
    break;
  }
 }

 private handleAgentChanged(changed: ChatAgentChanged): void {
  const text = changed.switchedBy
   ? `${changed.switchedBy} switched the agent to ${changed.agentDisplayName || changed.agentId}`
   : `Agent switched to ${changed.agentDisplayName || changed.agentId}`;
  this.messages = [
   ...this.messages,
   {
    id: `agent-change-${crypto.randomUUID()}`,
    sender: Sender.SENDER_UNSPECIFIED,
    content: text,
    renderedHtml: '',
    timestamp: new Date(),
    senderName: '',
    agentDisplayName: '',
    systemEvent: true,
    replyToId: '',
    reactions: [],
    edited: false,
    sequence: BigInt(this.messages.length),
    toolCalls: [],
    plan: [],
    memories: [],
   },
  ];
  // Track the new effective agent immediately (the poll will confirm later).
  this.effectiveAgentId = changed.agentId;
  this.effectiveAgentDisplayName = changed.agentDisplayName;
  this.refreshAgentSelector();
 }

 private refreshAgentSelector(): void {
  const selector = this.shadowRoot?.querySelector<AgentSelector>('agent-selector');
  selector?.refresh();
 }

 private clearVisibleChat(): void {
  this.messages = [];
  this.messagesById.clear();
  this.pendingToolCallsByMsgId.clear();
  this.pendingPlansByMsgId.clear();
  this.pendingMemoriesByMsgId.clear();
  this.waitingForAssistant = false;
  this.turnActive = false;
  this.lastTurnOutcome = '';
  this.pendingPermission = null;
  this.pendingMessage = null;
 }

 private async addMessage(msg: ChatMessage): Promise<void> {
  const visibleContent = msg.content.replaceAll('\u200B', '').trim();
  let renderedHtml = '';
  if (msg.sender === Sender.ASSISTANT && visibleContent !== '') {
   try {
    renderedHtml = await this.markdownRenderer.renderMarkdown(msg.content, this.page);
   } catch {
    // Fall back to raw content on render failure
   }
   this.waitingForAssistant = false;
  } else if (msg.sender === Sender.ASSISTANT) {
   this.waitingForAssistant = false;
  }

  const timestamp = msg.timestamp ? new Date(Number(msg.timestamp.seconds) * 1000) : new Date();
  const fallbackSenderName = msg.sender === Sender.ASSISTANT ? this.persona : '';
  const senderName = msg.senderName || fallbackSenderName;

  const bufferedToolCalls = this.pendingToolCallsByMsgId.get(msg.id) ?? [];
  if (bufferedToolCalls.length > 0) {
   this.pendingToolCallsByMsgId.delete(msg.id);
  }
  const bufferedPlan = this.pendingPlansByMsgId.get(msg.id) ?? [];
  if (bufferedPlan.length > 0) {
   this.pendingPlansByMsgId.delete(msg.id);
  }
  const bufferedMemories = this.pendingMemoriesByMsgId.get(msg.id) ?? [];
  if (bufferedMemories.length > 0) {
   this.pendingMemoriesByMsgId.delete(msg.id);
  }

  const existing = this.messagesById.get(msg.id);
  if (existing) {
   // Update in-place for duplicate (replay) messages while preserving
   // already-attached tool calls, plans, and background task state.
   let mergedToolCalls = existing.toolCalls;
   for (const tc of bufferedToolCalls) {
    mergedToolCalls = this.upsertToolCallList(mergedToolCalls, tc);
   }
   Object.assign(existing, {
    sender: msg.sender,
    content: msg.content,
    renderedHtml,
    timestamp,
    senderName,
    agentDisplayName: msg.agentDisplayName,
    replyToId: msg.replyToId,
    reactions: groupReactions(msg.reactions),
    sequence: msg.sequence,
    toolCalls: mergedToolCalls,
    plan: bufferedPlan.length > 0 ? bufferedPlan : existing.plan,
    memories: bufferedMemories.length > 0 ? bufferedMemories : existing.memories,
   });
   this.messages = [...this.messages]; // trigger re-render
  } else {
   const msgState: ChatMessageState = {
    id: msg.id,
    sender: msg.sender,
    content: msg.content,
    renderedHtml,
    timestamp,
    senderName,
    agentDisplayName: msg.agentDisplayName,
    systemEvent: false,
    replyToId: msg.replyToId,
    backgroundTask: null,
    reactions: groupReactions(msg.reactions),
    edited: false,
    sequence: msg.sequence,
    toolCalls: bufferedToolCalls,
    plan: bufferedPlan,
    memories: bufferedMemories,
   };
   this.messagesById.set(msg.id, msgState);
   this.messages = [...this.messages, msgState];
  }

  await this.updateComplete;
  if (!this.userHasScrolled) {
   this.scrollToBottom();
  }
 }

 private async editMessage(messageId: string, newContent: string, streaming = false): Promise<void> {
  const msg = this.messagesById.get(messageId);
  if (!msg) return;

  const visibleContent = newContent.replaceAll('\u200B', '').trim();
  let renderedHtml = '';
  if (msg.sender === Sender.ASSISTANT && visibleContent !== '') {
   try {
    renderedHtml = await this.markdownRenderer.renderMarkdown(newContent, this.page);
   } catch {
    // Fall back to raw content
   }
  }

  // Update both content and renderedHtml before triggering re-render
  // to avoid a race where the template shows raw content (with escaped HTML)
  // before renderedHtml is ready.
  msg.content = newContent;
  msg.renderedHtml = renderedHtml;
  if (!streaming) {
   msg.edited = true;
  }
  this.messages = [...this.messages]; // trigger re-render

  // Auto-scroll during streaming if user hasn't scrolled up
  if (streaming && !this.userHasScrolled) {
   await this.updateComplete;
   this.scrollToBottom();
  }
 }

 private upsertToolCallList(list: ToolCallState[], incoming: ToolCallState): ToolCallState[] {
  const isTerminal = incoming.status === 'completed' || incoming.status === 'failed';
  const existing = list.find((tc) => tc.toolCallId === incoming.toolCallId);
  if (existing) {
   // ACP tool-call updates are partial: preserve earlier non-empty fields.
   existing.title = incoming.title || existing.title;
   existing.status = incoming.status || existing.status;
   existing.kind = incoming.kind || existing.kind;
   existing.detail = incoming.detail || existing.detail;
   if (incoming.arguments) existing.arguments = incoming.arguments;
   if (incoming.result) existing.result = incoming.result;
   if (incoming.errorMessage) existing.errorMessage = incoming.errorMessage;
   if (isTerminal && existing.completedAtMs === null) {
    existing.completedAtMs = Date.now();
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
 ): Promise<void> {
  const isTerminal = status === 'completed' || status === 'failed';
  const entry: ToolCallState = {
   toolCallId,
   title,
   status,
   kind,
   detail,
   startedAtMs: Date.now(),
   completedAtMs: isTerminal ? Date.now() : null,
  };
  if (toolArgs) entry.arguments = toolArgs;
  if (result) entry.result = result;
  if (errorMessage) entry.errorMessage = errorMessage;

  const msg = this.messagesById.get(messageId);
  if (!msg) {
   // Buffer tool calls that arrive while addMessage is still awaiting renderMarkdown.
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

 private updateBackgroundTask(messageId: string, toolCallId: string, title: string, status: string, detail: string, startedAtMs: number): void {
  const msg = this.messagesById.get(messageId);
  if (!msg) return;

  msg.backgroundTask = { toolCallId, title, status, detail, startedAtMs };
  this.messages = [...this.messages];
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

 private updateMemories(messageId: string, calls: MemorySearchCallState[]): void {
  const msg = this.messagesById.get(messageId);
  if (!msg) {
   this.pendingMemoriesByMsgId.set(messageId, calls);
   return;
  }
  msg.memories = calls;
  this.messages = [...this.messages];
 }

 private addReaction(messageId: string, emoji: string, reactor: string): void {
  const msg = this.messagesById.get(messageId);
  if (!msg) return;

  const existing = msg.reactions.find((r) => r.emoji === emoji);
  if (existing) {
   existing.reactors.push(reactor);
   existing.count = existing.reactors.length;
   msg.reactions = [...msg.reactions]; // new reference so Lit detects the change
  } else {
   msg.reactions = [...msg.reactions, { emoji, reactors: [reactor], count: 1 }];
  }
  this.messages = [...this.messages]; // trigger re-render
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

function chatContextToSummary(ctx: ChatContext | undefined): AgentStateSummary | null {
 if (!ctx) return null;
 const summary: AgentStateSummary = {
  lastConversationSummary: ctx.lastConversationSummary,
  userGoals: [...ctx.userGoals],
  pendingItems: [...ctx.pendingItems],
  keyContext: ctx.keyContext,
 };
 if (
  !summary.lastConversationSummary &&
  !summary.keyContext &&
  summary.userGoals.length === 0 &&
  summary.pendingItems.length === 0
 ) {
  return null;
 }
 return summary;
}

function groupReactions(reactions: Reaction[]): ReactionGroup[] {
 const groups = new Map<string, string[]>();
 for (const r of reactions) {
  const existing = groups.get(r.emoji);
  if (existing) {
   existing.push(r.reactor);
  } else {
   groups.set(r.emoji, [r.reactor]);
  }
 }
 return Array.from(groups.entries()).map(([emoji, reactors]) => ({
  emoji,
  reactors,
  count: reactors.length,
 }));
}

customElements.define('page-chat-panel', PageChatPanel);
