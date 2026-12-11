/**
 * WikiPageAppHost — renders an OpenUI Lang page app program for a page.
 *
 * Lifecycle: GetPageApp → parse → render; GetPageAppState hydrates
 * persisted $variables; MergePageAppState flushes the LIVE lang-core store
 * snapshot with state_version_hash CAS (refetch + remerge once on Aborted;
 * per the server contract the page OCC hash excludes wiki.page_app_state,
 * so a successful flush never invalidates the program). WatchArtifact
 * (Connect server streaming) hot-swaps the program without a page reload.
 * Interactive components dispatch `wiki-page-app-action` events, which the
 * host executes (state sets, chat messages, URL opens, query reruns).
 * "Remove the app" clears the page app and reloads plain markdown.
 */
import { html, css, LitElement, nothing, type CSSResultArray, type TemplateResult } from 'lit';
import { property, state } from 'lit/decorators.js';
import { createClient, ConnectError, Code, type Client } from '@connectrpc/connect';
import { create, fromJson, type JsonObject, type JsonValue } from '@bufbuild/protobuf';
import { ValueSchema } from '@bufbuild/protobuf/wkt';
import {
 PageAppService,
 PageAppStateService,
 ClearPageAppRequestSchema,
 DeletePageAppStateRequestSchema,
 GetPageAppRequestSchema,
 GetPageAppStateRequestSchema,
 MergePageAppStateRequestSchema,
 WatchPageAppRequestSchema,
 WatchPageAppResponse_Kind,
 type GetPageAppResponse,
 type WatchPageAppResponse,
} from '../gen/api/v1/page_app_pb.js';
import {
 ChatService,
 SendChatMessageRequestSchema,
} from '../gen/api/v1/chat_pb.js';
import {
 PageHistoryService,
 ListPageVersionsRequestSchema,
} from '../gen/api/v1/history_pb.js';
import {
 SearchService,
 SearchContentRequestSchema,
} from '../gen/api/v1/search_pb.js';
import {
 PageManagementService,
 ReadPageOutlineRequestSchema,
} from '../gen/api/v1/page_management_pb.js';
import {
 Frontmatter as FrontmatterService,
 FrontmatterPatchSchema,
 GetFrontmatterRequestSchema,
 MergeFrontmatterRequestSchema,
 PatchFrontmatterRequestSchema,
 type FrontmatterPatch,
 type PatchFrontmatterRequest,
} from '../gen/api/v1/frontmatter_pb.js';
import {
 MapService,
 ListMapElementsRequestSchema,
} from '../gen/api/v1/map_pb.js';
import {
 ChecklistService,
 ListItemsRequestSchema,
} from '../gen/api/v1/checklist_pb.js';
import {
 SurveyService,
 GetSurveyRequestSchema,
} from '../gen/api/v1/survey_pb.js';
import { getGrpcWebTransport } from './grpc-transport.js';
import { AugmentErrorService } from './augment-error-service.js';
import './error-display.js';
import './confirmation-interlock-button.js';
import {
 PAGE_APP_ACTION_EVENT,
 type PageAppActionEventDetail,
} from '../openui-lang/library.js';
import type { PlanStep } from '../openui-lang/narrow.js';
import {
 generateWikiPageAppRenderer,
 type WikiPageAppRuntime,
} from '../openui-lang/renderer.js';
import { createToolProvider, qualifyToolName } from '../openui-lang/toolProvider.js';
import { ensureAudioUnlocked, playBeepSound } from '../openui-lang/audio.js';
import { copyToClipboard, speakText } from '../openui-lang/effects.js';
import {
 wikiPageAppDesignSystem,
} from '../openui-lang/page-app-design-system.js';
import {
 canonicalizeWatchPageKey,
 isTerminalWatchError,
 sharedPageDataWatchBus,
 WATCH_RETRY_MAX_ATTEMPTS,
 watchBackoffDelayMs,
 type PageDataWatchBus,
} from './page-data-watch-bus.js';

/** Read the page name from a tool args record, defaulting to this page. */
function argPage(args: Record<string, unknown>, fallbackPage: string): string {
 const page = args['page'];
 return typeof page === 'string' && page !== '' ? page : fallbackPage;
}

/** Read a required string tool arg. Programs follow the taught contract
 * (camelCase, matching the proto JSON names); snake_case is accepted as a
 * fallback since it appears in Go-side docs. */
function argString(args: Record<string, unknown>, camel: string, snake?: string): string {
 const direct = args[camel];
 if (typeof direct === 'string' && direct !== '') return direct;
 if (snake !== undefined) {
  const alt = args[snake];
  if (typeof alt === 'string' && alt !== '') return alt;
 }
 return '';
}

function argBoolean(args: Record<string, unknown>, camel: string, snake?: string): boolean {
 const direct = args[camel];
 if (typeof direct === 'boolean') return direct;
 if (snake !== undefined) {
  const alt = args[snake];
  if (typeof alt === 'boolean') return alt;
 }
 return false;
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
 return value != null && typeof value === 'object' && !Array.isArray(value);
}

function toOptionalJsonObject(raw: unknown): JsonObject | undefined {
 return isPlainRecord(raw) ? plainToJsonObject(raw) : undefined;
}

function requireOptionalPlainRecord(raw: Record<string, unknown>, fieldName: string): JsonObject | undefined {
 if (!Object.prototype.hasOwnProperty.call(raw, fieldName) || raw[fieldName] === undefined) {
  return undefined;
 }
 if (!isPlainRecord(raw[fieldName])) {
  throw new Error(`PatchFrontmatter "${fieldName}" must be an object`);
 }
 return plainToJsonObject(raw[fieldName]);
}

function hasShorthandPatchFields(args: Record<string, unknown>): boolean {
 const shorthandKeys = ['path', 'match', 'value', 'merge', 'field', 'matchAll', 'match_all'];
 return shorthandKeys.some((key) => Object.prototype.hasOwnProperty.call(args, key) && args[key] !== undefined);
}

function extractPatchFields(raw: Record<string, unknown>) {
 const match = requireOptionalPlainRecord(raw, 'match');
 const merge = requireOptionalPlainRecord(raw, 'merge');
 const hasValue = Object.prototype.hasOwnProperty.call(raw, 'value') && raw['value'] !== undefined;
 return {
  path: argString(raw, 'path'),
  ...(match !== undefined ? { match } : {}),
  ...(hasValue ? { value: fromJson(ValueSchema, jsonValueToPlain(raw['value'], new Set())) } : {}),
  ...(merge !== undefined ? { merge } : {}),
  field: argString(raw, 'field'),
  matchAll: argBoolean(raw, 'matchAll', 'match_all'),
 };
}

function buildFrontmatterPatch(raw: Record<string, unknown>): FrontmatterPatch {
 return create(FrontmatterPatchSchema, extractPatchFields(raw));
}

/**
 * Build a PatchFrontmatterRequest ALWAYS pinned to `hostPage` (ignoring any
 * `page` key supplied in program args). Rejects malformed non-object `match`,
 * `merge`, or `patches` entries instead of coercing/dropping them.
 */
function buildPatchFrontmatterRequest(hostPage: string, args: Record<string, unknown>): PatchFrontmatterRequest {
 const hasPatches = Object.prototype.hasOwnProperty.call(args, 'patches') && args['patches'] !== undefined;
 if (hasPatches) {
  const rawPatches = args['patches'];
  if (!Array.isArray(rawPatches) || rawPatches.length === 0) {
   throw new Error('PatchFrontmatter "patches" must be a non-empty array');
  }
  if (hasShorthandPatchFields(args)) {
   throw new Error('PatchFrontmatter cannot combine "patches" with shorthand patch fields');
  }
  const patches: FrontmatterPatch[] = [];
  for (let i = 0; i < rawPatches.length; i += 1) {
   const item: unknown = rawPatches[i];
   if (!isPlainRecord(item)) {
    throw new Error(`PatchFrontmatter patches[${i}] must be an object`);
   }
   patches.push(buildFrontmatterPatch(item));
  }
  return create(PatchFrontmatterRequestSchema, {
   page: hostPage,
   patches,
  });
 }
 return create(PatchFrontmatterRequestSchema, {
  page: hostPage,
  ...extractPatchFields(args),
 });
}

/** Resolve which page a read Query() targets so change events invalidate only matching queries. */
function queryTargetPage(toolName: string, args: Record<string, unknown>, hostPage: string): string {
 const qualified = qualifyToolName(toolName);
 if (qualified === 'api_v1_PageAppStateService_GetPageAppState') {
  return hostPage;
 }
 return argPage(args, hostPage);
}

const PAGE_APP_STATE_SYNC_EVENT = 'wiki-page-app-state-sync';

interface PageAppStateSyncDetail {
 page: string;
 snapshot: Record<string, unknown>;
 stateVersionHash: string;
 sourceHost: WikiPageAppHost;
}

function isPageAppStateSyncDetail(value: unknown): value is PageAppStateSyncDetail {
 if (typeof value !== 'object' || value === null) return false;
 return (
  'page' in value && typeof value.page === 'string'
  && 'snapshot' in value && typeof value.snapshot === 'object' && value.snapshot !== null
  && 'stateVersionHash' in value && typeof value.stateVersionHash === 'string'
  && 'sourceHost' in value
 );
}

/** Decode a UTF-8 base64 string emitted by server-side inline fence rendering. */
function decodeBase64Utf8(encoded: string): string {
 const binary = atob(encoded);
 const bytes = new Uint8Array(binary.length);
 for (let i = 0; i < binary.length; i++) {
  bytes[i] = binary.charCodeAt(i);
 }
 return new TextDecoder('utf-8').decode(bytes);
}

/** Returns true when an event originates inside a zoomable Leaflet map container. */
function isInsideZoomableMap(event: Event): boolean {
 return event.composedPath().some(
  (node) => node instanceof Element
   && (node.classList.contains('leaflet-container') || node.tagName.toLowerCase() === 'wiki-map'),
 );
}

/** Returns true when a touchmove event represents a multi-finger or Safari pinch scale gesture. */
function isMultiTouchZoomEvent(event: Event): boolean {
 if (typeof TouchEvent !== 'undefined' && event instanceof TouchEvent && event.touches.length > 1) {
  return true;
 }
 if ('touches' in event) {
  const touches: unknown = Reflect.get(event, 'touches');
  if (touches != null && typeof touches === 'object' && 'length' in touches) {
   const len: unknown = Reflect.get(touches, 'length');
   if (typeof len === 'number' && len > 1) return true;
  }
 }
 if ('scale' in event) {
  const scale: unknown = Reflect.get(event, 'scale');
  if (typeof scale === 'number' && scale !== 1) return true;
 }
 return false;
}


/**
 * An page app rendered from the page's OpenUI Lang program.
 */
export class WikiPageAppHost extends LitElement {
 static override readonly styles: CSSResultArray = [
  wikiPageAppDesignSystem,
  css`
      :host {
        display: block;
        margin-bottom: 12px;
      }
      :host([inline]) {
        margin: 0.75rem 0;
      }
      :host([bare]) {
        margin-bottom: 0;
        touch-action: pan-x pan-y;
        -webkit-touch-callout: none;
      }
      :host([bare]) button {
        -webkit-user-select: none;
        user-select: none;
        -webkit-touch-callout: none;
      }
      :host([bare]) input,
      :host([bare]) select,
      :host([bare]) textarea {
        font-size: max(16px, 1rem);
      }
      .wiki-page-app-app {
        position: relative;
        box-sizing: border-box;
        width: 100%;
        padding: 0;
        border: none;
        background: transparent;
        overflow: visible;
      }
      .wiki-page-app-body {
        display: flex;
        flex-direction: column;
        gap: 10px;
        min-width: 0;
      }
      .wiki-page-app-footer {
        display: flex;
        align-items: center;
        justify-content: flex-end;
        gap: 10px;
        max-width: 720px;
        margin-top: 4px;
        padding: 0 2px;
        opacity: 0.45;
        transition: opacity 150ms ease;
      }
      .wiki-page-app-footer:hover,
      .wiki-page-app-footer:focus-within {
        opacity: 1;
      }
      .wiki-page-app-footer:has(.wiki-page-app-remove[armed]) {
        opacity: 1;
        transition: none;
      }
      .wiki-page-app-remove::part(trigger) {
        border: none;
        background: transparent;
        color: var(--color-text-muted, #71717a);
        cursor: pointer;
        font-family: inherit;
        font-size: 11px;
        font-weight: 400;
        line-height: 1.3;
        padding: 2px 4px;
      }
      .wiki-page-app-remove:not([disabled])::part(trigger):hover {
        color: var(--color-action-danger, #dc3545);
        background: transparent;
        border: none;
        box-shadow: none;
        transform: none;
        text-decoration: underline;
      }
      .wiki-page-app-remove[disabled]::part(trigger) {
        cursor: not-allowed;
        opacity: 0.5;
      }
      .wiki-page-app-parse-errors {
        margin-top: 8px;
        padding: 8px;
        font-size: 12px;
        color: var(--color-warning, #ca8a04);
      }
      .reconnecting-note {
        margin: 8px 0 0;
        padding: 6px 10px;
        font-size: 0.8rem;
        color: var(--color-text-muted, #71717a);
        background: var(--color-surface-sunken, #f8f9fa);
        border-radius: 6px;
        animation: page-app-reconnect-pulse 1.5s ease-in-out infinite;
      }
      .wiki-page-app-reconnecting .reconnecting-note {
        margin: 0;
      }
      @keyframes page-app-reconnect-pulse {
        0%, 100% { opacity: 0.6; }
        50% { opacity: 1; }
      }
    `,
 ];

 /** The page app's page identifier. */
 @property({ type: String })
 declare page: string;

 /** When true, renders inline inside markdown prose flow without page-level chrome. */
 @property({ type: Boolean, reflect: true })
 declare inline: boolean;

 /** When true, renders in standalone bare app mode without wiki chrome or pinch-zoom gestures. */
 @property({ type: Boolean, reflect: true })
 declare bare: boolean;

 /** Optional UTF-8 base64-encoded OpenUI Lang source for inline embedded fences. */
 @property({ type: String, attribute: 'data-source-b64' })
 declare sourceB64: string;

 @state()
 declare private programSource: string;

 @state()
 declare private pageApp: GetPageAppResponse | null;

 @state()
 declare private stateVersionHash: string;

 @state()
 declare private loadError: Error | null;

 @state()
 declare private actionError: Error | null;

 @state()
 declare private removed: boolean;

 @state()
 declare private removing: boolean;

 @state()
 declare private renderTick: number;

 @state()
 declare private hydrated: boolean;

 private readonly pageAppClient: Client<typeof PageAppService>;
 private readonly stateClient: Client<typeof PageAppStateService>;
 private readonly chatClient: Client<typeof ChatService>;
 private readonly historyClient: Client<typeof PageHistoryService>;
 private readonly searchClient: Client<typeof SearchService>;
 private readonly pageManagementClient: Client<typeof PageManagementService>;
 private readonly frontmatterClient: Client<typeof FrontmatterService>;
 private readonly mapClient: Client<typeof MapService>;
 private readonly checklistClient: Client<typeof ChecklistService>;
 private readonly surveyClient: Client<typeof SurveyService>;

 private stopWatch: (() => void) | null = null;
 private unregisterHostStream: (() => void) | null = null;
 private readonly hostStreamId = Symbol('wiki-page-app-host-stream');
 private dataWatchBus: PageDataWatchBus = sharedPageDataWatchBus;
 private readonly queryPageUnsubs = new Map<string, () => void>();
 private readonly pendingRefreshQueryIds = new Set<string>();
 private queryRefreshDebounceTimer: number | null = null;
 private static readonly QUERY_REFRESH_DEBOUNCE_MS = 100;
 private unsubs: (() => void)[] = [];
 private runtime: WikiPageAppRuntime | null = null;
 /** Exponential-backoff retry machinery for transient load/watch failures. */
 private retryTimer: number | null = null;
 private retryAttempt = 0;
 /** Last observed page data_version_hash from WatchPageApp (detects changes across UPDATED/CLEARED/reconnect INITIAL). */
 private lastDataVersionHash: string | null = null;
 /** Debounce timer for live-typing state flushes (Input / Combobox `@input`). */
 private flushDebounceTimer: number | null = null;
 /** True while a reconnect is pending — renders "reconnecting" instead of an error. */
 @state()
 declare private reconnecting: boolean;
 /** Window/document wake triggers, bound once and removed on disconnect. */
 private readonly wakeOnline = (): void => {
  this.recoverIfDegraded();
  this.dataWatchBus.wakeAll();
 };
 private readonly wakeVisible = (): void => {
  if (document.visibilityState === 'visible') {
   this.recoverIfDegraded();
   this.dataWatchBus.wakeAll();
  }
 };
 private readonly handleSiblingStateSync = (event: Event): void => {
  if (!(event instanceof CustomEvent) || !isPageAppStateSyncDetail(event.detail)) return;
  const detail = event.detail;
  if (detail.sourceHost === this || detail.page !== this.page) return;
  this.stateVersionHash = detail.stateVersionHash;
  if (this.runtime != null) {
   for (const [key, value] of Object.entries(detail.snapshot)) {
    this.runtime.store.set(key, value);
   }
  }
  this.renderTick += 1;
 };
 private bareZoomGuardAttached = false;
 private readonly preventPinchGesture = (event: Event): void => {
  if (isInsideZoomableMap(event)) return;
  event.preventDefault();
 };
 private readonly preventMultiTouchZoom = (event: Event): void => {
  if (isInsideZoomableMap(event)) return;
  if (isMultiTouchZoomEvent(event)) {
   event.preventDefault();
  }
 };

 constructor() {
  super();
  this.page = '';
  this.inline = false;
  this.bare = false;
  this.sourceB64 = '';
  this.programSource = '';
  this.pageApp = null;
  this.stateVersionHash = '';
  this.loadError = null;
  this.actionError = null;
  this.removed = false;
  this.removing = false;
  this.renderTick = 0;
  this.hydrated = false;
  this.hostToast = null;
  const transport = getGrpcWebTransport();
  this.pageAppClient = createClient(this.createPageAppService(), transport);
  this.stateClient = createClient(this.createPageAppStateService(), transport);
  this.chatClient = createClient(ChatService, transport);
  this.historyClient = createClient(PageHistoryService, transport);
  this.searchClient = createClient(SearchService, transport);
  this.pageManagementClient = createClient(PageManagementService, transport);
  this.frontmatterClient = createClient(FrontmatterService, transport);
  this.mapClient = createClient(MapService, transport);
  this.checklistClient = createClient(ChecklistService, transport);
  this.surveyClient = createClient(SurveyService, transport);
 }

 /** Test seam: which service descriptors the clients use. */
 protected createPageAppService() {
  return PageAppService;
 }

 /** Test seam: which service descriptors the clients use. */
 protected createPageAppStateService() {
  return PageAppStateService;
 }

 static get is(): string {
  return 'wiki-page-app-host';
 }

 override connectedCallback(): void {
  super.connectedCallback();
  // Wake triggers: on network return or tab re-visible, attempt an
  // immediate recovery if the ladder is degraded. These make reconnects
  // happen at the MOMENT connectivity returns rather than waiting out
  // the backoff clock (critical when WiFi reassociates slower than the
  // 5 remaining retries).
  window.addEventListener('online', this.wakeOnline);
  document.addEventListener('visibilitychange', this.wakeVisible);
  window.addEventListener(PAGE_APP_STATE_SYNC_EVENT, this.handleSiblingStateSync);
  this.syncBareZoomGuard();
  // Library templates render into this host's shadow DOM via
  // .wiki-page-app-body; the design system is included in static styles
  // below so theme variables + responsive rules apply to them.
  this.runtime = generateWikiPageAppRenderer(
   this.toolProvider(),
   this.actionContext(),
  );
  // Execute page app action events from the rendered tree.
  this.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   event.stopPropagation();
   // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- addEventListener can't type a string-const event name
   this.handlePageAppAction(event as CustomEvent<PageAppActionEventDetail>);
  });
  void this.load();
 }

 override disconnectedCallback(): void {
  super.disconnectedCallback();
  window.removeEventListener('online', this.wakeOnline);
  document.removeEventListener('visibilitychange', this.wakeVisible);
  window.removeEventListener(PAGE_APP_STATE_SYNC_EVENT, this.handleSiblingStateSync);
  this.detachBareZoomGuard();
  this.stopWatch?.();
  this.stopWatch = null;
  this.unregisterHostStream?.();
  this.unregisterHostStream = null;
  this.lastDataVersionHash = null;
  this.clearWatchedQueryPages();
  this.clearQueryRefreshDebounce();
  for (const unsub of this.unsubs) unsub();
  this.unsubs = [];
  this.cancelRetry();
  this.clearNotifyTimer();
  this.clearFlushDebounce();
 }

 private clearQueryRefreshDebounce(): void {
  if (this.queryRefreshDebounceTimer !== null) {
   window.clearTimeout(this.queryRefreshDebounceTimer);
   this.queryRefreshDebounceTimer = null;
  }
  this.pendingRefreshQueryIds.clear();
 }

 private clearWatchedQueryPages(): void {
  for (const unsub of this.queryPageUnsubs.values()) {
   unsub();
  }
  this.queryPageUnsubs.clear();
 }

 private syncWatchedQueryPages(): void {
  if (this.runtime == null || !this.isConnected) return;
  const desiredPages = new Map<string, string>();
  for (const query of this.runtime.getActiveQueries()) {
   const targetPage = queryTargetPage(query.toolName, query.args, this.page);
   const key = canonicalizeWatchPageKey(targetPage);
   if (key !== '' && !desiredPages.has(key)) {
    desiredPages.set(key, targetPage);
   }
  }

  for (const [key, unsub] of this.queryPageUnsubs.entries()) {
   if (!desiredPages.has(key)) {
    unsub();
    this.queryPageUnsubs.delete(key);
   }
  }

  for (const [key, rawPage] of desiredPages.entries()) {
   if (this.queryPageUnsubs.has(key)) continue;
   const unsub = this.dataWatchBus.subscribe(
    rawPage,
    () => { this.scheduleQueryRefreshForPage(key); },
    (watchPage, signal) => this.pageAppClient.watchPageApp(
     create(WatchPageAppRequestSchema, { page: watchPage }),
     { signal },
    ),
   );
   this.queryPageUnsubs.set(key, unsub);
  }
 }

 private scheduleQueryRefreshForPage(changedPageKey: string): void {
  if (this.runtime == null || !this.isConnected) return;
  let matched = false;
  for (const query of this.runtime.getActiveQueries()) {
   const targetKey = canonicalizeWatchPageKey(queryTargetPage(query.toolName, query.args, this.page));
   if (targetKey === changedPageKey) {
    this.pendingRefreshQueryIds.add(query.statementId);
    matched = true;
   }
  }
  if (!matched) return;

  if (this.queryRefreshDebounceTimer !== null) {
   window.clearTimeout(this.queryRefreshDebounceTimer);
  }
  this.queryRefreshDebounceTimer = window.setTimeout(() => {
   this.queryRefreshDebounceTimer = null;
   if (this.runtime == null || !this.isConnected || this.pendingRefreshQueryIds.size === 0) return;
   const ids = [...this.pendingRefreshQueryIds];
   this.pendingRefreshQueryIds.clear();
   this.runtime.refetch(ids);
  }, WikiPageAppHost.QUERY_REFRESH_DEBOUNCE_MS);
 }

 private clearFlushDebounce(): void {
  if (this.flushDebounceTimer !== null) {
   window.clearTimeout(this.flushDebounceTimer);
   this.flushDebounceTimer = null;
  }
 }

 override updated(changedProperties: Map<PropertyKey, unknown>): void {
  super.updated(changedProperties);
  if (changedProperties.has('bare')) {
   this.syncBareZoomGuard();
  }
 }

 private syncBareZoomGuard(): void {
  if (this.bare && this.isConnected) {
   this.attachBareZoomGuard();
  } else {
   this.detachBareZoomGuard();
  }
 }

 private attachBareZoomGuard(): void {
  if (this.bareZoomGuardAttached) return;
  this.bareZoomGuardAttached = true;
  document.addEventListener('gesturestart', this.preventPinchGesture, { passive: false });
  document.addEventListener('gesturechange', this.preventPinchGesture, { passive: false });
  document.addEventListener('touchmove', this.preventMultiTouchZoom, { passive: false });
 }

 private detachBareZoomGuard(): void {
  if (!this.bareZoomGuardAttached) return;
  this.bareZoomGuardAttached = false;
  document.removeEventListener('gesturestart', this.preventPinchGesture);
  document.removeEventListener('gesturechange', this.preventPinchGesture);
  document.removeEventListener('touchmove', this.preventMultiTouchZoom);
 }

 // ---------------------------------------------------------------------------
 // transient-failure recovery
 //
 // Browser suspension (tab park, laptop sleep) kills the WatchArtifact
 // stream and can fail the initial/hydrate RPCs. Those failures are
 // transient: retry with exponential backoff + jitter instead of parking
 // the app behind a manual-refresh error screen. NotFound is terminal —
 // the page genuinely has no page app.

 /** Terminal ConnectError codes that must NOT be retried. */
 private static isTerminal(err: unknown): boolean {
  return isTerminalWatchError(err);
 }

 private static readonly RETRY_MAX_ATTEMPTS = WATCH_RETRY_MAX_ATTEMPTS;

 /**
  * Compute the next backoff delay: exponential base with full jitter
  * (random between 0 and min(cap, base*2^attempt)) — full jitter avoids
  * synchronized retry storms across many tabs.
  */
 private static backoffDelayMs(attempt: number): number {
  return watchBackoffDelayMs(attempt);
 }

 private cancelRetry(): void {
  if (this.retryTimer !== null) {
   clearTimeout(this.retryTimer);
   this.retryTimer = null;
  }
 }

 /**
  * Wake trigger (window online / tab re-visible): if the host is
  * degraded — ladder running, exhausted, or errored — attempt an
  * immediate full recovery instead of waiting out the remaining backoff
  * (or sitting parked after the ladder gave up). The ladder reset here
  * is deliberate: connectivity returning is exactly the condition that
  * makes retries viable again.
  */
 private recoverIfDegraded(): void {
  if (!this.isConnected) return;
  if (this.reconnecting || this.loadError != null || this.retryAttempt > 0) {
   this.cancelRetry();
   this.retryAttempt = 0;
   void this.load();
  }
 }

 /**
  * Schedule the next recovery attempt for a transient failure. Shows the
  * reconnecting banner (clearing any prior error display) while waiting.
  * Gives up after RETRY_MAX_ATTEMPTS consecutive failures and surfaces
  * the last error.
  */
 private scheduleRetry(stage: 'load' | 'watch', lastError: unknown): void {
  // Post-disconnect failures must never resurrect the ladder — Lit
  // flips isConnected when the element leaves the DOM.
  if (!this.isConnected) return;
  if (this.retryAttempt >= WikiPageAppHost.RETRY_MAX_ATTEMPTS) {
   this.retryAttempt = 0;
   this.reconnecting = false;
   this.loadError = AugmentErrorService.augmentError(lastError, `page app ${stage} failed after ${WikiPageAppHost.RETRY_MAX_ATTEMPTS} retries — refresh to retry again`);
   this.renderTick += 1;
   return;
  }
  const delay = WikiPageAppHost.backoffDelayMs(this.retryAttempt);
  this.retryAttempt += 1;
  this.loadError = null;
  this.reconnecting = true;
  this.renderTick += 1;
  this.retryTimer = window.setTimeout(() => {
   this.retryTimer = null;
   if (!this.isConnected) return;
   if (stage === 'watch') {
    this.subscribeWatch();
   } else {
    void this.load();
   }
  }, delay);
 }

 /**
  * One recovery attempt of the full ladder: GetPageApp → hydrate →
  * rewatch. Resets the ladder (retryAttempt, reconnecting, loadError) only
  * on a fully recovered GetPageApp + hydrate + rewatch — consecutive
  * hydrate failures still escalate to the cap.
  */
 private async load(): Promise<void> {
  if (!this.page) {
   this.loadError = new Error('wiki-page-app-host requires a page attribute');
   return;
  }
  this.cancelRetry();
  if (this.inline && this.sourceB64 !== '') {
   await this.loadInlineProgram();
   return;
  }
  try {
   const response = await this.pageAppClient.getPageApp(
    create(GetPageAppRequestSchema, { page: this.page }),
   );
   await this.applyLoadedProgram(response);
   this.renderTick += 1;
  } catch (err) {
   if (WikiPageAppHost.isTerminal(err)) {
    if (err instanceof ConnectError && err.code === Code.NotFound) {
     // Terminal NotFound: this page genuinely has no page app — not an
     // error; render whatever the page has instead. Retrying can't help.
     this.reconnecting = false;
     this.renderTick += 1;
     return;
    }
    // Other terminal codes (InvalidArgument, PermissionDenied, …):
    // retrying won't help either way — surface the actual error instead
    // of parking the app behind a busy placeholder.
    if (!this.isConnected) return;
    this.reconnecting = false;
    this.loadError = AugmentErrorService.augmentError(err, 'loading page app');
    this.renderTick += 1;
    return;
   }
   if (!this.isConnected) return;
   this.scheduleRetry('load', err);
  }
 }

 private async loadInlineProgram(): Promise<void> {
  try {
   this.programSource = decodeBase64Utf8(this.sourceB64);
  } catch (err) {
   this.loadError = AugmentErrorService.augmentError(err, 'decoding inline page app');
   this.renderTick += 1;
   return;
  }
  this.hydrated = true;
  await this.hydrateState();
  if (this.loadError != null) return;
  this.retryAttempt = 0;
  this.reconnecting = false;
  this.loadError = null;
  const runtime = this.runtime;
  if (runtime != null) {
   for (const unsub of this.unsubs) unsub();
   this.unsubs = [
    runtime.queryManager.subscribe(() => { this.renderTick += 1; }),
    runtime.store.subscribe(() => { this.renderTick += 1; }),
   ];
  }
  this.renderTick += 1;
 }

 private async applyLoadedProgram(response: GetPageAppResponse): Promise<void> {
  if (response.source === '') {
   // Full success path (no page app): clear the ladder only here.
   this.retryAttempt = 0;
   this.reconnecting = false;
   this.loadError = null;
   this.pageApp = null;
   this.programSource = '';
  } else {
   this.pageApp = response;
   this.programSource = response.source;
   this.hydrated = true;
   await this.hydrateState();
   if (this.loadError != null) {
    // hydrateState hit a transient failure it couldn't retry inline —
    // it has already scheduled the retry ladder. The ladder reset
    // happens on the retry's success, NOT here, so consecutive hydrate
    // failures still escalate to the cap.
    return;
   }
   // Fully recovered (GetPageApp + hydrate + rewatch): only now reset
   // the ladder. Stale unsubs from the pre-suspension runtime are torn
   // down before re-subscribing (they'd double-fire notifications).
   this.retryAttempt = 0;
   this.reconnecting = false;
   this.loadError = null;
   this.subscribeWatch();
   // Query results ($queries) resolve asynchronously; without these
   // subscriptions the rendered table never repaints after its RPC
   // completes. Store subscription covers @Set/@Reset repaints too.
   const runtime = this.runtime;
   if (runtime != null) {
    for (const unsub of this.unsubs) unsub();
    this.unsubs = [
     runtime.queryManager.subscribe(() => { this.renderTick += 1; }),
     runtime.store.subscribe(() => { this.renderTick += 1; }),
    ];
   }
  }
  this.renderTick += 1;
 }

 private async hydrateState(): Promise<void> {
  try {
   const response = await this.stateClient.getPageAppState(
    create(GetPageAppStateRequestSchema, { page: this.page }),
   );
   this.stateVersionHash = response.stateVersionHash;
   // Seed the live store with the persisted state (cross-device truth).
   // The program's declarations are merged over these in render() as
   // initialize(defaults, persisted) — persisted wins, pristine keys
   // restore defaults, which is the designed hydrate rule.
   // response.state is already a JsonObject in protobuf-es v2 — use it
   // directly; the outbound direction needs plainToJsonObject.
   const persistedState = (response.state ?? {}) as Record<string, unknown>;
   if (this.runtime != null && Object.keys(persistedState).length > 0) {
    this.runtime.store.initialize({}, persistedState);
   }
  } catch (err) {
   if (WikiPageAppHost.isTerminal(err)) {
    // No persisted state yet is fine; a merge will mint the first hash.
    return;
   }
   if (!this.isConnected) return;
   // Transient (suspension-wake network hiccup): retry the WHOLE load
   // with backoff — the ladder re-runs GetPageApp + hydrate together.
   this.scheduleRetry('load', err);
  }
 }

 private subscribeWatch(): void {
  this.stopWatch?.();
  this.unregisterHostStream?.();
  const abort = new AbortController();
  const signal = abort.signal;
  const unregister = this.dataWatchBus.registerHostStream(this.page, this.hostStreamId);
  this.unregisterHostStream = unregister;
  this.stopWatch = () => {
   abort.abort();
   unregister();
   if (this.unregisterHostStream === unregister) {
    this.unregisterHostStream = null;
   }
  };
  void (async () => {
   let watchError: unknown = null;
   try {
    const request = create(WatchPageAppRequestSchema, { page: this.page });
    for await (const evt of this.pageAppClient.watchPageApp(request, { signal })) {
     this.handleWatchEvent(evt);
    }
   } catch (err) {
    watchError = err;
   }
   if (signal.aborted) return;
   // The stream died (suspension, network flap, server restart).
   // A graceful end-of-stream also lands here; the recovery ladder
   // re-runs the full load (GetPageApp → hydrate → watch), which gets
   // the current program + a fresh stream either way.
   unregister();
   if (this.unregisterHostStream === unregister) {
    this.unregisterHostStream = null;
   }
   this.stopWatch = null;
   if (watchError !== null && WikiPageAppHost.isTerminal(watchError)) {
    this.loadError = AugmentErrorService.augmentError(watchError, 'watching page app');
    this.renderTick += 1;
    return;
   }
   if (!this.isConnected) return;
   this.scheduleRetry('load', watchError ?? new Error('page app watch stream ended unexpectedly'));
  })();
 }

 private recordWatchDataHash(hash: string, publishOnBaselineAdvance: boolean): void {
  if (hash === '') return;
  const hadBaseline = this.lastDataVersionHash !== null;
  const changed = this.lastDataVersionHash !== hash;
  this.lastDataVersionHash = hash;
  if (changed && (hadBaseline || publishOnBaselineAdvance)) {
   this.dataWatchBus.publish(this.page, hash);
  }
 }

 private handleWatchEvent(evt: WatchPageAppResponse): void {
  switch (evt.kind) {
   case WatchPageAppResponse_Kind.INITIAL:
    if (evt.source !== '') {
     this.programSource = evt.source;
     this.renderTick += 1;
    }
    this.recordWatchDataHash(evt.dataVersionHash, false);
    break;
   case WatchPageAppResponse_Kind.UPDATED:
    this.programSource = evt.source;
    this.renderTick += 1;
    this.recordWatchDataHash(evt.dataVersionHash, true);
    break;
   case WatchPageAppResponse_Kind.CLEARED:
    this.removed = true;
    this.programSource = '';
    this.clearWatchedQueryPages();
    this.clearQueryRefreshDebounce();
    this.renderTick += 1;
    this.recordWatchDataHash(evt.dataVersionHash, true);
    break;
   case WatchPageAppResponse_Kind.DATA_CHANGED:
    this.lastDataVersionHash = evt.dataVersionHash;
    this.dataWatchBus.publish(this.page, evt.dataVersionHash);
    break;
   default:
    break;
  }
 }

 private toolProvider() {
  return createToolProvider(async (qualifiedToolId, args) => {
   const page = argPage(args, this.page);
   switch (qualifiedToolId) {
    case 'api_v1_PageAppService_GetPageApp':
     return this.pageAppClient.getPageApp(create(GetPageAppRequestSchema, { page }));

    // INVARIANT: page app state is own-page-only. A Lang program must not
    // address another page's state, so all three PageAppStateService RPCs
    // pin `page` to this host's page and ignore args.page entirely.
    case 'api_v1_PageAppStateService_GetPageAppState':
     return this.stateClient.getPageAppState(
      create(GetPageAppStateRequestSchema, { page: this.page }),
     );
    case 'api_v1_PageAppStateService_MergePageAppState':
     return this.stateClient.mergePageAppState(
      create(MergePageAppStateRequestSchema, {
       page: this.page,
       state: toOptionalJsonObject(args['state']) ?? {},
       stateExpectedVersionHash: argString(args, 'stateExpectedVersionHash'),
      }),
     );
    case 'api_v1_PageAppStateService_DeletePageAppState':
     return this.stateClient.deletePageAppState(
      create(DeletePageAppStateRequestSchema, {
       page: this.page,
       stateExpectedVersionHash: argString(args, 'stateExpectedVersionHash'),
      }),
     );
    case 'api_v1_PageHistoryService_ListPageVersions':
     return this.historyClient.listPageVersions(
      create(ListPageVersionsRequestSchema, { page }),
     );
    case 'api_v1_SearchService_SearchContent':
     return this.searchClient.searchContent(
      create(SearchContentRequestSchema, { query: argString(args, 'query') }),
     );
    case 'api_v1_PageManagementService_ReadPageOutline':
     return this.pageManagementClient.readPageOutline(
      create(ReadPageOutlineRequestSchema, { page }),
     );
    case 'api_v1_Frontmatter_GetFrontmatter':
     return this.frontmatterClient.getFrontmatter(
      create(GetFrontmatterRequestSchema, { page }),
     );
    // INVARIANT: frontmatter writes from page apps are strictly own-page-only.
    // Any `page` argument in program args is ignored; reserved top-level
    // namespaces (wiki.*, agent.*, maps.*, surveys.*) and identifier are
    // rejected server-side.
    case 'api_v1_Frontmatter_MergeFrontmatter': {
     const frontmatter = toOptionalJsonObject(args['frontmatter']);
     if (frontmatter === undefined) {
      throw new Error('MergeFrontmatter requires a "frontmatter" object');
     }
     const resp = await this.frontmatterClient.mergeFrontmatter(
      create(MergeFrontmatterRequestSchema, { page: this.page, frontmatter }),
     );
     this.dataWatchBus.publish(this.page);
     return resp;
    }
    case 'api_v1_Frontmatter_PatchFrontmatter': {
     const resp = await this.frontmatterClient.patchFrontmatter(
      buildPatchFrontmatterRequest(this.page, args),
     );
     this.dataWatchBus.publish(this.page);
     return resp;
    }
    case 'api_v1_MapService_ListMapElements':
     return this.mapClient.listMapElements(
      create(ListMapElementsRequestSchema, { page, mapName: argString(args, 'mapName', 'map_name') }),
     );
    case 'api_v1_ChecklistService_ListItems':
     return this.checklistClient.listItems(
      create(ListItemsRequestSchema, {
       page,
       listName: argString(args, 'listName', 'list_name'),
      }),
     );
    case 'api_v1_SurveyService_GetSurvey':
     return this.surveyClient.getSurvey(
      create(GetSurveyRequestSchema, { page, name: argString(args, 'name') }),
     );
    default:
     throw new Error(`no rpc wired for allowlisted tool: ${qualifiedToolId}`);
   }
  });
 }

 /**
  * CAS'd state flush: merge the LIVE store snapshot, and on an OCC
  * Aborted conflict refetch ONLY the fresh state hash (never re-seed the
  * store — that would revert the in-memory $vars mid-flush) and re-merge
  * from the live snapshot. Exactly one retry; a second conflict
  * surfaces as an action error.
  */
 private async mergeStateWithRetry(snapshot: Record<string, unknown>): Promise<void> {
  const attempt = async (): Promise<void> => {
   const response = await this.stateClient.mergePageAppState(
    create(MergePageAppStateRequestSchema, {
     page: this.page,
     state: plainToJsonObject(snapshot),
     stateExpectedVersionHash: this.stateVersionHash,
    }),
   );
   this.stateVersionHash = response.stateVersionHash;
   this.renderTick += 1;
   window.dispatchEvent(
    new CustomEvent<PageAppStateSyncDetail>(PAGE_APP_STATE_SYNC_EVENT, {
     detail: {
      page: this.page,
      snapshot,
      stateVersionHash: this.stateVersionHash,
      sourceHost: this,
     },
    }),
   );
  };
  try {
   await attempt();
  } catch (err) {
   if (err instanceof ConnectError && err.code === Code.Aborted) {
    // Conflict: refetch the hash only, then re-merge the live snapshot.
    const fresh = await this.stateClient.getPageAppState(
     create(GetPageAppStateRequestSchema, { page: this.page }),
    );
    this.stateVersionHash = fresh.stateVersionHash;
    try {
     await attempt();
    } catch (retryErr) {
     this.actionError = AugmentErrorService.augmentError(retryErr, 'saving page app state');
    }
    return;
   }
   throw err;
  }
 }

 private actionContext() {
  return {
   // Flush the LIVE store snapshot with the CAS hash. Per server
   // semantics the page hash excludes page app_state so no program
   // refetch is needed after a successful merge.
   setState: (snapshot: Record<string, unknown>) => {
    void (async () => {
     try {
      await this.mergeStateWithRetry(snapshot);
     } catch (err) {
      // mergeStateWithRetry surfaces its own terminal error; anything
      // thrown before that (arg building) is a programming error.
      this.actionError = AugmentErrorService.augmentError(err, 'saving page app state');
     }
    })();
   },
   toAssistant: (message: string) => {
    void (async () => {
     try {
      await this.chatClient.sendMessage(
       create(SendChatMessageRequestSchema, { page: this.page, content: message }),
      );
     } catch (err) {
      this.actionError = AugmentErrorService.augmentError(err, 'sending page app message');
     }
    })();
   },
   openUrl: (url: string) => {
    // Scheme guard: an agent-written program is data, but @OpenUrl is a
    // viewer-side side effect — javascript:/data: executes in this
    // origin. Only http(s) opens; anything else surfaces as an
    // action error.
    let parsed: URL;
    try {
     parsed = new URL(url, globalThis.location.origin);
    } catch {
     this.actionError = new Error(`@OpenUrl: invalid URL ${JSON.stringify(url)}`);
     return;
    }
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
     this.actionError = new Error(`@OpenUrl: only http(s) URLs can be opened, got ${parsed.protocol}`);
     return;
    }
    globalThis.open(parsed.toString(), '_blank', 'noopener');
   },
   rerun: () => {
    this.renderTick += 1;
   },
  };
 }

 /** Restore one reset target to its DECLARED default and re-mark it
  * pristine, so the next render's initialize() restores the default
  * instead of the pre-reset persisted value. */
 private applyResetStep(step: PlanStep): void {
  const runtime = this.runtime;
  if (runtime == null || this.lastDeclarations == null) return;
  const declarations = this.lastDeclarations as Record<string, unknown>;
  for (const target of step.targets ?? []) {
   if (target in declarations) {
    runtime.store.set(target, declarations[target], { pristine: true });
   }
  }
 }

 /** Apply one @Set step: form controls dispatch actions with the current
  * control value (`detail.value`); lang-core's onChange steps reference it
  * as `$value` — e.g. Button/Input with @Set($var, $value). */
 private applySetStep(step: PlanStep, inputValue: unknown): void {
  const runtime = this.runtime;
  if (runtime == null) return;
  const value = runtime.evaluateStepValue(step.valueAST, { $value: inputValue });
  if ((value === undefined || value === null) || step.target == null) return;
  runtime.store.set(step.target, value);
 }

 private runToAssistantStep(step: PlanStep): void {
  if (step.message != null) this.actionContext().toAssistant(step.message);
 }

 private runOpenUrlStep(step: PlanStep): void {
  if (step.url != null) this.actionContext().openUrl(step.url);
 }

 /** Library action steps: @Beep, @Copy, @Speak, @Notify; anything else surfaces an action error. */
 private runCustomActionStep(step: PlanStep): void {
  switch (step.name) {
   case 'Beep':
    playBeepSound(typeof step.params?.['kind'] === 'string' ? step.params['kind'] : 'beep');
    return;
   case 'Copy': {
    const text = typeof step.params?.['text'] === 'string' ? step.params['text'] : '';
    void copyToClipboard(text);
    return;
   }
   case 'Speak': {
    const text = typeof step.params?.['text'] === 'string' ? step.params['text'] : '';
    const rate = typeof step.params?.['rate'] === 'number' ? step.params['rate'] : undefined;
    speakText(text, rate);
    return;
   }
   case 'Notify': {
    const message = typeof step.params?.['message'] === 'string' ? step.params['message'] : '';
    const rawKind = step.params?.['kind'];
    const kind = rawKind === 'success' || rawKind === 'warning' || rawKind === 'error' ? rawKind : 'info';
    if (message !== '') {
     this.showHostToast(message, kind);
    }
    return;
   }
   default:
    this.actionError = new Error(`Unknown page app action: ${step.name ?? '(unnamed)'}`);
  }
 }

 @state()
 declare private hostToast: { message: string; kind: string } | null;

 private notifyTimerId: ReturnType<typeof window.setTimeout> | undefined = undefined;

 private clearNotifyTimer(): void {
  if (this.notifyTimerId !== undefined) {
   clearTimeout(this.notifyTimerId);
   this.notifyTimerId = undefined;
  }
 }

 private showHostToast(message: string, kind: string): void {
  this.hostToast = { message, kind };
  this.clearNotifyTimer();
  this.notifyTimerId = setTimeout(() => {
   this.hostToast = null;
   this.notifyTimerId = undefined;
  }, 3500);
 }

 private dismissHostToast(): void {
  this.clearNotifyTimer();
  this.hostToast = null;
 }

 private runRefetchStep(step: PlanStep): void {
  const runtime = this.runtime;
  if (runtime != null && step.statementId != null) runtime.refetch([step.statementId]);
 }

 private async runMutationStep(step: PlanStep): Promise<boolean> {
  const runtime = this.runtime;
  if (runtime == null || step.statementId == null) return false;
  return runtime.fireMutation(step.statementId);
 }

 private async runCallActionStep(step: PlanStep): Promise<boolean> {
  const tool = typeof step.params?.['tool'] === 'string' ? step.params['tool'] : '';
  const rawArgs = step.params?.['args'];
  if (rawArgs !== undefined && !isPlainRecord(rawArgs)) {
   this.actionError = AugmentErrorService.augmentError(
    new Error(`@Call("${tool || '(unnamed)'}") args must be an object`),
    `running page app tool ${tool || '(unnamed)'}`,
   );
   this.renderTick += 1;
   return false;
  }
  const callArgs = rawArgs ?? {};
  try {
   await this.toolProvider().callTool(tool, callArgs);
   return true;
  } catch (err) {
   this.actionError = AugmentErrorService.augmentError(err, `running page app tool ${tool || '(unnamed)'}`);
   this.renderTick += 1;
   return false;
  }
 }

 private async runSingleAsyncStep(step: PlanStep): Promise<boolean> {
  if (step.type === 'run' && step.refType === 'mutation') {
   return this.runMutationStep(step);
  }
  return this.runCallActionStep(step);
 }

 private static isAsyncStep(step: PlanStep): boolean {
  return (step.type === 'run' && step.refType === 'mutation')
   || (step.type === 'custom_action' && step.name === 'Call');
 }

 /** Execute one synchronous action-plan step against the live runtime. */
 private executePlanStep(step: PlanStep, inputValue: unknown): void {
  const mutators: Record<string, (step: PlanStep, value: unknown) => void> = {
   set: (st, value) => this.applySetStep(st, value),
   reset: (st) => this.applyResetStep(st),
  };
  const sideEffects: Record<string, (step: PlanStep) => void> = {
   continue_conversation: (st) => this.runToAssistantStep(st),
   open_url: (st) => this.runOpenUrlStep(st),
   run: (st) => this.runRefetchStep(st),
   custom_action: (st) => this.runCustomActionStep(st),
  };
  // Unknown step types are inert by design; registered library actions
  // (custom_action) route by name.
  const mutator = mutators[step.type];
  if (mutator != null) mutator(step, inputValue);
  sideEffects[step.type]?.(step);
 }

 private flushStoreSnapshot(debounceFlush: boolean): void {
  if (this.runtime == null) return;
  if (debounceFlush) {
   // Live-typing path (Input / Combobox @input): the in-memory store already
   // mutated synchronously above so reactive UI bindings (e.g. disabled) update
   // immediately; debounce the server-side MergePageAppState RPC to avoid
   // per-keystroke network churn.
   this.clearFlushDebounce();
   this.flushDebounceTimer = window.setTimeout(() => {
    this.flushDebounceTimer = null;
    if (this.runtime != null) {
     this.actionContext().setState(this.runtime.store.getSnapshot());
    }
   }, 250);
   return;
  }
  // Immediate flush (button clicks, blur/change, option selects): cancel any
  // queued debounced flush and persist the live snapshot right away.
  this.clearFlushDebounce();
  this.actionContext().setState(this.runtime.store.getSnapshot());
 }

 /**
  * Sequential async plan executor for actions containing `@Call(...)` or
  * `@Run(mutation)` steps. Halts remaining steps when an async tool call or
  * mutation fails so post-mutation `@Notify`/`@ToAssistant` steps only run on
  * success.
  */
 private async executeAsyncPlan(steps: PlanStep[], inputValue: unknown, debounceFlush: boolean): Promise<void> {
  let stateMutated = false;
  for (const step of steps) {
   if (!this.isConnected) return;
   if (WikiPageAppHost.isAsyncStep(step)) {
    const ok = await this.runSingleAsyncStep(step);
    if (!this.isConnected) return;
    if (!ok) break;
    continue;
   }
   this.executePlanStep(step, inputValue);
   if (step.type === 'set' || step.type === 'reset') {
    stateMutated = true;
   }
  }
  if (stateMutated && this.isConnected) {
   this.flushStoreSnapshot(debounceFlush);
  }
 }

 private handlePageAppAction(event: CustomEvent<PageAppActionEventDetail>): void {
  // Unlock the shared AudioContext while this (typically gesture-driven)
  // event's call stack is live, so later @Beep steps — including ones
  // fired from a Countdown tick — schedule tones on a running context.
  ensureAudioUnlocked();
  const plan = event.detail.plan;
  if (this.runtime == null) return;
  const steps = plan?.steps ?? [];
  if (steps.some((step) => WikiPageAppHost.isAsyncStep(step))) {
   void this.executeAsyncPlan(steps, event.detail.value, event.detail.debounceFlush === true);
   return;
  }
  for (const step of steps) {
   this.executePlanStep(step, event.detail.value);
  }
  this.flushStoreSnapshot(event.detail.debounceFlush === true);
 }

 private readonly handleRemoveConfirmed = (): void => {
  void this.removeApp();
 };

 private async removeApp(): Promise<void> {
  if (this.removing || this.removed) return;
  this.removing = true;
  try {
   await this.pageAppClient.clearPageApp(
    create(ClearPageAppRequestSchema, {
     page: this.page,
     expectedVersionHash: this.pageApp?.versionHash ?? '',
    }),
   );
   this.removed = true;
   this.clearWatchedQueryPages();
   this.clearQueryRefreshDebounce();
   // The page app is gone: the page shell reloads plain markdown. The
   // host never reloads itself (a reload inside WTR/preview kills the
   // surrounding page's state); listeners decide what to do.
   this.dispatchEvent(
    new CustomEvent('wiki-page-app-removed', { bubbles: true, composed: true }),
   );
   this.requestUpdate();
  } catch (err) {
   this.actionError = AugmentErrorService.augmentError(err, 'removing page app');
  } finally {
   this.removing = false;
  }
 }

 private lastErrors: { code: string; message: string }[] = [];
 /** The current program's $variable declarations — @Reset's defaults. */
 private lastDeclarations: Record<string, unknown> | null = null;

 override render(): TemplateResult {
  if (this.removed) {
   return html`<p class="plain-markdown-note">Artifact removed — reload to return to plain markdown.</p>`;
  }
  // Reconnecting (transient failure during retry ladder): show a
  // non-blocking banner INSTEAD of the error screen — the app comes
  // back on its own when the connection re-establishes.
  if (this.reconnecting) {
   if (!this.hydrated) {
    return html`<div class="wiki-page-app-app wiki-page-app-reconnecting" aria-busy="true">
        <p class="reconnecting-note">Reconnecting to page app…</p>
      </div>`;
   }
   // Hydrated: keep rendering the current app, banner inline below it.
   return html`<div class="wiki-page-app-app">
      ${this.renderAppBody()}
      <p class="reconnecting-note" role="status">Connection interrupted — reconnecting…</p>
    </div>`;
  }
  if (this.loadError != null) {
   return html`<error-display .augmentedError=${this.loadError}></error-display>`;
  }
  if (this.actionError != null) {
   return html`<error-display .augmentedError=${this.actionError}></error-display>`;
  }
  if (!this.hydrated || this.programSource === '' || this.runtime == null) {
   return html`<div class="wiki-page-app-app" aria-busy="true"></div>`;
  }
  return html`<div class="wiki-page-app-app">
      ${this.renderAppBody()}
    </div>`;
 }

 /** The rendered app tree: remove button, program body, parse errors. */
 private renderAppBody(): TemplateResult {
  // The live store is the in-session truth: hydration from
  // GetPageAppState happened once in hydrateState(); re-renders pass an
  // empty persisted map, so a RESET key re-marked pristine keeps its
  // declared default instead of being re-imported from the old snapshot.
  const rendered = this.runtime!.render(this.programSource, {});
  this.lastErrors = rendered.errors;
  this.lastDeclarations = rendered.stateDeclarations;
  this.syncWatchedQueryPages();
  if (this.inline || this.bare) {
   return html`<div class="wiki-page-app-body">${rendered.template}</div>
      ${this.renderHostToast()}
      ${this.renderParseErrors()}`;
  }
  return html`<div class="wiki-page-app-body">${rendered.template}</div>
      <div class="wiki-page-app-footer">
        <wiki-pwa-install page="${this.page}"></wiki-pwa-install>
        <confirmation-interlock-button
          class="wiki-page-app-remove"
          label="Remove app"
          confirmLabel="Remove this app?"
          yesLabel="Remove"
          noLabel="Cancel"
          popupPosition="right"
          ?disabled=${this.removing}
          @confirmed=${this.handleRemoveConfirmed}
        ></confirmation-interlock-button>
      </div>
      ${this.renderHostToast()}
      ${this.renderParseErrors()}`;
 }

 private renderHostToast(): TemplateResult | typeof nothing {
  if (this.hostToast == null) return nothing;
  return html`<div class="wiki-page-app-toast" data-kind=${this.hostToast.kind} role="status">
      <span class="wiki-page-app-toast-message">${this.hostToast.message}</span>
      <button class="wiki-page-app-toast-dismiss" aria-label="Dismiss" @click=${() => this.dismissHostToast()}>×</button>
    </div>`;
 }

 private renderParseErrors(): TemplateResult | typeof nothing {
  if (this.lastErrors.length === 0) return nothing;
  return html`<div class="wiki-page-app-parse-errors">
      ${this.lastErrors.map((err) => html`<div>${err.message}</div>`)}
    </div>`;
 }
}

/** Convert a plain Record to a strict JsonObject, recursively (keeps
 * nested objects/arrays — the state service deep-merges both). */
function plainToJsonObject(value: Record<string, unknown>): JsonObject {
 const out = jsonValueToPlain(value, new Set());
 if (out != null && typeof out === 'object' && !Array.isArray(out)) {
  // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- jsonValueToPlain guarantees an object result for object input
  return out as JsonObject;
 }
 return {};
}

const MAX_JSON_DEPTH = 16;

function jsonValueToPlain(value: unknown, seen: Set<object>): JsonValue {
 if (value === null || typeof value === 'string' || typeof value === 'boolean') return value;
 if (typeof value === 'number') return Number.isFinite(value) ? value : null;
 if (Array.isArray(value)) {
  if (seen.has(value) || seen.size >= MAX_JSON_DEPTH) return null;
  seen.add(value);
  try {
   return value.map((v) => jsonValueToPlain(v, seen));
  } finally {
   seen.delete(value);
  }
 }
 if (typeof value === 'object') {
  if (seen.has(value) || seen.size >= MAX_JSON_DEPTH) return null;
  seen.add(value);
  try {
   const out: JsonObject = {};
   for (const [key, entry] of Object.entries(value)) {
    out[key] = jsonValueToPlain(entry, seen);
   }
   return out;
  } finally {
   seen.delete(value);
  }
 }
 // Functions, symbols, undefined: not JSON — drop.
 return null;
}

customElements.define('wiki-page-app-host', WikiPageAppHost);

declare global {
 interface HTMLElementTagNameMap {
  'wiki-page-app-host': WikiPageAppHost;
 }
}