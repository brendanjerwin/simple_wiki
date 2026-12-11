import { html, css, LitElement } from 'lit';
import { property, state } from 'lit/decorators.js';
import { colorCSS } from './shared-styles.js';

// localStorage value constants for persisted state
const STATE_EXPANDED = 'expanded';
const STATE_COLLAPSED = 'collapsed';

// Interactive elements inside a collapsible heading handle their own clicks
// and should not trigger a section toggle.
const INTERACTIVE_HEADER_SELECTOR =
  'a[href], button, input, select, textarea, summary, wiki-hashtag, wiki-image';

/**
 * CollapsibleHeading — a web component that wraps a heading and its section content
 * in a collapsible container. Rendered by the Go markdown processor from `#^ Heading` syntax.
 *
 * The heading element (with `slot="heading"`) is always visible, and clicking
 * anywhere on the heading row (excluding interactive descendants such as links
 * or hashtags) toggles the section. The section content (default slot) is shown
 * or hidden based on the collapsed state. The state is persisted to localStorage
 * using a key derived from the page name and heading ID.
 *
 * @example
 * <collapsible-heading heading-level="2">
 *   <h2 slot="heading" id="my-section">My Section</h2>
 *   <p>Section content...</p>
 * </collapsible-heading>
 */
export class CollapsibleHeading extends LitElement {
  static override readonly styles = [
    colorCSS,
    css`
    :host {
      display: block;
    }

    .ch-header {
      display: flex;
      align-items: center;
      gap: 0.4em;
      cursor: pointer;
      user-select: none;
      border-radius: 3px;
      transition: background-color 0.15s ease;
    }

    .ch-header:hover {
      background-color: var(--color-hover-overlay);
    }

    .ch-toggle {
      background: none;
      border: none;
      cursor: pointer;
      padding: 0.1em 0.3em;
      font-size: 0.75em;
      color: var(--color-text-secondary);
      line-height: 1;
      flex-shrink: 0;
      border-radius: 3px;
    }

    .ch-toggle:focus-visible {
      outline: 2px solid var(--color-border-focus);
      outline-offset: 2px;
    }

    .ch-header ::slotted(h1),
    .ch-header ::slotted(h2),
    .ch-header ::slotted(h3),
    .ch-header ::slotted(h4),
    .ch-header ::slotted(h5),
    .ch-header ::slotted(h6) {
      margin: 0;
      flex: 1;
      cursor: pointer;
    }

    .ch-content {
      display: block;
    }

    .ch-content[hidden] {
      display: none;
    }
  `];

  @property({ type: Number, attribute: 'heading-level' })
  declare headingLevel: number;

  @state()
  declare collapsed: boolean;

  private readonly _contentId: string;

  constructor() {
    super();
    this.headingLevel = 1;
    this.collapsed = true;
    this._contentId = `ch-content-${crypto.randomUUID()}`;
  }

  private _headingLabel(): string {
    const headingEl = this.querySelector('[slot="heading"]');
    const text = headingEl?.textContent?.trim();
    return text ? `Toggle ${text}` : 'Toggle section';
  }

  override connectedCallback(): void {
    super.connectedCallback();
    this._loadState();
  }

  private _storageKey(): string | null {
    // Query light DOM directly — accessible immediately at connectedCallback time
    const headingEl = this.querySelector('[slot="heading"]');
    const headingId = headingEl?.id;
    if (!headingId) {
      return null;
    }
    const pageName = globalThis.simple_wiki?.pageName ?? '';
    return `collapsible-heading-${pageName}-${headingId}`;
  }

  private _loadState(): void {
    const key = this._storageKey();
    if (key) {
      const stored = localStorage.getItem(key);
      this.collapsed = stored !== STATE_EXPANDED;
    }
  }

  private _saveState(): void {
    const key = this._storageKey();
    if (key) {
      const value = this.collapsed ? STATE_COLLAPSED : STATE_EXPANDED;
      localStorage.setItem(key, value);
    }
  }

  _handleToggle(): void {
    this.collapsed = !this.collapsed;
    this._saveState();
  }

  _handleHeaderClick(event: MouseEvent): void {
    if (event.defaultPrevented || this._isClickOnInteractiveDescendant(event)) {
      return;
    }
    this._handleToggle();
  }

  private _isClickOnInteractiveDescendant(event: MouseEvent): boolean {
    for (const node of event.composedPath()) {
      if (node === event.currentTarget) {
        break;
      }
      if (node instanceof Element && node.matches(INTERACTIVE_HEADER_SELECTOR)) {
        return true;
      }
    }
    return false;
  }

  override render() {
    const icon = this.collapsed ? '▶' : '▼';
    return html`
      <div class="ch-header" part="header" @click="${this._handleHeaderClick}">
        <button
          type="button"
          class="ch-toggle"
          aria-expanded="${!this.collapsed}"
          aria-label="${this._headingLabel()}"
          aria-controls="${this._contentId}"
          @click="${this._handleToggle}"
        >${icon}</button>
        <slot name="heading"></slot>
      </div>
      <div class="ch-content" id="${this._contentId}" ?hidden="${this.collapsed}">
        <slot></slot>
      </div>
    `;
  }
}

customElements.define('collapsible-heading', CollapsibleHeading);

declare global {
  interface HTMLElementTagNameMap {
    'collapsible-heading': CollapsibleHeading;
  }
}
