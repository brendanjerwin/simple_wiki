/**
 * Stateful interactive custom elements for `wiki-core@7` page app components:
 * - `WikiPageAppStopwatch` (`<wiki-page-app-stopwatch>`) — count-up timer with laps
 * - `WikiPageAppIntervalTimer` (`<wiki-page-app-interval-timer>`) — multi-phase routine runner
 * - `WikiPageAppCopyButton` (`<wiki-page-app-copy-button>`) — clipboard copy with confirmation
 * - `WikiPageAppToast` (`<wiki-page-app-toast>`) — toast with optional auto-dismiss timer
 */
import { css, html, LitElement, nothing, type PropertyValues, type TemplateResult } from 'lit';
import { property, state } from 'lit/decorators.js';
import { asPlan } from './narrow.js';
import {
 copyToClipboard,
 formatDurationSeconds,
 PAGE_APP_ACTION_EVENT,
 type PageAppActionEventDetail,
} from './effects.js';

type IntervalId = ReturnType<typeof window.setInterval>;
type TimeoutId = ReturnType<typeof window.setTimeout>;

const TICK_INTERVAL_MS = 250;

/**
 * Shared running-state synchronization, interval lifecycle, and start/pause
 * toggle handling for ticking timer elements (`WikiPageAppStopwatch` and
 * `WikiPageAppIntervalTimer`).
 */
abstract class TickingTimerElement extends LitElement {
 @property({ type: Boolean })
 declare running: boolean;

 @state()
 declare isRunning: boolean;

 private tickIntervalId: IntervalId | undefined = undefined;

 constructor() {
  super();
  this.running = false;
  this.isRunning = false;
 }

 protected override willUpdate(changed: PropertyValues): void {
  super.willUpdate(changed);
  if (changed.has('running')) {
   if (this.running && !this.isRunning) {
    this.startTimer();
   } else if (!this.running && this.isRunning) {
    this.pauseTimer();
   }
  }
 }

 override disconnectedCallback(): void {
  this.clearTick();
  super.disconnectedCallback();
 }

 protected startTick(callback: () => void, intervalMs: number = TICK_INTERVAL_MS): void {
  this.clearTick();
  this.tickIntervalId = setInterval(callback, intervalMs);
 }

 protected clearTick(): void {
  if (this.tickIntervalId !== undefined) {
   clearInterval(this.tickIntervalId);
   this.tickIntervalId = undefined;
  }
 }

 protected handleToggle(): void {
  if (this.isRunning) {
   this.pauseTimer();
  } else {
   this.startTimer();
  }
 }

 protected abstract startTimer(): void;
 protected abstract pauseTimer(): void;
}

/** Single phase definition for IntervalTimer. */
export interface IntervalPhase {
 label: string;
 seconds: number;
}

function dispatchPlan(target: EventTarget, planSource: unknown, value?: unknown): void {
 const plan = asPlan(planSource);
 if (plan === undefined) return;
 target.dispatchEvent(
  new CustomEvent<PageAppActionEventDetail>(PAGE_APP_ACTION_EVENT, {
   detail: value === undefined ? { plan } : { plan, value },
   bubbles: true,
   composed: true,
  }),
 );
}

/**
 * Count-up stopwatch with Start/Pause, Lap splits, and Reset.
 * Drift-free via wall-clock timestamp accumulation.
 */
export class WikiPageAppStopwatch extends TickingTimerElement {
 static override readonly styles = css`
   :host {
     display: block;
     font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
   }
   .stopwatch {
     display: flex;
     flex-direction: column;
     gap: 8px;
     padding: 12px 14px;
     border-radius: 10px;
     background: var(--color-surface-sunken, #f8f9fa);
     border: 1px solid var(--color-border-subtle, #e0e0e0);
   }
   .label {
     font-size: 0.82rem;
     font-weight: 600;
     color: var(--color-text-muted, #707070);
   }
   .readout {
     font-size: 1.75rem;
     font-weight: 700;
     font-variant-numeric: tabular-nums;
     color: var(--color-text-primary, #333333);
   }
   .controls {
     display: flex;
     flex-wrap: wrap;
     gap: 8px;
   }
   button {
     padding: 6px 12px;
     border-radius: 6px;
     border: 1px solid var(--color-border-default, #dddddd);
     background: var(--color-action-secondary-bg, #ffffff);
     color: var(--color-text-primary, #333333);
     font-size: 0.85rem;
     font-weight: 600;
     cursor: pointer;
   }
   button.primary {
     border-color: transparent;
     background: var(--color-action-confirm, #007bff);
     color: #ffffff;
   }
   button:disabled {
     opacity: 0.5;
     cursor: not-allowed;
   }
   .laps {
     margin: 4px 0 0;
     padding-left: 1.25em;
     font-size: 0.82rem;
     font-variant-numeric: tabular-nums;
     color: var(--color-text-secondary, #666666);
   }
 `;

 @property({ type: String })
 declare label: string;

 @property({ attribute: false })
 declare onLap: unknown;

 @property({ attribute: false })
 declare onStop: unknown;

 @state()
 declare elapsedSeconds: number;

 @state()
 declare laps: number[];

 private startedAtMs = 0;
 private accumulatedMs = 0;

 constructor() {
  super();
  this.label = '';
  this.onLap = undefined;
  this.onStop = undefined;
  this.elapsedSeconds = 0;
  this.laps = [];
 }

 static get is(): string {
  return 'wiki-page-app-stopwatch';
 }

 private currentElapsedMs(): number {
  if (!this.isRunning) return this.accumulatedMs;
  return this.accumulatedMs + Math.max(0, Date.now() - this.startedAtMs);
 }

 protected override startTimer(): void {
  if (this.isRunning) return;
  this.startedAtMs = Date.now();
  this.isRunning = true;
  this.startTick(() => {
   this.elapsedSeconds = Math.floor(this.currentElapsedMs() / 1000);
  });
 }

 protected override pauseTimer(): void {
  if (!this.isRunning) return;
  this.accumulatedMs = this.currentElapsedMs();
  this.elapsedSeconds = Math.floor(this.accumulatedMs / 1000);
  this.isRunning = false;
  this.clearTick();
  dispatchPlan(this, this.onStop, this.elapsedSeconds);
 }

 private handleLap(): void {
  const sec = Math.floor(this.currentElapsedMs() / 1000);
  this.elapsedSeconds = sec;
  this.laps = [...this.laps, sec];
  dispatchPlan(this, this.onLap, sec);
 }

 private handleReset(): void {
  this.clearTick();
  this.isRunning = false;
  this.accumulatedMs = 0;
  this.startedAtMs = 0;
  this.elapsedSeconds = 0;
  this.laps = [];
 }

 private renderLaps(): TemplateResult | typeof nothing {
  if (this.laps.length === 0) {
   return nothing;
  }
  const lapItems = this.laps.map((sec) => html`<li>${formatDurationSeconds(sec)}</li>`);
  return html`<ol class="laps">${lapItems}</ol>`;
 }

 protected override render(): TemplateResult {
  const toggleLabel = this.isRunning ? 'Pause' : 'Start';
  const labelEl = this.label !== '' ? html`<span class="label">${this.label}</span>` : nothing;
  return html`<div class="stopwatch" role="timer" aria-live="off">
    ${labelEl}
    <span class="readout">${formatDurationSeconds(this.elapsedSeconds)}</span>
    <div class="controls">
      <button class="primary" @click=${this.handleToggle}>${toggleLabel}</button>
      <button ?disabled=${!this.isRunning} @click=${this.handleLap}>Lap</button>
      <button ?disabled=${!this.isRunning && this.elapsedSeconds === 0 && this.laps.length === 0} @click=${this.handleReset}>Reset</button>
    </div>
    ${this.renderLaps()}
  </div>`;
 }
}

/**
 * Multi-phase interval timer that walks through an ordered list of
 * `{ label, seconds }` phases, auto-advancing between phases and firing
 * `onPhaseComplete` (with phase label) and `onComplete`.
 */
export class WikiPageAppIntervalTimer extends TickingTimerElement {
 static override readonly styles = css`
   :host {
     display: block;
     font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
   }
   .interval {
     display: flex;
     flex-direction: column;
     gap: 8px;
     padding: 12px 14px;
     border-radius: 10px;
     background: var(--color-surface-sunken, #f8f9fa);
     border: 1px solid var(--color-border-subtle, #e0e0e0);
   }
   .header {
     display: flex;
     justify-content: space-between;
     align-items: baseline;
     gap: 8px;
   }
   .phase-name {
     font-size: 0.95rem;
     font-weight: 650;
     color: var(--color-text-primary, #333333);
   }
   .phase-count {
     font-size: 0.8rem;
     color: var(--color-text-muted, #707070);
   }
   .readout {
     font-size: 1.75rem;
     font-weight: 700;
     font-variant-numeric: tabular-nums;
     color: var(--color-text-primary, #333333);
   }
   .next-up {
     font-size: 0.8rem;
     color: var(--color-text-secondary, #666666);
   }
   .bar {
     height: 6px;
     border-radius: 3px;
     background: var(--color-border-subtle, #e0e0e0);
     overflow: hidden;
   }
   .bar-fill {
     height: 100%;
     background: var(--color-action-confirm, #007bff);
     transition: width 250ms linear;
   }
   .controls {
     display: flex;
     flex-wrap: wrap;
     gap: 8px;
   }
   button {
     padding: 6px 12px;
     border-radius: 6px;
     border: 1px solid var(--color-border-default, #dddddd);
     background: var(--color-action-secondary-bg, #ffffff);
     color: var(--color-text-primary, #333333);
     font-size: 0.85rem;
     font-weight: 600;
     cursor: pointer;
   }
   button.primary {
     border-color: transparent;
     background: var(--color-action-confirm, #007bff);
     color: #ffffff;
   }
   button:disabled {
     opacity: 0.5;
     cursor: not-allowed;
   }
 `;

 @property({ attribute: false })
 declare phases: IntervalPhase[];

 @property({ attribute: false })
 declare onPhaseComplete: unknown;

 @property({ attribute: false })
 declare onComplete: unknown;

 @state()
 declare phaseIndex: number;

 @state()
 declare remainingSeconds: number;

 @state()
 declare finished: boolean;

 private phaseEndsAtMs = 0;

 constructor() {
  super();
  this.phases = [];
  this.onPhaseComplete = undefined;
  this.onComplete = undefined;
  this.phaseIndex = 0;
  this.remainingSeconds = 0;
  this.finished = false;
 }

 static get is(): string {
  return 'wiki-page-app-interval-timer';
 }

 protected override willUpdate(changed: PropertyValues): void {
  if (changed.has('phases')) {
   const validPhases = this.validPhases();
   if (this.phaseIndex >= validPhases.length) {
    this.phaseIndex = 0;
   }
   if (!this.isRunning && !this.finished) {
    this.remainingSeconds = validPhases[this.phaseIndex]?.seconds ?? 0;
   }
  }
  super.willUpdate(changed);
 }

 private validPhases(): IntervalPhase[] {
  if (!Array.isArray(this.phases)) return [];
  return this.phases.filter(
   (p): p is IntervalPhase =>
    typeof p === 'object' && p !== null && typeof p.label === 'string' && typeof p.seconds === 'number' && p.seconds > 0,
  );
 }

 protected override startTimer(): void {
  const phases = this.validPhases();
  if (phases.length === 0) return;
  if (this.finished) {
   this.finished = false;
   this.phaseIndex = 0;
   this.remainingSeconds = phases[0]?.seconds ?? 0;
  } else if (this.remainingSeconds <= 0) {
   this.remainingSeconds = phases[this.phaseIndex]?.seconds ?? 0;
  }
  this.isRunning = true;
  this.phaseEndsAtMs = Date.now() + this.remainingSeconds * 1000;
  this.startTick(() => this.tick());
 }

 protected override pauseTimer(): void {
  if (!this.isRunning) return;
  this.remainingSeconds = Math.max(0, Math.ceil((this.phaseEndsAtMs - Date.now()) / 1000));
  this.isRunning = false;
  this.clearTick();
 }

 private tick(): void {
  const secondsLeft = Math.ceil((this.phaseEndsAtMs - Date.now()) / 1000);
  if (secondsLeft > 0) {
   this.remainingSeconds = secondsLeft;
   return;
  }
  this.advancePhase();
 }

 private advancePhase(): void {
  const phases = this.validPhases();
  const completed = phases[this.phaseIndex];
  if (completed) {
   dispatchPlan(this, this.onPhaseComplete, completed.label);
  }
  const nextIndex = this.phaseIndex + 1;
  if (nextIndex < phases.length) {
   this.phaseIndex = nextIndex;
   this.remainingSeconds = phases[nextIndex]?.seconds ?? 0;
   if (this.isRunning) {
    this.phaseEndsAtMs = Date.now() + this.remainingSeconds * 1000;
   }
   return;
  }
  this.clearTick();
  this.isRunning = false;
  this.finished = true;
  this.remainingSeconds = 0;
  dispatchPlan(this, this.onComplete);
 }

 private handleSkip(): void {
  if (this.finished || this.validPhases().length === 0) return;
  this.advancePhase();
 }

 private handleReset(): void {
  this.clearTick();
  const phases = this.validPhases();
  this.isRunning = false;
  this.finished = false;
  this.phaseIndex = 0;
  this.remainingSeconds = phases[0]?.seconds ?? 0;
 }

 protected override render(): TemplateResult {
  const phases = this.validPhases();
  if (phases.length === 0) {
   return html`<div class="interval"><span class="phase-name">No phases configured</span></div>`;
  }
  const current = phases[this.phaseIndex] ?? phases[0];
  const next = phases[this.phaseIndex + 1];
  const duration = current?.seconds ?? 1;
  const pct = this.finished ? 100 : Math.min(100, Math.max(0, Math.round(((duration - this.remainingSeconds) / duration) * 100)));
  let toggleLabel = 'Start';
  if (this.isRunning) {
   toggleLabel = 'Pause';
  } else if (this.finished) {
   toggleLabel = 'Restart';
  }
  return html`<div class="interval" role="timer" aria-live="polite">
    <div class="header">
      <span class="phase-name">${this.finished ? 'Complete' : (current?.label ?? '')}</span>
      <span class="phase-count">phase ${Math.min(this.phaseIndex + 1, phases.length)} of ${phases.length}</span>
    </div>
    <span class="readout">${formatDurationSeconds(this.remainingSeconds)}</span>
    <div class="bar"><div class="bar-fill" style="width:${pct}%"></div></div>
    ${!this.finished && next ? html`<span class="next-up">Up next: ${next.label} (${formatDurationSeconds(next.seconds)})</span>` : nothing}
    <div class="controls">
      <button class="primary" @click=${this.handleToggle}>${toggleLabel}</button>
      <button ?disabled=${this.finished} @click=${this.handleSkip}>Skip</button>
      <button @click=${this.handleReset}>Reset</button>
    </div>
  </div>`;
 }
}

/**
 * One-tap clipboard copy button with transient `"Copied!"` confirmation.
 */
export class WikiPageAppCopyButton extends LitElement {
 static override readonly styles = css`
   :host {
     display: inline-block;
   }
   button {
     padding: 8px 14px;
     border: 1px solid var(--color-border-default, #dddddd);
     border-radius: 8px;
     background: var(--color-action-secondary-bg, #ffffff);
     color: var(--color-text-secondary, #666666);
     font-size: 0.9rem;
     font-weight: 600;
     cursor: pointer;
     transition: background 120ms ease;
   }
   button[data-variant='primary'] {
     border-color: transparent;
     background: var(--color-action-confirm, #007bff);
     color: #ffffff;
   }
   button[data-variant='ghost'] {
     border-color: transparent;
     background: transparent;
     color: var(--color-action-confirm, #007bff);
   }
   button[data-copied='true'] {
     border-color: var(--color-action-success, #28a745);
     color: var(--color-action-success, #28a745);
   }
   button[data-variant='primary'][data-copied='true'] {
     background: var(--color-action-success, #28a745);
     color: #ffffff;
   }
 `;

 @property({ type: String })
 declare label: string;

 @property({ type: String })
 declare text: string;

 @property({ type: String })
 declare variant: string;

 @state()
 declare copied: boolean;

 private resetTimerId: TimeoutId | undefined = undefined;

 constructor() {
  super();
  this.label = 'Copy';
  this.text = '';
  this.variant = 'secondary';
  this.copied = false;
 }

 static get is(): string {
  return 'wiki-page-app-copy-button';
 }

 override disconnectedCallback(): void {
  this.clearResetTimer();
  super.disconnectedCallback();
 }

 private clearResetTimer(): void {
  if (this.resetTimerId !== undefined) {
   clearTimeout(this.resetTimerId);
   this.resetTimerId = undefined;
  }
 }

 private async handleClick(): Promise<void> {
  const ok = await copyToClipboard(this.text);
  if (!ok) return;
  this.copied = true;
  this.clearResetTimer();
  this.resetTimerId = setTimeout(() => {
   this.copied = false;
   this.resetTimerId = undefined;
  }, 1500);
 }

 protected override render(): TemplateResult {
  return html`<button
    data-variant=${this.variant || 'secondary'}
    data-copied=${this.copied ? 'true' : 'false'}
    @click=${() => void this.handleClick()}
  >${this.copied ? 'Copied!' : this.label}</button>`;
 }
}

/**
 * Self-dismissing toast helper for `Toast(..., durationMs?)`: schedules
 * `onDismiss` after `durationMs` milliseconds whenever `visible` is true.
 */
export class WikiPageAppAutoToast extends LitElement {
 @property({ type: Boolean })
 declare visible: boolean;

 @property({ type: Number })
 declare durationMs: number;

 @property({ attribute: false })
 declare onDismiss: unknown;

 private dismissTimerId: TimeoutId | undefined = undefined;

 constructor() {
  super();
  this.visible = false;
  this.durationMs = 0;
  this.onDismiss = undefined;
 }

 static get is(): string {
  return 'wiki-page-app-auto-toast';
 }

 protected override willUpdate(changed: Map<string, unknown>): void {
  if (changed.has('visible') || changed.has('durationMs')) {
   this.clearTimer();
   if (this.visible && typeof this.durationMs === 'number' && this.durationMs > 0) {
    this.dismissTimerId = setTimeout(() => {
     this.dismissTimerId = undefined;
     dispatchPlan(this, this.onDismiss);
    }, this.durationMs);
   }
  }
 }

 override disconnectedCallback(): void {
  this.clearTimer();
  super.disconnectedCallback();
 }

 private clearTimer(): void {
  if (this.dismissTimerId !== undefined) {
   clearTimeout(this.dismissTimerId);
   this.dismissTimerId = undefined;
  }
 }

 protected override render(): TemplateResult {
  return html`<slot></slot>`;
 }
}

for (const ctor of [WikiPageAppStopwatch, WikiPageAppIntervalTimer, WikiPageAppCopyButton, WikiPageAppAutoToast]) {
 if (!customElements.get(ctor.is)) {
  customElements.define(ctor.is, ctor);
 }
}
