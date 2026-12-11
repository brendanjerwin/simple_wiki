/**
 * Type-to-filter autocomplete combobox custom element (`<wiki-page-app-combobox>`)
 * for OpenUI Lang page apps. Supports substring filtering, keyboard navigation,
 * reactive `options` (e.g. from `Query(...)` + `@Pluck(...)`), and `allowCustom`.
 */
import { css, html, LitElement, nothing, type PropertyValues, type TemplateResult } from 'lit';
import { property, state } from 'lit/decorators.js';
import { live } from 'lit/directives/live.js';
import { asPlan } from './narrow.js';
import { PAGE_APP_ACTION_EVENT, type PageAppActionEventDetail } from './effects.js';

let comboboxIdCounter = 0;

function dispatchChangePlan(
 target: EventTarget,
 planSource: unknown,
 value: string,
 debounceFlush = false,
): void {
 const plan = asPlan(planSource);
 if (plan === undefined) return;
 target.dispatchEvent(
  new CustomEvent<PageAppActionEventDetail>(PAGE_APP_ACTION_EVENT, {
   detail: debounceFlush ? { plan, value, debounceFlush: true } : { plan, value },
   bubbles: true,
   composed: true,
  }),
 );
}

/**
 * Filter and rank options for a combobox query: prefix matches first, then
 * substring matches, both case-insensitive while preserving original order.
 */
export function filterComboboxOptions(options: readonly string[], query: string): string[] {
 const trimmed = query.trim().toLowerCase();
 if (trimmed === '') return [...options];
 const prefix: string[] = [];
 const contains: string[] = [];
 for (const opt of options) {
  const lower = opt.toLowerCase();
  if (lower.startsWith(trimmed)) {
   prefix.push(opt);
  } else if (lower.includes(trimmed)) {
   contains.push(opt);
  }
 }
 return [...prefix, ...contains];
}

export class WikiPageAppCombobox extends LitElement {
 static readonly is = 'wiki-page-app-combobox';

 static override readonly styles = css`
   :host {
     display: block;
     position: relative;
     font-family: inherit;
   }

   .field {
     display: flex;
     flex-direction: column;
     gap: 4px;
     position: relative;
   }

   .label {
     font-size: 0.85rem;
     font-weight: 500;
     color: var(--color-text-secondary, #666666);
   }

   .input-wrap {
     position: relative;
     display: flex;
     align-items: center;
   }

   .input {
     width: 100%;
     box-sizing: border-box;
     padding: 8px 28px 8px 10px;
     border: 1px solid var(--color-border-default, #cccccc);
     border-radius: 6px;
     background: var(--color-surface-primary, #ffffff);
     color: var(--color-text-primary, #222222);
     font: inherit;
     font-size: 0.9rem;
     line-height: 1.35;
   }

   .input:focus {
     outline: 2px solid var(--color-action-confirm, #007bff);
     outline-offset: -1px;
   }

   .input:disabled {
     opacity: 0.55;
     cursor: not-allowed;
   }

   .caret {
     position: absolute;
     right: 10px;
     pointer-events: none;
     color: var(--color-text-muted, #888888);
     font-size: 0.7rem;
   }

   .listbox {
     position: absolute;
     top: calc(100% + 4px);
     left: 0;
     right: 0;
     z-index: 40;
     margin: 0;
     padding: 4px;
     list-style: none;
     max-height: 220px;
     overflow-y: auto;
     border: 1px solid var(--color-border-default, #cccccc);
     border-radius: 6px;
     background: var(--color-surface-elevated, #ffffff);
     box-shadow: 0 6px 18px rgba(0, 0, 0, 0.22);
   }

   .option {
     padding: 6px 8px;
     border-radius: 4px;
     font-size: 0.875rem;
     color: var(--color-text-primary, #222222);
     cursor: pointer;
     user-select: none;
   }

   .option:hover,
   .option[aria-selected='true'] {
     background: var(--color-action-confirm, #007bff);
     color: #ffffff;
   }

   .empty {
     padding: 6px 8px;
     font-size: 0.8rem;
     color: var(--color-text-muted, #888888);
   }
 `;

 @property({ type: String })
 label = '';

 @property({ type: String })
 placeholder = '';

 @property({ type: String })
 value = '';

 @property({ attribute: false })
 options: string[] = [];

 @property({ type: Boolean })
 allowCustom = true;

 @property({ type: Boolean })
 disabled = false;

 @property({ attribute: false })
 onChangeAction: unknown = undefined;

 @state()
 private _inputText = '';

 @state()
 private _open = false;

 @state()
 private _activeIndex = -1;

 private readonly _listboxId = `wiki-combobox-list-${++comboboxIdCounter}`;
 private _lastCommittedValue = '';
 private _hasUnflushedInput = false;

 protected override willUpdate(changed: PropertyValues): void {
  if (changed.has('value')) {
   this._inputText = this.value;
   this._lastCommittedValue = this.value;
  }
 }

 private get _normalizedOptions(): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of this.options) {
   const str = String(item);
   if (!seen.has(str)) {
    seen.add(str);
    out.push(str);
   }
  }
  return out;
 }

 private get _filteredOptions(): string[] {
  return filterComboboxOptions(this._normalizedOptions, this._inputText);
 }

 private _commitValue(raw: string): void {
  let resolved = raw;
  if (!this.allowCustom) {
   if (raw === '') {
    resolved = '';
   } else {
    const lower = raw.toLowerCase();
    const match = this._normalizedOptions.find((o) => o.toLowerCase() === lower);
    if (match === undefined) {
     // Reject custom value: revert to last valid committed value
     this._inputText = this._lastCommittedValue;
     return;
    }
    resolved = match;
   }
  }
  this._inputText = resolved;
  if (resolved !== this._lastCommittedValue || this._hasUnflushedInput) {
   this._lastCommittedValue = resolved;
   this._hasUnflushedInput = false;
   dispatchChangePlan(this, this.onChangeAction, resolved);
  }
 }

 private _handleFocus(): void {
  if (this.disabled) return;
  this._open = true;
  this._activeIndex = -1;
 }

 private _handleInput(event: Event): void {
  if (!(event.target instanceof HTMLInputElement)) return;
  this._inputText = event.target.value;
  this._open = true;
  this._activeIndex = -1;
  if (this.allowCustom) {
   this._hasUnflushedInput = true;
   dispatchChangePlan(this, this.onChangeAction, this._inputText, true);
  }
 }

 private _handleBlur(): void {
  this._open = false;
  this._activeIndex = -1;
  this._commitValue(this._inputText);
 }

 private _handleOptionMouseDown(event: MouseEvent): void {
  // Prevent the input blur from closing the list before the option click fires.
  event.preventDefault();
 }

 private _handleOptionSelect(option: string): void {
  this._open = false;
  this._activeIndex = -1;
  this._commitValue(option);
 }

 private _handleKeyDown(event: KeyboardEvent): void {
  const filtered = this._filteredOptions;
  switch (event.key) {
   case 'ArrowDown':
    event.preventDefault();
    this._open = true;
    if (filtered.length > 0) {
     this._activeIndex = (this._activeIndex + 1) % filtered.length;
    }
    break;
   case 'ArrowUp':
    event.preventDefault();
    this._open = true;
    if (filtered.length > 0) {
     this._activeIndex = this._activeIndex <= 0 ? filtered.length - 1 : this._activeIndex - 1;
    }
    break;
   case 'Enter':
    if (this._open && this._activeIndex >= 0 && this._activeIndex < filtered.length) {
     event.preventDefault();
     const picked = filtered[this._activeIndex];
     if (picked !== undefined) {
      this._handleOptionSelect(picked);
     }
    } else {
     this._open = false;
     this._activeIndex = -1;
     this._commitValue(this._inputText);
    }
    break;
   case 'Escape':
    if (this._open) {
     event.preventDefault();
     this._open = false;
     this._activeIndex = -1;
    }
    break;
   default:
    break;
  }
 }

 protected override render(): TemplateResult {
  const filtered = this._filteredOptions;
  const showList = this._open && !this.disabled && (filtered.length > 0 || (!this.allowCustom && this._normalizedOptions.length > 0));
  const activeOptionId = showList && this._activeIndex >= 0 ? `${this._listboxId}-opt-${this._activeIndex}` : '';

  return html`
   <label class="field">
    ${this.label ? html`<span class="label">${this.label}</span>` : nothing}
    <div class="input-wrap">
     <input
      class="input"
      type="text"
      role="combobox"
      autocomplete="off"
      aria-autocomplete="list"
      aria-expanded=${String(showList)}
      aria-controls=${this._listboxId}
      aria-activedescendant=${activeOptionId || nothing}
      placeholder=${this.placeholder}
      .value=${live(this._inputText)}
      ?disabled=${this.disabled}
      @focus=${this._handleFocus}
      @input=${this._handleInput}
      @blur=${this._handleBlur}
      @keydown=${this._handleKeyDown}
     />
     ${this._normalizedOptions.length > 0 ? html`<span class="caret" aria-hidden="true">▾</span>` : nothing}
    </div>
    ${showList
     ? html`
        <ul id=${this._listboxId} class="listbox" role="listbox">
         ${filtered.length > 0
          ? filtered.map(
             (option, index) => html`
              <li
               id="${this._listboxId}-opt-${index}"
               class="option"
               role="option"
               aria-selected=${String(index === this._activeIndex)}
               @mousedown=${this._handleOptionMouseDown}
               @click=${() => this._handleOptionSelect(option)}
              >
               ${option}
              </li>
             `,
            )
          : html`<li class="empty" role="presentation">No matching options</li>`}
        </ul>
       `
     : nothing}
   </label>
  `;
 }
}

if (!customElements.get(WikiPageAppCombobox.is)) {
 customElements.define(WikiPageAppCombobox.is, WikiPageAppCombobox);
}
