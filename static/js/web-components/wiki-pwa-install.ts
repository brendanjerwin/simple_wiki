/**
 * WikiPwaInstall — PWA install affordance for page apps.
 *
 * Modes (via the `bare` property):
 * - wiki chrome (`bare = false`): renders a subtle platform-labelled install
 *   link (`/<page>/bare?install=1`, e.g. "Install App" on Chrome, "Add to Home
 *   Screen" on iOS, "Add to Dock" on Mac Safari) inside the compact page-app
 *   footer. Never intercepts the whole-wiki `beforeinstallprompt` event because
 *   the wiki page links the site-wide manifest, not the page app's manifest.
 * - bare app view (`bare = true`): renders zero install chrome during normal
 *   use (`/<page>/bare`). When entered via `/<page>/bare?install=1` (and not
 *   already running in standalone mode), strips `?install=1` from the URL and
 *   opens a modal dialog:
 *   - On Chromium (Android/Desktop Chrome & Edge): waits briefly for
 *     `beforeinstallprompt`, triggers Chrome's native install dialog directly
 *     when user activation is live or via a focused one-click "Install App"
 *     dialog, and falls back to Chrome manual steps if the event never arrives.
 *   - On iOS Safari / macOS Safari / Firefox / WebViews: immediately displays
 *     platform-specific installation steps.
 *
 * When display-mode is standalone (already installed) the component renders
 * nothing. Manifest-only installability: no service worker (docs/proj-pwa.md).
 */
import { html, css, svg, LitElement, nothing, type CSSResultGroup, type SVGTemplateResult, type TemplateResult } from 'lit';
import { property, state } from 'lit/decorators.js';
import { findRestoreFocusTarget, handleKeydownFocusTrap } from './native-dialog-mixin.js';
import {
  buildBareAppUrl,
  detectInstallPlatform,
  getInstallGuidance,
  hasInstallGuidanceParam,
  isStandaloneDisplayMode,
  readBrowserPlatformSignals,
  readBrowserStandaloneSignals,
  stripInstallGuidanceParam,
  type GuidanceIcon,
  type InstallGuidance,
  type PlatformSignals,
} from './pwa-install-guidance.js';

/**
 * The browser's non-standard install-prompt event (not yet in lib.dom):
 * fired before the mini-infobar, cancelable to suppress it, and the
 * captured event is the only way to invoke the native install dialog.
 */
export interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed'; platform: string }>;
}

/** Injectable browser location/history seam so unit tests never mutate the test runner URL. */
export interface LocationHistoryAdapter {
  getHref(): string;
  getSearch(): string;
  replaceUrl(url: string): void;
}

const DEFAULT_LOCATION_ADAPTER: LocationHistoryAdapter = {
  getHref: () => window.location.href,
  getSearch: () => window.location.search,
  replaceUrl: (url: string) => {
    window.history.replaceState(null, '', url);
  },
};

function defaultHasUserActivation(): boolean {
  const nav = window.navigator as Navigator & { userActivation?: { isActive?: boolean } };
  return nav.userActivation?.isActive === true;
}

const COPIED_RESET_MS = 2000;
const DEFAULT_PROMPT_WAIT_MS = 400;

/** Coerce an unknown thrown value into an Error (never an opaque string). */
function toError(err: unknown, fallbackMessage: string): Error {
  if (err instanceof Error) return err;
  if (typeof err === 'string' && err !== '') return new Error(err);
  return new Error(fallbackMessage);
}

const GUIDANCE_ICONS: Record<GuidanceIcon, SVGTemplateResult> = {
  'ios-share': svg`
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M12 3v12" />
      <path d="M8 7l4-4 4 4" />
      <path d="M5 11v8a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-8" />
    </svg>
  `,
  'plus-square': svg`
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <rect x="3" y="3" width="18" height="18" rx="4" />
      <path d="M12 8v8" />
      <path d="M8 12h8" />
    </svg>
  `,
  'menu-vertical': svg`
    <svg width="18" height="18" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <circle cx="12" cy="5" r="2" />
      <circle cx="12" cy="12" r="2" />
      <circle cx="12" cy="19" r="2" />
    </svg>
  `,
  'install-desktop': svg`
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <rect x="2" y="4" width="20" height="14" rx="2" />
      <path d="M8 21h8" />
      <path d="M12 8v6" />
      <path d="M9.5 11.5L12 14l2.5-2.5" />
    </svg>
  `,
  'browser-safari': svg`
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="9" />
      <polygon points="15.5 8.5 13.5 13.5 8.5 15.5 10.5 10.5 15.5 8.5" fill="currentColor" stroke="none" />
    </svg>
  `,
};

function formatDialogTitle(guidance: InstallGuidance, appTitle: string): string {
  const trimmed = appTitle.trim();
  if (trimmed === '') {
    return guidance.heading;
  }
  switch (guidance.platform) {
    case 'ios-safari':
    case 'ios-chrome':
      return `Add “${trimmed}” to Home Screen`;
    case 'macos-safari':
      return `Add “${trimmed}” to Dock`;
    case 'ios-other':
      return `Open “${trimmed}” in Safari`;
    default:
      return `Install “${trimmed}”`;
  }
}

export class WikiPwaInstall extends LitElement {
  static override readonly styles: CSSResultGroup = css`
    :host {
      position: relative;
      display: inline-flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 6px;
      font-size: 12px;
      font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', 'Roboto', sans-serif;
    }

    button,
    a {
      box-sizing: border-box;
      margin: 0;
      font-family: inherit;
      font-size: 11px;
      line-height: 1.3;
      padding: 2px 4px;
      border-radius: 4px;
      cursor: pointer;
    }

    .a2hs-link {
      border: none;
      background: transparent;
      color: var(--color-text-muted, #71717a);
      text-decoration: none;
    }

    .a2hs-link:hover {
      color: var(--color-text-primary, #18181b);
      text-decoration: underline;
    }

    .installed-notice {
      color: var(--color-success, #16a34a);
      font-size: 12px;
      font-weight: 500;
      padding: 4px 0;
    }

    .install-error-note {
      color: var(--color-error, #dc3545);
      font-size: 12px;
      margin: 0;
    }

    dialog.guidance-dialog {
      padding: 0;
      border: 1px solid var(--color-border-default, #d4d4d8);
      border-radius: 14px;
      background: var(--color-surface-elevated, #ffffff);
      color: var(--color-text-primary, #18181b);
      box-shadow: var(--shadow-medium, 0 12px 32px rgba(0, 0, 0, 0.25));
      width: min(calc(100vw - 32px), 380px);
      max-height: calc(100dvh - 32px);
      overflow-y: auto;
      font-size: 14px;
      line-height: 1.45;
    }

    dialog.guidance-dialog::backdrop {
      background: var(--color-surface-overlay, rgba(0, 0, 0, 0.55));
      backdrop-filter: blur(3px);
    }

    .guidance-card {
      display: flex;
      flex-direction: column;
      gap: 14px;
      padding: 18px 20px 16px;
    }

    .guidance-header {
      display: flex;
      align-items: flex-start;
      justify-content: space-between;
      gap: 12px;
    }

    .guidance-title-group {
      display: flex;
      flex-direction: column;
      gap: 4px;
      min-width: 0;
    }

    .guidance-title {
      margin: 0;
      font-size: 17px;
      font-weight: 650;
      line-height: 1.25;
      color: var(--color-text-primary, #18181b);
    }

    .guidance-platform-badge {
      display: inline-block;
      align-self: flex-start;
      font-size: 11px;
      font-weight: 600;
      padding: 2px 8px;
      border-radius: 999px;
      background: var(--color-surface-sunken, #f4f4f5);
      color: var(--color-text-secondary, #52525b);
      border: 1px solid var(--color-border-subtle, #e4e4e7);
    }

    .guidance-close-button {
      flex-shrink: 0;
      width: 30px;
      height: 30px;
      padding: 0;
      border: none;
      border-radius: 8px;
      background: transparent;
      color: var(--color-text-secondary, #52525b);
      font-size: 20px;
      line-height: 1;
      display: inline-flex;
      align-items: center;
      justify-content: center;
    }

    .guidance-close-button:hover {
      background: var(--color-hover-overlay, rgba(0, 0, 0, 0.06));
      color: var(--color-text-primary, #18181b);
    }

    .guidance-summary,
    .guidance-preparing {
      margin: 0;
      font-size: 13px;
      color: var(--color-text-secondary, #52525b);
    }

    .dialog-install-button {
      width: 100%;
      padding: 10px 16px;
      font-size: 14px;
      font-weight: 600;
      border-radius: 10px;
      border: 1px solid var(--color-action-confirm, #007bff);
      background: var(--color-action-confirm, #007bff);
      color: #ffffff;
    }

    .dialog-install-button:hover {
      background: var(--color-action-confirm-hover, #0056b3);
    }

    .guidance-steps {
      list-style: none;
      margin: 0;
      padding: 0;
      display: flex;
      flex-direction: column;
      gap: 10px;
    }

    .guidance-step {
      display: flex;
      align-items: flex-start;
      gap: 10px;
      padding: 10px 12px;
      border-radius: 10px;
      background: var(--color-surface-sunken, #f8f9fa);
      border: 1px solid var(--color-border-subtle, #e4e4e7);
    }

    .guidance-step-num {
      flex-shrink: 0;
      width: 22px;
      height: 22px;
      border-radius: 50%;
      background: var(--color-action-confirm, #007bff);
      color: #ffffff;
      font-size: 12px;
      font-weight: 700;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      margin-top: 1px;
    }

    .guidance-step-icon {
      flex-shrink: 0;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      color: var(--color-action-confirm, #007bff);
      margin-top: 2px;
    }

    .guidance-step-icon svg {
      display: block;
      width: 18px;
      height: 18px;
    }

    .guidance-step-text {
      font-size: 13px;
      color: var(--color-text-primary, #18181b);
    }

    .guidance-note {
      margin: 0;
      font-size: 12px;
      color: var(--color-text-muted, #71717a);
    }

    .guidance-copy-button {
      align-self: flex-start;
      padding: 7px 12px;
      font-size: 12px;
      font-weight: 600;
      border-radius: 8px;
      border: 1px solid var(--color-border-default, #d4d4d8);
      background: var(--color-surface-primary, #ffffff);
      color: var(--color-text-primary, #18181b);
    }

    .guidance-copy-button:hover {
      background: var(--color-surface-sunken, #f4f4f5);
    }

    .other-platforms {
      font-size: 12px;
      color: var(--color-text-muted, #71717a);
      border-top: 1px solid var(--color-border-subtle, #e4e4e7);
      padding-top: 10px;
    }

    .other-platforms summary {
      cursor: pointer;
      font-weight: 500;
    }

    .other-platforms ul,
    .other-platforms ol {
      margin: 8px 0 0;
      padding-left: 18px;
      display: flex;
      flex-direction: column;
      gap: 4px;
    }

    .guidance-footer {
      display: flex;
      justify-content: flex-end;
      padding-top: 4px;
    }

    .guidance-done-button {
      padding: 8px 18px;
      font-size: 13px;
      font-weight: 600;
      border-radius: 8px;
      border: 1px solid var(--color-border-default, #d4d4d8);
      background: var(--color-action-secondary-bg, #ffffff);
      color: var(--color-text-primary, #18181b);
    }

    .guidance-done-button:hover {
      background: var(--color-action-secondary-hover-bg, #f4f4f5);
    }
  `;

  /** Page identifier this install targets (bare URL: /<page>/bare). */
  @property({ type: String })
  declare page: string;

  /** Human-readable app title shown in the install dialog. */
  @property({ type: String, attribute: 'app-title' })
  declare appTitle: string;

  /**
   * How long the Installed confirmation shows before the component hides
   * itself. Injectable so tests run the elapse path with 0 (no fake timers).
   */
  @property({ type: Number, attribute: 'confirmation-ms' })
  declare confirmationMs: number;

  /**
   * How long Chromium platforms wait for `beforeinstallprompt` on `/bare?install=1`
   * before showing manual install instructions. Injectable for deterministic tests.
   */
  @property({ type: Number, attribute: 'prompt-wait-ms' })
  declare promptWaitMs: number;

  /** Bare-app mode: no wiki chrome links, no toolbar install buttons. */
  @property({ type: Boolean, reflect: true })
  declare bare: boolean;

  /** Optional platform signal override for deterministic testing. */
  @property({ attribute: false })
  declare platformSignals: PlatformSignals | undefined;

  /** Injectable location/history adapter for reading and stripping `?install=1`. */
  @property({ attribute: false })
  declare locationAdapter: LocationHistoryAdapter;

  /** Injectable check for live browser user activation before auto-invoking prompt(). */
  @property({ attribute: false })
  declare hasUserActivation: () => boolean;

  /** The captured beforeinstallprompt event (one-shot, cleared on use). */
  @state()
  declare private deferredPrompt: BeforeInstallPromptEvent | null;

  /** True when bare mode was opened with `?install=1`. */
  @state()
  declare private installFlowActive: boolean;

  /** True briefly on Chromium while waiting for `beforeinstallprompt` after navigation. */
  @state()
  declare private waitingForNativePrompt: boolean;

  /** True from install success until the brief confirmation elapses. */
  @state()
  declare private installed: boolean;

  /** Set when the brief "Installed" confirmation timer fires. */
  @state()
  declare private installedSettled: boolean;

  /** Whether the install modal dialog is open (bare mode `?install=1` only). */
  @state()
  declare private guidanceOpen: boolean;

  /** Brief confirmation after copying the clean bare app URL. */
  @state()
  declare private copiedLink: boolean;

  /**
   * Install-path failure (prompt() call). Kept as an Error until the render
   * edge extracts .message — never an opaque string, never console-only.
   */
  @state()
  declare private installError: Error | null;

  private installedTimer: number | null = null;
  private copiedTimer: number | null = null;
  private promptWaitTimer: number | null = null;
  private previouslyFocusedElement: Element | null = null;
  private checkedInitialInstallQuery = false;

  constructor() {
    super();
    this.page = '';
    this.appTitle = '';
    this.bare = false;
    this.confirmationMs = 3000;
    this.promptWaitMs = DEFAULT_PROMPT_WAIT_MS;
    this.platformSignals = undefined;
    this.locationAdapter = DEFAULT_LOCATION_ADAPTER;
    this.hasUserActivation = defaultHasUserActivation;
    this.deferredPrompt = null;
    this.installFlowActive = false;
    this.waitingForNativePrompt = false;
    this.installed = false;
    this.installedSettled = false;
    this.guidanceOpen = false;
    this.copiedLink = false;
    this.installError = null;
  }

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener('beforeinstallprompt', this.handleBeforeInstallPrompt);
    window.addEventListener('appinstalled', this.handleAppInstalled);
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback();
    window.removeEventListener('beforeinstallprompt', this.handleBeforeInstallPrompt);
    window.removeEventListener('appinstalled', this.handleAppInstalled);
    this.clearInstalledTimer();
    this.clearCopiedTimer();
    this.clearPromptWaitTimer();
    const dialog = this.shadowRoot?.querySelector<HTMLDialogElement>('dialog.guidance-dialog');
    if (dialog?.open) {
      dialog.close();
    }
    this.previouslyFocusedElement = null;
  }

  override willUpdate(changedProperties: Map<PropertyKey, unknown>): void {
    super.willUpdate(changedProperties);
    if (this.bare && !this.checkedInitialInstallQuery) {
      this.maybeOpenGuidanceFromQuery();
    }
  }

  override updated(changedProperties: Map<PropertyKey, unknown>): void {
    super.updated(changedProperties);
    if (changedProperties.has('guidanceOpen')) {
      this.syncDialogState();
    }
  }

  private maybeOpenGuidanceFromQuery(): void {
    if (!this.bare || this.checkedInitialInstallQuery) return;
    this.checkedInitialInstallQuery = true;

    const search = this.locationAdapter.getSearch();
    if (!hasInstallGuidanceParam(search)) return;

    this.stripInstallParamFromUrl();
    if (this.isStandaloneDisplay()) return;

    this.installFlowActive = true;
    const guidance = this.resolveGuidance();
    if (guidance.supportsNativePrompt && this.deferredPrompt == null && this.promptWaitMs > 0) {
      this.waitingForNativePrompt = true;
      this.promptWaitTimer = window.setTimeout(() => {
        this.promptWaitTimer = null;
        this.waitingForNativePrompt = false;
      }, this.promptWaitMs);
    }
    this.openGuidance();
  }

  private stripInstallParamFromUrl(): void {
    try {
      const cleanUrl = stripInstallGuidanceParam(this.locationAdapter.getHref());
      this.locationAdapter.replaceUrl(cleanUrl);
    } catch {
      // Ignore history/URL errors in restricted contexts.
    }
  }

  private syncDialogState(): void {
    const dialog = this.shadowRoot?.querySelector<HTMLDialogElement>('dialog.guidance-dialog');
    if (!dialog) return;

    if (this.guidanceOpen && !dialog.open && this.isConnected) {
      let focused: Element | null = document.activeElement;
      while (focused?.shadowRoot?.activeElement) {
        focused = focused.shadowRoot.activeElement;
      }
      this.previouslyFocusedElement = focused;
      dialog.showModal();
    } else if (!this.guidanceOpen && dialog.open) {
      const restoreTarget = findRestoreFocusTarget(this.previouslyFocusedElement);
      dialog.close();
      restoreTarget?.focus();
      this.previouslyFocusedElement = null;
    }
  }

  private isEligibleForNativePromptCapture(): boolean {
    if (!this.bare || this.installed) return false;
    return this.installFlowActive || hasInstallGuidanceParam(this.locationAdapter.getSearch());
  }

  private readonly handleBeforeInstallPrompt = (event: Event): void => {
    // Only capture beforeinstallprompt in bare mode when the user explicitly
    // entered via /<page>/bare?install=1 so normal /bare stays chrome-free
    // and never suppresses the browser's own install affordance.
    if (!this.isEligibleForNativePromptCapture()) return;
    event.preventDefault();
    this.clearPromptWaitTimer();
    this.waitingForNativePrompt = false;
    // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- browser install-prompt event type is not in lib.dom
    this.deferredPrompt = event as BeforeInstallPromptEvent;

    // Chrome requires transient user activation for prompt(). If activation is
    // live, trigger the native install dialog right away; otherwise the open
    // modal presents a single-click "Install App" button that invokes it.
    if (this.hasUserActivation()) {
      void this.handleInstallClick(true);
    }
  };

  private readonly handleAppInstalled = (): void => {
    if (!this.bare || !this.installFlowActive) return;
    this.markInstalled();
  };

  private openGuidance(): void {
    this.guidanceOpen = true;
  }

  private readonly closeGuidance = (): void => {
    this.clearPromptWaitTimer();
    this.waitingForNativePrompt = false;
    this.guidanceOpen = false;
  };

  private readonly handleDialogCancel = (event: Event): void => {
    event.preventDefault();
    this.closeGuidance();
  };

  private readonly handleDialogBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) {
      this.closeGuidance();
    }
  };

  private readonly handleDialogKeydown = (event: KeyboardEvent): void => {
    handleKeydownFocusTrap(this.shadowRoot, event);
  };

  private async handleCopyAppLink(): Promise<void> {
    if (this.page === '') return;
    const cleanUrl = new URL(buildBareAppUrl(this.page), this.locationAdapter.getHref()).href;
    try {
      await navigator.clipboard.writeText(cleanUrl);
      this.copiedLink = true;
      this.clearCopiedTimer();
      this.copiedTimer = window.setTimeout(() => {
        this.copiedTimer = null;
        this.copiedLink = false;
      }, COPIED_RESET_MS);
    } catch (err) {
      this.installError = toError(err, 'could not copy app link');
    }
  }

  /** Invoke the native install dialog; accepted → Installed, dismissed → close cleanly. */
  private async handleInstallClick(autoTriggered = false): Promise<void> {
    const promptEvent = this.deferredPrompt;
    if (promptEvent == null) return;
    // The browser consumes the deferred prompt once prompt() is accepted by the UA.
    this.deferredPrompt = null;
    this.installError = null;
    try {
      await promptEvent.prompt();
      const choice = await promptEvent.userChoice;
      if (choice.outcome === 'accepted') {
        this.markInstalled();
      } else {
        this.closeGuidance();
      }
    } catch (err) {
      if (autoTriggered && err instanceof DOMException && err.name === 'NotAllowedError') {
        // Browser refused automatic prompt() without a fresh click on the new
        // document: keep the prompt event so the user can click Install App.
        this.deferredPrompt = promptEvent;
        return;
      }
      this.installError = toError(err, 'native install prompt failed');
    }
  }

  private markInstalled(): void {
    this.installed = true;
    this.deferredPrompt = null;
    this.clearPromptWaitTimer();
    this.waitingForNativePrompt = false;
    this.guidanceOpen = false;
    this.clearInstalledTimer();
    if (this.confirmationMs <= 0) {
      this.installedSettled = true;
      return;
    }
    this.installedTimer = window.setTimeout(() => {
      this.installedTimer = null;
      this.installedSettled = true;
    }, this.confirmationMs);
  }

  private clearInstalledTimer(): void {
    if (this.installedTimer !== null) {
      clearTimeout(this.installedTimer);
      this.installedTimer = null;
    }
  }

  private clearCopiedTimer(): void {
    if (this.copiedTimer !== null) {
      clearTimeout(this.copiedTimer);
      this.copiedTimer = null;
    }
  }

  private clearPromptWaitTimer(): void {
    if (this.promptWaitTimer !== null) {
      clearTimeout(this.promptWaitTimer);
      this.promptWaitTimer = null;
    }
  }

  private isStandaloneDisplay(): boolean {
    return isStandaloneDisplayMode(readBrowserStandaloneSignals());
  }

  private resolveGuidance(): InstallGuidance {
    const signals = this.platformSignals ?? readBrowserPlatformSignals();
    return getInstallGuidance(detectInstallPlatform(signals));
  }

  override render(): TemplateResult | typeof nothing {
    // Already installed as a standalone app: nothing left to offer.
    if (this.isStandaloneDisplay()) return nothing;
    if (!this.bare) {
      return this.renderWikiChromeLink();
    }
    // Normal /bare visit without ?install=1, or post-install settle.
    if (!this.installFlowActive || this.installedSettled) {
      return nothing;
    }
    return html`
      ${this.installed ? html`<span class="installed-notice" role="status">Installed</span>` : nothing}
      ${this.renderGuidanceDialog()}
    `;
  }

  private renderWikiChromeLink(): TemplateResult | typeof nothing {
    if (this.page === '') return nothing;
    const installHref = buildBareAppUrl(this.page, { openInstallGuidance: true });
    const guidance = this.resolveGuidance();
    return html`<a class="a2hs-link" href="${installHref}">${guidance.actionLabel}</a>`;
  }

  private renderGuidanceDialog(): TemplateResult {
    if (!this.guidanceOpen) {
      return html`<dialog class="guidance-dialog"></dialog>`;
    }

    const guidance = this.resolveGuidance();
    const title = formatDialogTitle(guidance, this.appTitle);

    return html`
      <dialog
        class="guidance-dialog"
        aria-labelledby="pwa-guidance-title"
        @cancel=${this.handleDialogCancel}
        @click=${this.handleDialogBackdropClick}
        @keydown=${this.handleDialogKeydown}
      >
        <div class="guidance-card">
          <div class="guidance-header">
            <div class="guidance-title-group">
              <h2 class="guidance-title" id="pwa-guidance-title">${title}</h2>
              <span class="guidance-platform-badge">${guidance.platformLabel}</span>
            </div>
            <button
              type="button"
              class="guidance-close-button"
              aria-label="Close"
              @click=${this.closeGuidance}
            >&times;</button>
          </div>

          ${this.renderDialogBody(guidance)}

          ${this.installError != null
            ? html`<p class="install-error-note" role="status">${this.installError.message}</p>`
            : nothing}

          <div class="guidance-footer">
            <button
              type="button"
              class="guidance-done-button"
              @click=${this.closeGuidance}
            >${this.deferredPrompt != null ? 'Not now' : 'Got it'}</button>
          </div>
        </div>
      </dialog>
    `;
  }

  private renderDialogBody(guidance: InstallGuidance): TemplateResult {
    if (this.deferredPrompt != null) {
      return html`
        <p class="guidance-summary">Install this app for a standalone, app-only window.</p>
        <button
          type="button"
          class="dialog-install-button"
          autofocus
          @click=${() => void this.handleInstallClick()}
        >Install App</button>
        <details class="other-platforms">
          <summary>Install manually instead</summary>
          <ol>
            ${guidance.steps.map((step) => html`<li>${step.text}</li>`)}
          </ol>
        </details>
      `;
    }

    if (this.waitingForNativePrompt) {
      return html`<p class="guidance-preparing" role="status">Preparing installer…</p>`;
    }

    return html`
      <p class="guidance-summary">${guidance.summary}</p>

      <ol class="guidance-steps">
        ${guidance.steps.map(
          (step, idx) => html`
            <li class="guidance-step">
              <span class="guidance-step-num" aria-hidden="true">${idx + 1}</span>
              ${step.icon != null
                ? html`<span class="guidance-step-icon">${GUIDANCE_ICONS[step.icon]}</span>`
                : nothing}
              <span class="guidance-step-text">${step.text}</span>
            </li>
          `,
        )}
      </ol>

      ${this.renderCopyLinkButton(guidance)}

      ${guidance.note != null
        ? html`<p class="guidance-note">${guidance.note}</p>`
        : nothing}

      ${guidance.platform !== 'generic'
        ? html`
            <details class="other-platforms">
              <summary>Using a different browser?</summary>
              <ul>
                <li><strong>iPhone &amp; iPad (Safari):</strong> Share &rsaquo; Add to Home Screen</li>
                <li><strong>Mac (Safari):</strong> File &rsaquo; Add to Dock</li>
                <li><strong>Android &amp; desktop (Chrome/Edge):</strong> menu &rsaquo; Install app / Add to Home screen</li>
              </ul>
            </details>
          `
        : nothing}
    `;
  }

  private renderCopyLinkButton(guidance: InstallGuidance): TemplateResult | typeof nothing {
    if (guidance.offerCopyLink !== true || this.page === '') {
      return nothing;
    }
    const label = this.copiedLink ? 'Link copied' : 'Copy app link';
    return html`
      <button
        type="button"
        class="guidance-copy-button"
        @click=${() => void this.handleCopyAppLink()}
      >${label}</button>
    `;
  }
}

customElements.define('wiki-pwa-install', WikiPwaInstall);

declare global {
  interface HTMLElementTagNameMap {
    'wiki-pwa-install': WikiPwaInstall;
  }
}
