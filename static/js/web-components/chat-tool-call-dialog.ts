import { LitElement, html, css, nothing } from 'lit';
import { property } from 'lit/decorators.js';
import { NativeDialogMixin, findRestoreFocusTarget } from './native-dialog-mixin.js';
import { dialogStyles } from './shared-styles.js';
import type { ToolCallState } from './page-chat-panel.js';

const ONE_DAY_MS = 86_400_000;

export interface FormattedStartTime {
  display: string;
  iso: string;
}

export function isLiveToolCallStatus(status: string): boolean {
  return status === 'pending' || status === 'in_progress' || status === 'running';
}

export function toolCallStatusIcon(status: string): string {
  switch (status) {
    case 'pending': return '•';
    case 'in_progress':
    case 'running': return '⏳';
    case 'completed': return '✅';
    case 'failed': return '❌';
    default: return '•';
  }
}

export function toolCallStatusLabel(status: string): string {
  switch (status) {
    case 'pending': return 'Pending';
    case 'in_progress':
    case 'running': return 'Running';
    case 'completed': return 'Completed';
    case 'failed': return 'Failed';
    default: return status;
  }
}

export function toolCallKindGlyph(kind: string): string {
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

export function formatElapsedMs(elapsedMs: number): string {
  const elapsedSec = Math.floor(elapsedMs / 1000);
  if (elapsedSec < 60) {
    return `${elapsedSec}s`;
  }
  const elapsedMin = Math.floor(elapsedSec / 60);
  const remainingSec = elapsedSec % 60;
  return `${elapsedMin}m${remainingSec}s`;
}

export function formatCompletedDurationMs(durationMs: number): string {
  if (durationMs < 1000) {
    return `${Math.round(durationMs)}ms`;
  }
  return formatElapsedMs(durationMs);
}

export function formatToolDuration(tc: ToolCallState, nowMs: number): string {
  if (isLiveToolCallStatus(tc.status)) {
    // startedAtMs is absent (or 0 in real time) for historical tool calls
    // without a start timestamp; only format elapsed when we have a sane value
    // so we never render "NaNs" or epoch-1970 offsets.
    const hasValidStart = typeof tc.startedAtMs === 'number'
      && Number.isFinite(tc.startedAtMs)
      && (tc.startedAtMs > 0 || (tc.startedAtMs === 0 && nowMs < ONE_DAY_MS));
    if (!hasValidStart) return '';
    const elapsedMs = nowMs - tc.startedAtMs;
    if (!Number.isFinite(elapsedMs) || elapsedMs < 0) return '';
    return formatElapsedMs(elapsedMs);
  }

  if (
    typeof tc.startedAtMs === 'number'
    && tc.startedAtMs > 0
    && tc.completedAtMs !== null
    && typeof tc.completedAtMs === 'number'
  ) {
    const durationMs = tc.completedAtMs - tc.startedAtMs;
    if (Number.isFinite(durationMs) && durationMs >= 0) {
      return formatCompletedDurationMs(durationMs);
    }
  }
  return '';
}

export function formatToolStartTime(startedAtMs: number, nowMs: number): FormattedStartTime | null {
  if (typeof startedAtMs !== 'number' || !Number.isFinite(startedAtMs) || startedAtMs <= ONE_DAY_MS) {
    return null;
  }
  const startDate = new Date(startedAtMs);
  const nowDate = new Date(nowMs);
  const sameDay = startDate.getFullYear() === nowDate.getFullYear()
    && startDate.getMonth() === nowDate.getMonth()
    && startDate.getDate() === nowDate.getDate();

  const display = sameDay
    ? startDate.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
    : startDate.toLocaleString([], {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    });

  return {
    display,
    iso: startDate.toISOString(),
  };
}

export function formatStructuredPayload(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      return raw;
    }
  }
  return raw;
}

export function hasInspectablePayload(tc: ToolCallState): boolean {
  return Boolean(
    (tc.arguments ?? '').trim()
    || (tc.result ?? '').trim()
    || (tc.errorMessage ?? '').trim()
    || (tc.detail ?? '').trim(),
  );
}

const componentCSS = css`
  dialog.tool-call-dialog {
    padding: 0;
    border: 1px solid var(--color-border-default);
    border-radius: 10px;
    background: var(--color-surface-elevated);
    color: var(--color-text-primary);
    width: min(92vw, 680px);
    max-width: 680px;
    max-height: 85vh;
    flex-direction: column;
    box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
    overflow: hidden;
  }

  dialog.tool-call-dialog.failed {
    border-color: rgba(220, 53, 69, 0.55);
  }

  dialog.tool-call-dialog::backdrop {
    background: rgba(0, 0, 0, 0.6);
    backdrop-filter: blur(2px);
  }

  .dialog-header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 14px 18px;
    border-bottom: 1px solid var(--color-border-subtle);
    flex-shrink: 0;
  }

  .dialog-header.failed {
    background: rgba(220, 53, 69, 0.1);
    border-bottom-color: rgba(220, 53, 69, 0.35);
  }

  .dialog-heading {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    min-width: 0;
    flex: 1;
  }

  .kind-glyph {
    font-size: 1rem;
    line-height: 1.35;
    flex-shrink: 0;
  }

  .dialog-title {
    margin: 0;
    font-size: 0.98rem;
    font-weight: 600;
    line-height: 1.35;
    color: var(--color-text-primary);
    overflow-wrap: anywhere;
    word-break: break-word;
    user-select: text;
    -webkit-user-select: text;
  }

  .dialog-close-btn {
    background: none;
    border: 1px solid transparent;
    border-radius: 6px;
    color: var(--color-text-muted);
    cursor: pointer;
    font-size: 1.25rem;
    line-height: 1;
    padding: 4px 8px;
    flex-shrink: 0;
    min-width: 32px;
    min-height: 32px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .dialog-close-btn:hover {
    color: var(--color-text-primary);
    background: var(--color-hover-overlay, rgba(255, 255, 255, 0.1));
  }

  .dialog-close-btn:focus-visible {
    outline: 2px solid var(--color-border-focus, #58a6ff);
    outline-offset: 1px;
  }

  .tool-call-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 10px 18px;
    border-bottom: 1px solid var(--color-border-subtle);
    background: var(--color-surface-primary);
    font-size: 0.78rem;
    color: var(--color-text-secondary);
    flex-shrink: 0;
    user-select: text;
    -webkit-user-select: text;
  }

  .status-badge {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 8px;
    border-radius: 12px;
    font-size: 0.72rem;
    font-weight: 600;
    border: 1px solid var(--color-border-subtle);
    background: var(--color-surface-elevated);
    color: var(--color-text-primary);
  }

  .status-badge.status-live {
    border-color: var(--color-border-focus, #58a6ff);
    background: rgba(91, 155, 213, 0.14);
  }

  .status-badge.status-completed {
    border-color: var(--color-success, #3fb950);
    background: var(--color-success-bg, #0d2b12);
    color: var(--color-success-text, #75b798);
  }

  .status-badge.status-failed {
    border-color: var(--color-error, #f85149);
    background: var(--color-error-bg, #2c0b0e);
    color: var(--color-error-text, #ea868f);
  }

  .tool-call-timing {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }

  .tool-call-timing-item {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .tool-call-timing-label {
    color: var(--color-text-muted);
  }

  .tool-call-start-time,
  .tool-call-timing-duration {
    color: var(--color-text-primary);
    font-weight: 500;
  }

  .content {
    flex: 1;
    min-height: 0;
    padding: 16px 18px;
    overflow-y: auto;
    overscroll-behavior: contain;
    -webkit-overflow-scrolling: touch;
    display: flex;
    flex-direction: column;
    gap: 14px;
    user-select: text;
    -webkit-user-select: text;
  }

  .content:focus-visible {
    outline: 2px solid var(--color-border-focus, #58a6ff);
    outline-offset: -2px;
  }

  .tool-call-section {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .tool-call-section-label {
    font-size: 0.7rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--color-text-muted);
  }

  .tool-call-section-label.error {
    color: var(--color-error, #f85149);
  }

  .tool-call-code {
    margin: 0;
    padding: 10px 12px;
    border-radius: 6px;
    background: var(--color-surface-sunken, rgba(0, 0, 0, 0.25));
    border: 1px solid var(--color-border-subtle);
    color: var(--color-text-primary);
    font-family: ui-monospace, 'SFMono-Regular', 'SF Mono', 'Monaco', 'Inconsolata', 'Roboto Mono', monospace;
    font-size: 0.8rem;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    word-break: break-word;
    user-select: text;
    -webkit-user-select: text;
  }

  .tool-call-code.error {
    color: var(--color-error-text, #ff8585);
    background: var(--color-error-bg, rgba(220, 53, 69, 0.14));
    border-color: rgba(220, 53, 69, 0.45);
  }

  .tool-call-empty {
    color: var(--color-text-muted);
    font-style: italic;
    font-size: 0.84rem;
    padding: 8px 0;
  }

  .footer {
    display: flex;
    justify-content: flex-end;
    padding: 12px 18px;
    border-top: 1px solid var(--color-border-subtle);
    flex-shrink: 0;
  }

  .dialog-footer-close-btn {
    padding: 8px 16px;
    font-size: 0.84rem;
    font-weight: 500;
    border-radius: 6px;
  }

  .dialog-footer-close-btn:focus-visible {
    outline: 2px solid var(--color-border-focus, #58a6ff);
    outline-offset: 1px;
  }
`;

// Placed after dialogStyles(...) so it overrides responsiveCSS's full-bleed
// 100dvh dialog rule with a near-full-screen bottom sheet that keeps a dimmed
// backdrop tap strip at the top on phones.
const mobileSheetCSS = css`
  @media (max-width: 768px) {
    :host([open]) {
      height: auto;
    }

    dialog.tool-call-dialog {
      width: 100%;
      max-width: none;
      height: 92dvh;
      max-height: 92dvh;
      margin: auto 0 0 0;
      inset: auto 0 0 0;
      border-radius: 12px 12px 0 0;
      border-left: none;
      border-right: none;
      border-bottom: none;
    }

    .dialog-header {
      padding: 12px 16px;
    }

    .tool-call-meta {
      padding: 8px 16px;
    }

    .content {
      padding: 14px 16px;
    }

    .footer {
      padding: 10px 16px;
      padding-bottom: max(12px, env(safe-area-inset-bottom));
    }
  }
`;

/**
 * ChatToolCallDialog - Modal dialog inspecting a single tool call's metadata
 * and full untruncated payload (arguments, result, errorMessage, detail).
 *
 * Reuses the house NativeDialogMixin + dialogStyles pattern with a near-full-screen
 * bottom sheet on mobile viewports and a centered modal panel on desktop.
 *
 * @fires dialog-close - Dispatched when the user dismisses the dialog.
 */
export class ChatToolCallDialog extends NativeDialogMixin(LitElement) {
  static override readonly styles = [
    ...dialogStyles(componentCSS),
    mobileSheetCSS,
  ];

  // Always treat assignments as changed so in-place mutations from live
  // AG-UI streaming updates re-render the open modal immediately.
  @property({ attribute: false, hasChanged: () => true })
  declare toolCall: ToolCallState | null;

  @property({ type: Number })
  declare nowMs: number;

  @property({ attribute: false })
  declare returnFocusTarget: HTMLElement | null;

  private _mousedownInsideContent = false;
  private _savedReturnFocusTarget: HTMLElement | null = null;

  constructor() {
    super();
    this.toolCall = null;
    this.nowMs = Date.now();
    this.returnFocusTarget = null;
  }

  override updated(changedProperties: Map<PropertyKey, unknown>): void {
    const isOpening = changedProperties.has('open') && this.open;
    const isClosing = changedProperties.get('open') === true && !this.open;

    // On touch devices / Safari, tapping a button does not always focus it,
    // leaving a previously focused composer input as activeElement. Focus the
    // originating chip right before NativeDialogMixin captures activeElement and
    // calls showModal() so closing never briefly hops back to an input element.
    if (isOpening && this.returnFocusTarget) {
      const target = findRestoreFocusTarget(this.returnFocusTarget);
      if (target && !this._isDeepActiveElement(target)) {
        target.focus();
      }
    }

    const explicitRestoreTarget = isClosing
      ? findRestoreFocusTarget(this._savedReturnFocusTarget)
      : null;

    super.updated(changedProperties);

    if (isOpening) {
      this._savedReturnFocusTarget = this.returnFocusTarget;
      const dialog = this.shadowRoot?.querySelector('dialog');
      if (dialog?.open && !dialog.contains(this.shadowRoot?.activeElement ?? null)) {
        this.shadowRoot?.querySelector<HTMLButtonElement>('.dialog-close-btn')?.focus();
      }
    } else if (isClosing) {
      this._savedReturnFocusTarget = null;
      if (explicitRestoreTarget && !this._isDeepActiveElement(explicitRestoreTarget)) {
        explicitRestoreTarget.focus();
      }
    }
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback();
    this._mousedownInsideContent = false;
    this._savedReturnFocusTarget = null;
  }

  protected _closeDialog(): void {
    if (!this.open) return;
    this._mousedownInsideContent = false;
    this.open = false;
    this.dispatchEvent(new CustomEvent('dialog-close'));
  }

  private _isDeepActiveElement(target: HTMLElement): boolean {
    let active: Element | null = document.activeElement;
    while (active?.shadowRoot?.activeElement) {
      active = active.shadowRoot.activeElement;
    }
    return active === target;
  }

  private readonly _handleDialogMousedown = (event: MouseEvent): void => {
    this._mousedownInsideContent = event.target !== event.currentTarget;
  };

  private readonly _handleDialogContentClick = (event: MouseEvent): void => {
    if (this._mousedownInsideContent) {
      this._mousedownInsideContent = false;
      return;
    }
    this._handleDialogClick(event);
  };

  private readonly _handleDialogKeydown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape' && this.open) {
      event.preventDefault();
      event.stopPropagation();
      this._closeDialog();
    }
  };

  private readonly _handleNativeClose = (): void => {
    // A close event is queued as a task, so a fast reopen (close, then
    // immediately re-activate a chip) can finish before the event for the
    // previous session is dispatched. The native dialog is open again by then;
    // treating that stale event as a dismissal would close the modal the user
    // just opened. Only mirror a native close that actually left it closed.
    const nativeDialog = this.shadowRoot?.querySelector('dialog');
    if (nativeDialog?.open) return;
    if (!this.open) return;
    const restoreTarget = findRestoreFocusTarget(this._savedReturnFocusTarget);
    this._savedReturnFocusTarget = null;
    this._closeDialog();
    if (restoreTarget && !this._isDeepActiveElement(restoreTarget)) {
      restoreTarget.focus();
    }
  };

  private readonly _handleCloseButtonClick = (): void => {
    this._closeDialog();
  };

  private _statusBadgeClass(status: string, isFailed: boolean): string {
    if (isFailed) return 'status-badge status-failed';
    if (isLiveToolCallStatus(status)) return 'status-badge status-live';
    if (status === 'completed') return 'status-badge status-completed';
    return 'status-badge';
  }

  private _renderTiming(startTime: FormattedStartTime | null, durationText: string, isLive: boolean) {
    if (!startTime && !durationText) return nothing;
    return html`
      <div class="tool-call-timing">
        ${startTime
          ? html`<span class="tool-call-timing-item">
              <span class="tool-call-timing-label">Started</span>
              <time class="tool-call-start-time" datetime=${startTime.iso}>${startTime.display}</time>
            </span>`
          : nothing}
        ${durationText
          ? html`<span class="tool-call-timing-item">
              <span class="tool-call-timing-label">${isLive ? 'Elapsed' : 'Duration'}</span>
              <span class="tool-call-timing-duration">${durationText}</span>
            </span>`
          : nothing}
      </div>
    `;
  }

  private _renderBody(tc: ToolCallState) {
    const formattedArgs = tc.arguments ? formatStructuredPayload(tc.arguments) : '';
    const formattedResult = tc.result ? formatStructuredPayload(tc.result) : '';
    const errorText = tc.errorMessage ? formatStructuredPayload(tc.errorMessage) : '';
    const showResult = Boolean(formattedResult) && formattedResult !== errorText;
    const formattedDetail = tc.detail ? formatStructuredPayload(tc.detail) : '';
    const showDetail = Boolean(formattedDetail)
      && formattedDetail !== formattedArgs
      && formattedDetail !== formattedResult
      && formattedDetail !== errorText;

    const hasAnyPayload = Boolean(formattedArgs || showResult || errorText || showDetail);

    if (!hasAnyPayload) {
      return html`<div class="tool-call-empty">No inspectable payload recorded for this call.</div>`;
    }

    return html`
      ${formattedArgs
        ? html`<section class="tool-call-section">
            <div class="tool-call-section-label">Arguments</div>
            <pre class="tool-call-code tool-call-arguments">${formattedArgs}</pre>
          </section>`
        : nothing}
      ${showResult
        ? html`<section class="tool-call-section">
            <div class="tool-call-section-label">Result</div>
            <pre class="tool-call-code tool-call-output">${formattedResult}</pre>
          </section>`
        : nothing}
      ${errorText
        ? html`<section class="tool-call-section">
            <div class="tool-call-section-label error">Error</div>
            <pre class="tool-call-code error tool-call-error">${errorText}</pre>
          </section>`
        : nothing}
      ${showDetail
        ? html`<section class="tool-call-section">
            <div class="tool-call-section-label">Detail</div>
            <pre class="tool-call-code tool-call-detail">${formattedDetail}</pre>
          </section>`
        : nothing}
    `;
  }

  private _renderDialogContent(tc: ToolCallState, isFailed: boolean) {
    const isLive = isLiveToolCallStatus(tc.status);
    const kindGlyph = toolCallKindGlyph(tc.kind);
    const statusIcon = toolCallStatusIcon(tc.status);
    const statusLabel = toolCallStatusLabel(tc.status);
    const startTime = formatToolStartTime(tc.startedAtMs, this.nowMs);
    const durationText = formatToolDuration(tc, this.nowMs);
    const headerClass = isFailed ? 'dialog-header failed' : 'dialog-header';

    return html`
      <div class="${headerClass}">
        <div class="dialog-heading">
          ${kindGlyph ? html`<span class="kind-glyph" aria-hidden="true">${kindGlyph}</span>` : nothing}
          <h2 id="tool-call-dialog-title" class="dialog-title">${tc.title}</h2>
        </div>
        <button
          type="button"
          class="dialog-close-btn"
          aria-label="Close tool call details"
          title="Close"
          @click=${this._handleCloseButtonClick}
        >×</button>
      </div>
      <div class="tool-call-meta">
        <span class="${this._statusBadgeClass(tc.status, isFailed)}">
          <span class="status-icon" aria-hidden="true">${statusIcon}</span>
          <span>${statusLabel}</span>
        </span>
        ${this._renderTiming(startTime, durationText, isLive)}
      </div>
      <div class="content" tabindex="0">
        ${this._renderBody(tc)}
      </div>
      <div class="footer">
        <button
          type="button"
          class="button-base button-secondary dialog-footer-close-btn"
          @click=${this._handleCloseButtonClick}
        >Close</button>
      </div>
    `;
  }

  override render() {
    const tc = this.toolCall;
    const isFailed = Boolean(tc && (tc.status === 'failed' || Boolean(tc.errorMessage)));
    const dialogClass = isFailed ? 'tool-call-dialog failed system-font' : 'tool-call-dialog system-font';

    return html`
      <dialog
        class="${dialogClass}"
        data-tool-call-id=${tc?.toolCallId ?? ''}
        aria-labelledby="tool-call-dialog-title"
        @cancel=${this._handleDialogCancel}
        @close=${this._handleNativeClose}
        @mousedown=${this._handleDialogMousedown}
        @click=${this._handleDialogContentClick}
        @keydown=${this._handleDialogKeydown}
      >
        ${tc ? this._renderDialogContent(tc, isFailed) : nothing}
      </dialog>
    `;
  }
}

customElements.define('chat-tool-call-dialog', ChatToolCallDialog);

declare global {
  interface HTMLElementTagNameMap {
    'chat-tool-call-dialog': ChatToolCallDialog;
  }
}
