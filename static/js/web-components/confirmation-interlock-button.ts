import { html, css, LitElement, nothing } from 'lit';
import { property, state } from 'lit/decorators.js';
import { buttonCSS, foundationCSS, zIndexCSS } from './shared-styles.js';

const DEFAULT_DISARM_TIMEOUT_MS = 5000;

/**
 * Position for the confirmation popup relative to the trigger button.
 */
export type PopupPosition = 'auto' | 'left' | 'right';

/**
 * Timer provider interface for dependency injection.
 * Allows tests to control timer behavior deterministically.
 */
export interface TimerProvider {
  setTimeout(callback: () => void, delayMs: number): ReturnType<typeof globalThis.setTimeout>;
  clearTimeout(id: ReturnType<typeof globalThis.setTimeout>): void;
}

/**
 * Default timer provider using the runtime's global setTimeout/clearTimeout.
 */
export const defaultTimerProvider: TimerProvider = {
  setTimeout: (callback, delayMs) => globalThis.setTimeout(callback, delayMs),
  clearTimeout: (id) => globalThis.clearTimeout(id),
};

/**
 * ConfirmationInterlockButton - A reusable inline confirmation button
 *
 * This component transforms in place from a simple button to a confirmation prompt
 * with Yes/No options. Use it to confirm destructive or important actions inline
 * without a modal dialog.
 *
 * States:
 * - Normal: Shows `[label]` button
 * - Armed: Shows `[confirmLabel] [Yes] [No]`
 *
 * Events:
 * - `confirmed`: Dispatched when user clicks Yes
 * - `cancelled`: Dispatched when user clicks No
 *
 * Usage:
 * ```html
 * <confirmation-interlock-button
 *   label="Change"
 *   confirmLabel="Clear frontmatter?"
 *   yesLabel="Yes"
 *   noLabel="No"
 *   @confirmed=${this._handleConfirmed}
 * ></confirmation-interlock-button>
 * ```
 */
export class ConfirmationInterlockButton extends LitElement {
  static override readonly styles = [
    foundationCSS,
    buttonCSS,
    zIndexCSS,
    css`
      :host {
        display: inline-block;
        position: relative;
      }

      .confirm-label {
        font-size: 13px;
        font-weight: 500;
        color: var(--color-text-primary, #e9ecef);
        white-space: nowrap;
      }

      .button-yes {
        background: #28a745;
        color: white;
        border: 1px solid #28a745;
      }

      .button-yes:hover:not(:disabled) {
        background: #218838;
        border-color: #218838;
      }

      .button-no {
        background: #dc3545;
        color: white;
        border: 1px solid #dc3545;
      }

      .button-no:hover:not(:disabled) {
        background: #c82333;
        border-color: #c82333;
      }

      .confirm-buttons {
        display: inline-flex;
        gap: 4px;
      }

      .confirm-backdrop {
        position: fixed;
        inset: 0;
        z-index: var(--z-blocker);
        /* Semi-transparent blur to indicate click-to-dismiss */
        background: rgba(0, 0, 0, 0.15);
        backdrop-filter: blur(1px);
        cursor: pointer;
        /* Ensure touch events work on mobile */
        touch-action: manipulation;
        -webkit-tap-highlight-color: transparent;
      }

      .confirm-popup {
        position: absolute;
        top: 100%;
        margin-top: 4px;
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 8px 12px;
        background: var(--color-surface-elevated, #3d3d3d);
        border: 1px solid var(--color-border-default, #555);
        border-radius: 6px;
        box-shadow: var(--shadow-medium, 0 4px 12px rgba(0, 0, 0, 0.3));
        z-index: var(--z-blocker);
        white-space: nowrap;
        animation: popupFadeIn 0.15s ease-out;
      }

      /* Position variants - applied via class */
      .confirm-popup.position-left {
        left: 0;
      }

      .confirm-popup.position-right {
        right: 0;
      }

      @keyframes popupFadeIn {
        from {
          opacity: 0;
          transform: translateY(-4px);
        }
        to {
          opacity: 1;
          transform: translateY(0);
        }
      }
    `,
  ];

  @property({ type: String })
  declare label: string;

  @property({ type: String })
  declare confirmLabel: string;

  @property({ type: String })
  declare yesLabel: string;

  @property({ type: String })
  declare noLabel: string;

  @property({ type: Boolean, reflect: true })
  declare armed: boolean;

  @property({ type: Boolean, reflect: true })
  declare disabled: boolean;

  @property({ type: Number })
  declare disarmTimeoutMs: number;

  @property({ type: Object })
  declare timerProvider: TimerProvider;

  @property({ type: String })
  declare popupPosition: PopupPosition;

  @state()
  declare _computedPosition: 'left' | 'right';

  private _disarmTimerId: ReturnType<typeof globalThis.setTimeout> | undefined;
  private _previouslyFocusedElement: HTMLElement | null = null;

  constructor() {
    super();
    this.label = 'Confirm';
    this.confirmLabel = 'Are you sure?';
    this.yesLabel = 'Yes';
    this.noLabel = 'No';
    this.armed = false;
    this.disabled = false;
    this.disarmTimeoutMs = DEFAULT_DISARM_TIMEOUT_MS;
    this.timerProvider = defaultTimerProvider;
    this.popupPosition = 'auto';
    this._computedPosition = 'left';
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback();
    this._clearDisarmTimer();
  }

  private _clearDisarmTimer(): void {
    if (this._disarmTimerId !== undefined) {
      this.timerProvider.clearTimeout(this._disarmTimerId);
      this._disarmTimerId = undefined;
    }
  }

  private readonly _handleBackdropClick = (): void => {
    this.disarm();
  };

  private readonly _handlePopupKeydown = (e: KeyboardEvent): void => {
    switch (e.key) {
      case 'Escape':
        e.preventDefault();
        this._handleNoClick();
        break;
      case 'Enter':
        // Only intercept Enter when focus is not on a button (buttons handle Enter natively via click)
        if (!(e.target instanceof HTMLButtonElement)) {
          e.preventDefault();
          this._handleYesClick();
        }
        break;
      case 'Tab':
        this._trapFocus(e);
        break;
    }
  };

  /**
   * Traps keyboard focus within the confirmation popup.
   * Wraps Tab to the first focusable element when on the last, and
   * Shift+Tab to the last focusable element when on the first.
   */
  private _trapFocus(e: KeyboardEvent): void {
    const popup = this.shadowRoot?.querySelector('.confirm-popup');
    if (!popup) return;
    const focusableElements = Array.from(
      popup.querySelectorAll<HTMLElement>(
        'button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])'
      )
    );
    if (focusableElements.length === 0) return;
    const firstFocusable = focusableElements[0]!;
    const lastFocusable = focusableElements.at(-1)!;
    const activeEl = this.shadowRoot?.activeElement;
    if (e.shiftKey) {
      if (activeEl === firstFocusable) {
        e.preventDefault();
        lastFocusable.focus();
      }
    } else if (activeEl === lastFocusable) {
      e.preventDefault();
      firstFocusable.focus();
    }
  }

  /**
   * Finds the closest containing element that constrains overflow (dialog, modal, scrollable container).
   */
  private _findContainingBounds(): DOMRect {
    let element: Element | null = this.parentElement;

    while (element) {
      // Check for dialog elements
      if (element.tagName === 'DIALOG' ||
          element.getAttribute('role') === 'dialog' ||
          element.classList.contains('dialog') ||
          element.classList.contains('modal')) {
        return element.getBoundingClientRect();
      }

      // Check for elements with overflow that would clip content
      const style = getComputedStyle(element);
      if (style.overflow !== 'visible' ||
          style.overflowX !== 'visible' ||
          style.overflowY !== 'visible') {
        return element.getBoundingClientRect();
      }

      element = element.parentElement;
    }

    // Fall back to viewport
    return new DOMRect(0, 0, globalThis.innerWidth, globalThis.innerHeight);
  }

  /**
   * Estimates popup width based on actual content labels.
   * Uses approximate character width for the font.
   */
  private _estimatePopupWidth(): number {
    const charWidthPx = 7; // Approximate width per character at 13px font
    const buttonPaddingPx = 24; // Button horizontal padding (12px * 2)
    const buttonGapPx = 4; // Gap between buttons
    const popupPaddingPx = 24; // Popup horizontal padding (12px * 2)
    const labelGapPx = 8; // Gap between label and buttons
    const minWidthPx = 150;

    const labelWidth = this.confirmLabel.length * charWidthPx;
    const yesButtonWidth = this.yesLabel.length * charWidthPx + buttonPaddingPx;
    const noButtonWidth = this.noLabel.length * charWidthPx + buttonPaddingPx;
    const buttonsWidth = yesButtonWidth + noButtonWidth + buttonGapPx;

    const totalWidth = labelWidth + labelGapPx + buttonsWidth + popupPaddingPx;
    return Math.max(totalWidth, minWidthPx);
  }

  /**
   * Computes optimal popup position based on available space within containing bounds.
   */
  private _computePopupPosition(): 'left' | 'right' {
    if (this.popupPosition === 'left') return 'left';
    if (this.popupPosition === 'right') return 'right';

    // Auto mode: check available space within containing bounds
    const buttonRect = this.getBoundingClientRect();
    const containerBounds = this._findContainingBounds();
    const estimatedPopupWidth = this._estimatePopupWidth();

    // Calculate space on each side relative to the container
    const spaceOnRight = containerBounds.right - buttonRect.left;
    const spaceOnLeft = buttonRect.right - containerBounds.left;

    // Prefer left alignment, but switch to right if not enough space
    if (spaceOnRight >= estimatedPopupWidth) {
      return 'left';
    } else if (spaceOnLeft >= estimatedPopupWidth) {
      return 'right';
    }

    // Default to left if neither has enough space
    return 'left';
  }

  /**
   * Arms the button, showing the confirmation prompt.
   * Starts auto-disarm timer if disarmTimeoutMs > 0.
   * Moves focus to the yes button for keyboard accessibility.
   * No-op if the button is already armed (re-entrant guard).
   */
  public arm(): void {
    if (this.disabled) return;
    if (this.armed) return;
    const shadowActive = this.shadowRoot?.activeElement;
    const resolvedDocumentActive = document.activeElement;
    const lightActive = this.getRootNode() instanceof ShadowRoot
      ? null
      : resolvedDocumentActive;
    const active = shadowActive ?? lightActive;
    this._previouslyFocusedElement = active instanceof HTMLElement ? active : null;
    this._computedPosition = this._computePopupPosition();
    this.armed = true;
    this._startDisarmTimer();
    void this.updateComplete.then(() => {
      const yesButton = this.shadowRoot?.querySelector<HTMLButtonElement>('.button-yes');
      yesButton?.focus();
    });
  }

  /**
   * Disarms the button, returning to normal state.
   * Returns focus to the previously focused element.
   */
  public disarm(): void {
    this._clearDisarmTimer();
    this.armed = false;
    const elementToFocus = this._previouslyFocusedElement;
    this._previouslyFocusedElement = null;
    void this.updateComplete.then(() => {
      elementToFocus?.focus();
    });
  }

  private _startDisarmTimer(): void {
    this._clearDisarmTimer();
    if (this.disarmTimeoutMs > 0) {
      this._disarmTimerId = this.timerProvider.setTimeout(() => {
        this.disarm();
      }, this.disarmTimeoutMs);
    }
  }

  private readonly _handleTriggerClick = (): void => {
    this.arm();
  };

  private readonly _handleYesClick = (): void => {
    this.disarm();
    this.dispatchEvent(new CustomEvent('confirmed', { bubbles: true, composed: true }));
  };

  private readonly _handleNoClick = (): void => {
    this.disarm();
    this.dispatchEvent(new CustomEvent('cancelled', { bubbles: true, composed: true }));
  };

  private _renderTriggerButton() {
    // part="trigger" lets parent components style the trigger via
    // ::part(trigger) without forking this component for every visual
    // variant. Used e.g. by connector-bind-button to render the
    // Unsubscribe affordance as a ghost-style sibling of the
    // sync-status badge.
    return html`
      <button
        part="trigger"
        class="button-base button-secondary button-small border-radius-small button-trigger"
        @click=${this._handleTriggerClick}
        ?disabled=${this.disabled}
        aria-expanded=${this.armed ? 'true' : 'false'}
        aria-haspopup="dialog"
      >
        ${this.label}
      </button>
    `;
  }

  private _renderConfirmPopup() {
    const positionClass = `position-${this._computedPosition}`;
    return html`
      <div class="confirm-backdrop" @pointerdown=${this._handleBackdropClick}></div>
      <div
        class="confirm-popup ${positionClass}"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="confirm-label"
        @keydown=${this._handlePopupKeydown}
      >
        <span id="confirm-label" class="confirm-label">${this.confirmLabel}</span>
        <div class="confirm-buttons">
          <button
            class="button-base button-yes button-small border-radius-small"
            @click=${this._handleYesClick}
            ?disabled=${this.disabled}
          >
            ${this.yesLabel}
          </button>
          <button
            class="button-base button-no button-small border-radius-small"
            @click=${this._handleNoClick}
            ?disabled=${this.disabled}
          >
            ${this.noLabel}
          </button>
        </div>
      </div>
    `;
  }

  override render() {
    return html`
      ${this._renderTriggerButton()}
      ${this.armed ? this._renderConfirmPopup() : nothing}
    `;
  }
}

customElements.define('confirmation-interlock-button', ConfirmationInterlockButton);

declare global {
  interface HTMLElementTagNameMap {
    'confirmation-interlock-button': ConfirmationInterlockButton;
  }
}
