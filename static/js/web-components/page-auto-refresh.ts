import { LitElement } from 'lit';
import { property } from 'lit/decorators.js';
import { createClient } from '@connectrpc/connect';
import { create } from '@bufbuild/protobuf';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { getGrpcWebTransport } from './grpc-transport.js';
import { PageManagementService, WatchPageRequestSchema, type WatchPageResponse } from '../gen/api/v1/page_management_pb.js';

// Declare global hljs type from the highlight.js library loaded in the page
declare global {
  var hljs: { highlightAll(): void } | undefined; // eslint-disable-line no-var

  interface HTMLElementTagNameMap {
    'page-auto-refresh': PageAutoRefresh;
  }
}

const INITIAL_RECONNECT_DELAY_MS = 1000;
const MAX_RECONNECT_DELAY_MS = 30000;

/**
 * A web component that watches a page for content changes and auto-refreshes the page.
 * Only active in view mode, not in edit mode.
 * Preserves scroll position across refreshes.
 */
export class PageAutoRefresh extends LitElement {
  // No shadow DOM - this component has no UI
  override createRenderRoot() {
    return this;
  }

  @property({ type: String, attribute: 'page-name' })
  declare pageName: string;

  private streamSubscription: AbortController | undefined;
  private currentHash: string | undefined;
  private lastRefreshTime: Date | undefined;
  private isWatching = false;
  private readonly _handleVisibilityChange: () => void;

  private readonly client = createClient(PageManagementService, getGrpcWebTransport());

  constructor() {
    super();
    this._handleVisibilityChange = this.handleVisibilityChange.bind(this);
  }

  override connectedCallback() {
    super.connectedCallback();
    document.addEventListener('visibilitychange', this._handleVisibilityChange);

    // Only start watching if we have a page name
    if (this.pageName) {
      void this.startWatching();
    }
  }

  override disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener('visibilitychange', this._handleVisibilityChange);
    this.stopWatching();
  }

  override updated(changedProperties: Map<string, unknown>) {
    super.updated(changedProperties);

    if (changedProperties.has('pageName')) {
      this.stopWatching();
      if (this.pageName) {
        void this.startWatching();
      }
    }
  }

  private handleVisibilityChange(): void {
    if (document.visibilityState === 'visible' && this.pageName && !this.isWatching) {
      // Tab woke up and stream is dead — restart
      void this.startWatching();
    }
  }

  private async startWatching(): Promise<void> {
    this.stopWatching();

    this.streamSubscription = new AbortController();
    this.isWatching = true;
    this.dispatchPageStatusEvent();

    const signal = this.streamSubscription.signal;
    let reconnectDelayMs = INITIAL_RECONNECT_DELAY_MS;

    while (!signal.aborted) {
      try {
        const request = create(WatchPageRequestSchema, {
          page: this.pageName,
          checkIntervalMs: 1000, // Check every second
        });

        for await (const response of this.client.watchPage(request, { signal })) {
          await this._handleWatchResponse(response);
        }

        // Stream ended cleanly — don't reconnect
        break;
      } catch (err) {
        if ((err instanceof Error && err.name === 'AbortError') || signal.aborted) {
          break;
        }

        // Stream dropped unexpectedly — reconnect with exponential backoff
        this._dispatchWatchError(err);
        await this._waitForReconnect(signal, reconnectDelayMs); // NOSONAR — intentional sequential back-off delay between stream reconnect attempts
        reconnectDelayMs = Math.min(reconnectDelayMs * 2, MAX_RECONNECT_DELAY_MS);
      }
    }

    this.isWatching = false;
    this.dispatchPageStatusEvent();
  }

  private async _handleWatchResponse(response: WatchPageResponse): Promise<void> {
    if (response.lastModified) {
      this.lastRefreshTime = timestampDate(response.lastModified);
    }

    if (!this.currentHash) {
      this._handleFirstResponse(response);
    } else if (this.currentHash !== response.versionHash) {
      await this._handleHashChanged(response);
    }
  }

  private _handleFirstResponse(response: WatchPageResponse): void {
    // First response - store hash
    this.currentHash = response.versionHash;
    this.dataset['versionHash'] = response.versionHash; // exposed for testability
    this.dispatchPageStatusEvent();
  }

  private async _handleHashChanged(response: WatchPageResponse): Promise<void> {
    // Hash changed - refresh the page content
    try {
      await this.refreshPageContent();
      // Only update hash after successful refresh to allow retry on failure
      this.currentHash = response.versionHash;
    } catch {
      // DOM fetch failed — gRPC stream is still healthy, keep iterating.
      // refreshPageContent() already dispatched a page-watch-error event.
      // The hash is NOT updated, so the next stream message with the same
      // hash will trigger another refresh attempt.
    }
  }

  // Note: AbortSignal.any() and AbortSignal.timeout() require Chrome 116+,
  // Firefox 115+, Safari 17+ (Baseline 2023). This is intentional — the
  // project targets modern browsers.
  private _waitForReconnect(signal: AbortSignal, delayMs: number): Promise<void> {
    const combined = AbortSignal.any([signal, AbortSignal.timeout(delayMs)]);
    if (combined.aborted) return Promise.resolve();
    return new Promise<void>(resolve => {
      combined.addEventListener('abort', () => resolve(), { once: true });
    });
  }

  private _dispatchWatchError(err: unknown): void {
    this.dispatchEvent(new CustomEvent('page-watch-error', {
      detail: { error: err },
      bubbles: true,
      composed: true,
    }));
  }

  private stopWatching(): void {
    if (this.streamSubscription) {
      this.streamSubscription.abort();
      this.streamSubscription = undefined;
      this.isWatching = false;
      this.dispatchPageStatusEvent();
    }
  }

  private async refreshPageContent(): Promise<void> {
    // Save current scroll position
    const scrollY = globalThis.scrollY;
    const scrollX = globalThis.scrollX;

    try {
      // Fetch the updated page content
      const response = await fetch(globalThis.location.href);
      if (!response.ok) {
        this._dispatchWatchError(new Error(`Failed to fetch page: ${response.statusText}`));
        return;
      }

      const html = await response.text();
      const parser = new DOMParser();
      const doc = parser.parseFromString(html, 'text/html');

      // Find the rendered content div in both documents
      const oldContent = document.getElementById('rendered');
      const newContent = doc.getElementById('rendered');

      if (oldContent && newContent) {
        const didUpdateDom = this.applyRenderedContentUpdate(oldContent, newContent);

        if (didUpdateDom) {
          // Restore scroll position
          globalThis.scrollTo(scrollX, scrollY);

          // Re-run syntax highlighting if available
          if (globalThis.hljs?.highlightAll) {
            globalThis.hljs.highlightAll();
          }
        }

        // Dispatch updated status
        this.dispatchPageStatusEvent();
      }
    } catch (err) {
      this._dispatchWatchError(err);
      throw err; // Re-throw so caller knows the refresh failed
    }
  }

  /**
   * Update `#rendered` while preserving any mounted top-level
   * `<wiki-page-app-host>` (not `[inline]`) for the same page, and skipping
   * DOM replacement when prose HTML is unchanged so live page-app and inline
   * OpenUI widgets keep their DOM, state, and streams intact.
   */
  private applyRenderedContentUpdate(oldContent: HTMLElement, newContent: HTMLElement): boolean {
    const oldTopHost = oldContent.querySelector(':scope > wiki-page-app-host:not([inline])');
    const newTopHost = newContent.querySelector(':scope > wiki-page-app-host:not([inline])');

    if (PageAutoRefresh.isSameTopHost(oldTopHost, newTopHost)) {
      const oldProseHtml = PageAutoRefresh.normalizedHtml(oldContent, oldTopHost);
      const newProseHtml = PageAutoRefresh.normalizedHtml(newContent, newTopHost);
      if (oldProseHtml === newProseHtml) {
        return false;
      }
      PageAutoRefresh.replaceSurroundingProse(oldContent, oldTopHost, newContent, newTopHost);
      return true;
    }

    if (PageAutoRefresh.hasUnchangedInlineHostContent(oldContent, newContent, oldTopHost, newTopHost)) {
      return false;
    }

    oldContent.innerHTML = newContent.innerHTML;
    return true;
  }

  private static isSameTopHost(oldTopHost: Element | null, newTopHost: Element | null): oldTopHost is Element {
    return oldTopHost !== null
      && newTopHost !== null
      && oldTopHost.getAttribute('page') === newTopHost.getAttribute('page');
  }

  private static hasUnchangedInlineHostContent(
    oldContent: HTMLElement,
    newContent: HTMLElement,
    oldTopHost: Element | null,
    newTopHost: Element | null,
  ): boolean {
    if (oldTopHost !== null || newTopHost !== null) {
      return false;
    }
    if (oldContent.querySelector('wiki-page-app-host[inline]') === null) {
      return false;
    }
    return PageAutoRefresh.normalizedHtml(oldContent) === PageAutoRefresh.normalizedHtml(newContent);
  }

  private static replaceSurroundingProse(
    oldContent: HTMLElement,
    oldTopHost: Element,
    newContent: HTMLElement,
    newTopHost: Element | null,
  ): void {
    const nodesBefore: Node[] = [];
    const nodesAfter: Node[] = [];
    let seenHost = false;
    for (const child of Array.from(newContent.childNodes)) {
      if (child === newTopHost) {
        seenHost = true;
        continue;
      }
      const imported = document.importNode(child, true);
      if (seenHost) {
        nodesAfter.push(imported);
      } else {
        nodesBefore.push(imported);
      }
    }

    for (const child of Array.from(oldContent.childNodes)) {
      if (child !== oldTopHost) {
        child.remove();
      }
    }
    for (const node of nodesBefore) {
      oldTopHost.before(node);
    }
    for (const node of nodesAfter) {
      oldContent.appendChild(node);
    }
  }

  /**
   * Canonicalize boolean host attributes (`inline="true"` vs Lit's reflected
   * `inline=""`) and clear live light-DOM mutations inside `<wiki-page-app-host>`
   * clones so unchanged prose compares equal against server-fetched HTML.
   */
  private static normalizeHostElementForCompare(host: Element): void {
    if (host.hasAttribute('inline')) {
      host.setAttribute('inline', '');
    }
    if (host.hasAttribute('bare')) {
      host.setAttribute('bare', '');
    }
    host.replaceChildren();
  }

  private static serializeNormalizedNode(child: Node): string | null {
    if (child instanceof Element) {
      const clone = child.cloneNode(true);
      if (!(clone instanceof Element)) return null;
      if (clone.tagName.toLowerCase() === 'wiki-page-app-host') {
        PageAutoRefresh.normalizeHostElementForCompare(clone);
      }
      for (const host of Array.from(clone.querySelectorAll('wiki-page-app-host'))) {
        PageAutoRefresh.normalizeHostElementForCompare(host);
      }
      return clone.outerHTML;
    }
    return child.nodeValue;
  }

  private static normalizedHtml(container: HTMLElement, excludeNode?: Element | null): string {
    const parts: string[] = [];
    for (const child of Array.from(container.childNodes)) {
      if (child === excludeNode) continue;
      const serialized = PageAutoRefresh.serializeNormalizedNode(child);
      if (serialized !== null) {
        parts.push(serialized);
      }
    }
    return parts.join('');
  }

  private dispatchPageStatusEvent(): void {
    this.dispatchEvent(new CustomEvent('page-status-changed', {
      detail: {
        pageName: this.pageName,
        versionHash: this.currentHash,
        lastRefreshTime: this.lastRefreshTime,
        isWatching: this.isWatching,
      },
      bubbles: true,
      composed: true,
    }));
  }
}

customElements.define('page-auto-refresh', PageAutoRefresh);
