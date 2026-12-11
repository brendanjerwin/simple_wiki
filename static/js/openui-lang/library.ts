/**
 * Wiki component library for OpenUI Lang page app pages.
 *
 * Defines the wiki's OpenUI Lang component vocabulary (`wiki-core@10`) over
 * `@openuidev/lang-core` and renders with Lit templates. Wiki-native
 * components (Checklist, Map, Survey) render the existing wiki custom
 * elements; interactive components dispatch `wiki-page-app-action`
 * CustomEvents that the page app host executes (state sets, chat, URLs).
 */
import { css, html, LitElement, nothing, svg, type SVGTemplateResult, type TemplateResult } from 'lit';
import { property, state } from 'lit/decorators.js';
import { live } from 'lit/directives/live.js';
import { z } from 'zod';
import {
 action,
 createLibrary,
 defineAction,
 defineComponent,
 defineFunction,
 generateSystemPrompt,
 markReactive,
 type Library,
 type ToolDescriptor,
} from '@openuidev/lang-core';
import { asPlan, type PlanLike } from './narrow.js';
import { ensureAudioUnlocked } from './audio.js';
import { PAGE_APP_ACTION_EVENT, type PageAppActionEventDetail } from './effects.js';
import {
 concatValues,
 findInArray,
 groupByArray,
 includesValue,
 joinArray,
 lowerString,
 nowIso,
 pluckArray,
 searchArray,
 sliceArray,
 todayIso,
 trimString,
 uniqueArray,
 upperString,
} from './functions.js';
import { WIKI_TOOL_ALLOWLIST } from './toolProvider.js';
import { renderSparkline, renderStreakCalendar } from './visualizations.js';
import './timers.js';
import './combobox.js';
import type { IntervalPhase } from './timers.js';

/** The id type of `window.setInterval` handles (`number` in the browser; node typings widen it). */
type IntervalId = ReturnType<typeof window.setInterval>;

/**
 * The wiki library version stamped on page app programs.
 */
export const WIKI_LIBRARY_VERSION = 'wiki-core@10';

/** Safe wiki page identifier pattern shared by WikiLink and @Navigate. */
export const SAFE_WIKI_PAGE_RE = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

/** Renderer contract: evaluated props in, Lit template out. */
export type WikiRenderer = (props: Record<string, unknown>) => TemplateResult;

/** Root component the parser's entry points at. */
export const WIKI_ROOT_COMPONENT = 'Card' as const;

export { PAGE_APP_ACTION_EVENT, type PageAppActionEventDetail };

/** Dispatch a page app action from an interactive control. */
export function dispatchArtifactAction(source: Event, detail: PageAppActionEventDetail): void {
 const target = source.currentTarget;
 if (target instanceof HTMLElement) {
  target.dispatchEvent(
   new CustomEvent<PageAppActionEventDetail>(PAGE_APP_ACTION_EVENT, {
    detail,
    bubbles: true,
    composed: true,
   }),
  );
 }
}

/** Format a remaining seconds count as `m:ss` (`h:mm:ss` past an hour). */
export function formatRemaining(secondsLeft: number): string {
 const total = Math.max(0, Math.floor(secondsLeft));
 const hours = Math.floor(total / 3600);
 const minutes = Math.floor((total % 3600) / 60);
 const seconds = total % 60;
 const two = (n: number): string => (n < 10 ? `0${n}` : String(n));
 return hours > 0
  ? `${hours}:${two(minutes)}:${two(seconds)}`
  : `${minutes}:${two(seconds)}`;
}

/**
 * `wiki-page-app-countdown` — the ticking element behind the `Countdown`
 * component. Owns one countdown run: ticks once per second, renders the
 * remaining time, and when it reaches zero fires `onComplete` (if provided)
 * as a `wiki-page-app-action` CustomEvent, executed by `wiki-page-app-host`
 * just like a Button action. A new `seconds` value restarts the run;
 * re-renders with the same `seconds` do not.
 */
export class WikiPageAppCountdown extends LitElement {
 static override readonly styles = css`
   :host {
     display: flex;
     flex-direction: column;
     gap: 2px;
     align-items: flex-start;
   }
   .wiki-page-app-countdown-label {
     font-size: 0.8rem;
     font-weight: 600;
     color: var(--color-text-muted, #999999);
   }
   .wiki-page-app-countdown-readout {
     font-size: 2rem;
     font-weight: 650;
     font-variant-numeric: tabular-nums;
     line-height: 1.2;
     color: var(--color-text-primary, #333333);
     letter-spacing: 0.02em;
   }
   .wiki-page-app-countdown-readout[data-finished='true'] {
     color: var(--color-action-confirm, #007bff);
   }
   /* Announces completion to screen readers only (role=status); hidden visually. */
   .wiki-page-app-countdown-done {
     position: absolute;
     width: 1px;
     height: 1px;
     margin: -1px;
     padding: 0;
     overflow: hidden;
     clip: rect(0 0 0 0);
     white-space: nowrap;
     border: 0;
   }
 `;

 /** Duration in seconds; a change refills the remaining time without starting. */
 @property({ type: Number })
 declare seconds: number;

 /** Optional label shown above the ticking readout. */
 @property({ type: String })
 declare label: string;

 /**
  * Reactive run gate: false→true starts (or restarts after finish),
  * true→false pauses. Default false — page load must not start timers.
  */
 @property({ type: Boolean })
 declare running: boolean;

 /** Evaluated action plan to dispatch when the countdown hits zero. */
 @property({ attribute: false })
 declare onComplete: unknown;

 @property({ type: Number, state: true })
 declare remainingSeconds: number;

 @property({ type: Boolean, state: true })
 declare finished: boolean;

 /** Recurring tick handle (`number` in the browser; `undefined` = not ticking). */
 private tickIntervalId: IntervalId | undefined = undefined;
 /** Wall-clock deadline (ms epoch) the current run ends at; drives drift-free ticks. */
 private endsAtMs = 0;

 constructor() {
  super();
  this.seconds = 0;
  this.label = '';
  this.running = false;
  this.onComplete = undefined;
  this.remainingSeconds = 0;
  this.finished = false;
 }

 static get is(): string {
  return 'wiki-page-app-countdown';
 }

 protected override willUpdate(changed: Map<string, unknown>): void {
  if (changed.has('seconds') && typeof this.seconds === 'number' && Number.isFinite(this.seconds)) {
   this.refill(this.seconds);
  }
  if (changed.has('running')) {
   if (this.running) {
    this.beginRun();
   } else {
    this.pauseRun();
   }
  }
 }

 override disconnectedCallback(): void {
  this.stopTicking();
  super.disconnectedCallback();
 }

 /** Put the full duration back on the clock; only begins ticking when running. */
 private refill(seconds: number): void {
  this.stopTicking();
  this.remainingSeconds = Math.floor(seconds);
  this.finished = false;
  if (this.running && seconds > 0) {
   this.startTicking();
  }
 }

 /**
  * running flipped on: a finished run restarts from full duration, a
  * paused run resumes where it froze.
  */
 private beginRun(): void {
  if (this.finished) {
   this.finished = false;
   this.remainingSeconds = Math.floor(this.seconds);
  }
  if (this.seconds <= 0 || this.remainingSeconds <= 0) {
   return;
  }
  this.startTicking();
 }

 /** running flipped off: freeze the clock where it stands. */
 private pauseRun(): void {
  this.stopTicking();
 }

 /**
  * Tick against a wall-clock deadline instead of decrementing a counter:
  * browsers throttle setInterval in background tabs, so counted-down
  * seconds silently stall. A deadline self-corrects on every fire and the
  * readout jumps to the true remaining time after throttling.
  */
 private startTicking(): void {
  this.stopTicking();
  this.endsAtMs = Date.now() + this.remainingSeconds * 1000;
  this.tickIntervalId = setInterval(() => this.tick(), 250);
 }

 private stopTicking(): void {
  if (this.tickIntervalId !== undefined) {
   clearInterval(this.tickIntervalId);
   this.tickIntervalId = undefined;
  }
 }

 private tick(): void {
  const secondsLeft = Math.ceil((this.endsAtMs - Date.now()) / 1000);
  this.remainingSeconds = Math.max(0, secondsLeft);
  if (secondsLeft > 0) return;
  this.stopTicking();
  this.finished = true;
  this.dispatchComplete();
 }

 private completePlan(): PlanLike | undefined {
  return asPlan(this.onComplete);
 }

 private dispatchComplete(): void {
  const plan = this.completePlan();
  if (plan === undefined) return;
  this.dispatchEvent(
   new CustomEvent<PageAppActionEventDetail>(PAGE_APP_ACTION_EVENT, {
    detail: { plan },
    bubbles: true,
    composed: true,
   }),
  );
 }

 protected override render(): TemplateResult {
  const readout = formatRemaining(this.remainingSeconds);
  const hasLabel = typeof this.label === 'string' && this.label !== '';
  const labelPart = hasLabel
   ? html`<span class="wiki-page-app-countdown-label">${this.label}</span>`
   : nothing;
  const doneText = hasLabel ? `${this.label} complete` : 'Countdown complete';
  const donePart = this.finished
   ? html`<span class="wiki-page-app-countdown-done" role="status">${doneText}</span>`
   : nothing;
  const readoutPart = html`<span
      class="wiki-page-app-countdown-readout"
      data-finished=${this.finished ? 'true' : 'false'}
      role="timer"
      >${readout}</span
    >`;
  return html`${labelPart}${readoutPart}${donePart}`;
 }
}

customElements.define(WikiPageAppCountdown.is, WikiPageAppCountdown);

/**
 * Minimal local types for the Web Speech API (SpeechRecognition and related
 * events). The TypeScript DOM typings ship SpeechRecognitionResult /
 * SpeechRecognitionAlternative but omit SpeechRecognition itself and its event
 * types in the version bundled here — declare the shapes we need locally.
 */
interface SpeechRecognitionInstance {
 continuous: boolean;
 interimResults: boolean;
 maxAlternatives: number;
 lang: string;
 onresult: ((event: SpeechRecognitionResultEvent) => void) | null;
 onerror: ((event: SpeechRecognitionErrorEvent) => void) | null;
 onend: (() => void) | null;
 start(): void;
 stop(): void;
 abort(): void;
}

interface SpeechRecognitionResultEvent {
 readonly resultIndex: number;
 readonly results: SpeechRecognitionResultList;
}

interface SpeechRecognitionErrorEvent {
 readonly error: string;
}

type SpeechRecognitionCtor = new () => SpeechRecognitionInstance;

/** Get the SpeechRecognition constructor, normalising the webkit prefix. */
function getSpeechRecognitionCtor(): SpeechRecognitionCtor | undefined {
 const g = globalThis as typeof globalThis & {
  SpeechRecognition?: SpeechRecognitionCtor;
  webkitSpeechRecognition?: SpeechRecognitionCtor;
 };
 return g.SpeechRecognition ?? g.webkitSpeechRecognition;
}

/**
 * Interpolate the `{{transcript}}` placeholder in a MicButton template string.
 * If `template` is absent or empty the raw `transcript` is returned as-is.
 * Every occurrence of `{{transcript}}` is replaced, so a single template can
 * echo the utterance more than once.
 */
export function interpolateMicTemplate(template: string | undefined, transcript: string): string {
 if (typeof template !== 'string' || template === '') {
  return transcript;
 }
 return template.replaceAll('{{transcript}}', transcript);
}

/**
 * Microphone glyph (Material Design filled mic icon) used as the visual
 * centrepiece of WikiPageAppMicButton. Defined once so both render paths
 * (supported / unsupported) share the same SVG content without duplication.
 * Uses `currentColor` via the parent `<svg fill="currentColor">` wrapper.
 */
const MIC_GLYPH: SVGTemplateResult = svg`
  <path d="M12 14c1.66 0 3-1.34 3-3V5c0-1.66-1.34-3-3-3S9 3.34 9 5v6c0 1.66 1.34 3 3 3z"/>
  <path d="M17 11c0 2.76-2.24 5-5 5s-5-2.24-5-5H5c0 3.53 2.61 6.43 6 6.92V21h2v-3.08c3.39-.49 6-3.39 6-6.92h-2z"/>
`;

/** Combine speech recognition segments without gluing words together. */
function appendSpeechSegment(accumulated: string, segment: string): string {
 if (segment === '') return accumulated;
 if (accumulated === '') return segment;
 if (/\s$/.test(accumulated) || /^\s/.test(segment)) {
  return accumulated + segment;
 }
 return `${accumulated} ${segment}`;
}

type MicSessionState = 'idle' | 'listening' | 'stopping';

/**
 * `wiki-page-app-mic-button` — the interactive control behind the
 * `MicButton` component. Owns the full browser SpeechRecognition pipeline:
 * starts recognition synchronously from a pointer/keyboard gesture (required
 * for the browser's autoplay / microphone-access policy), accumulates interim
 * results in a live `aria-live` caption, and on the final result dispatches a
 * `wiki-page-app-action` event with a `continue_conversation` step whose
 * message is the `template` with `{{transcript}}` filled in.
 *
 * Hold mode (default): recognition runs while the button is physically held
 * (pointerdown → pointerup/leave/cancel/blur/Escape). Pointercancel and
 * Escape abort without sending.
 *
 * Tap mode: first click starts, second click (or Escape) stops; Escape aborts.
 *
 * Degrades gracefully when `SpeechRecognition`/`webkitSpeechRecognition` are
 * absent (e.g. Firefox today): renders a visually disabled button with an
 * accessible tooltip — never throws, never blocks the rest of the app.
 *
 * iOS Safari / WebKit hardening:
 * - Explicit SVG width/height prevents WebKit flex items from collapsing to 0×0.
 * - Full-list rebuild in `onresult` prevents duplicate transcripts when iOS
 *   re-emits cumulative results with `resultIndex = 0`.
 * - Unfinalized interim text is preserved on natural stop because iOS often
 *   fires `onend` without marking the final result `isFinal = true`.
 * - Bounded safety stop timeout (`stopTimeoutMs`), stale-session identity
 *   guards, synchronous `try/catch`, window pointerup capture, and
 *   `visibilitychange`/`disconnectedCallback` cleanup ensure the button never
 *   gets stuck in a listening state.
 */
export class WikiPageAppMicButton extends LitElement {
 static override readonly styles = css`
  :host {
   display: inline-flex;
   flex-direction: column;
   align-items: flex-start;
   gap: 4px;
  }

  .mic-wrapper {
   display: inline-flex;
   flex-direction: column;
   align-items: center;
   gap: 4px;
  }

  /* ── Square skeuomorphic button ─────────────────────────────────── */
  .mic-btn {
   align-self: center;
   position: relative;
   width: 72px;
   height: 72px;
   padding: 0;
   border: none;
   border-radius: 14px;
   -webkit-appearance: none;
   appearance: none;
   color: #ffffff;
   /* Solid fallback before color-mix gradient for older WebKit builds */
   background-color: var(--color-action-confirm, #007bff);
   background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--color-action-confirm, #007bff) 85%, white),
    color-mix(in srgb, var(--color-action-confirm, #007bff) 75%, black)
   );
   cursor: pointer;
   -webkit-user-select: none;
   user-select: none;
   -webkit-touch-callout: none;
   -webkit-tap-highlight-color: transparent;
   touch-action: none;
   transition: box-shadow 120ms ease, transform 100ms ease, background 120ms ease;
   font-family: inherit;
   /* Layered shadows: inset highlight + inset base shadow + drop shadow */
   box-shadow:
    inset 0 1px 0 color-mix(in srgb, white 30%, transparent),
    inset 0 -1px 0 color-mix(in srgb, black 15%, transparent),
    0 4px 10px color-mix(in srgb, var(--color-action-confirm, #007bff) 25%, black),
    0 1px 3px color-mix(in srgb, black 30%, transparent),
    0 2px 0 color-mix(in srgb, var(--color-action-confirm, #007bff) 50%, black);
   display: flex;
   align-items: center;
   justify-content: center;
  }

  /* Visible focus ring */
  .mic-btn:focus-visible {
   outline: 3px solid color-mix(in srgb, var(--color-action-confirm, #007bff) 70%, white);
   outline-offset: 3px;
  }

  /* Hover: lifts slightly, stronger glow */
  .mic-btn:not(:disabled):hover {
   background-color: var(--color-action-confirm-hover, #0056b3);
   background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--color-action-confirm-hover, #0056b3) 85%, white),
    color-mix(in srgb, var(--color-action-confirm-hover, #0056b3) 75%, black)
   );
   box-shadow:
    inset 0 1px 0 color-mix(in srgb, white 35%, transparent),
    inset 0 -1px 0 color-mix(in srgb, black 20%, transparent),
    0 6px 16px color-mix(in srgb, var(--color-action-confirm-hover, #0056b3) 30%, black),
    0 2px 5px color-mix(in srgb, black 35%, transparent),
    0 2px 0 color-mix(in srgb, var(--color-action-confirm-hover, #0056b3) 55%, black);
   transform: translateY(-1px);
  }

  /* Pressed/active: depresses into the surface */
  .mic-btn:not(:disabled):active {
   box-shadow:
    inset 0 2px 4px color-mix(in srgb, black 20%, transparent),
    0 1px 2px color-mix(in srgb, black 20%, transparent),
    0 1px 0 color-mix(in srgb, var(--color-action-confirm, #007bff) 50%, black);
   transform: translateY(2px);
  }

  /* Disabled */
  .mic-btn:disabled {
   opacity: 0.45;
   cursor: not-allowed;
   box-shadow:
    inset 0 1px 0 color-mix(in srgb, white 15%, transparent),
    0 1px 3px color-mix(in srgb, black 15%, transparent);
  }

  /* Recording state: red gradient */
  .mic-btn[data-listening='true'] {
   background-color: var(--color-action-danger, #dc3545);
   background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--color-action-danger, #dc3545) 85%, white),
    color-mix(in srgb, var(--color-action-danger, #dc3545) 75%, black)
   );
   box-shadow:
    inset 0 1px 0 color-mix(in srgb, white 30%, transparent),
    inset 0 -1px 0 color-mix(in srgb, black 15%, transparent),
    0 4px 12px color-mix(in srgb, var(--color-action-danger, #dc3545) 35%, black),
    0 1px 3px color-mix(in srgb, black 30%, transparent),
    0 2px 0 color-mix(in srgb, var(--color-action-danger, #dc3545) 55%, black);
  }

  /* ── Circular mic element inside the square ─────────────────────── */
  .mic-circle {
   width: 48px;
   height: 48px;
   border-radius: 50%;
   background: rgba(255, 255, 255, 0.16);
   display: flex;
   align-items: center;
   justify-content: center;
   color: #ffffff;
   box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.22),
    inset 0 -1px 0 rgba(0, 0, 0, 0.12);
   transition: box-shadow 120ms ease;
   pointer-events: none;
  }

  /* Explicit SVG dimensions prevent iOS Safari/WebKit flex items from collapsing to 0x0. */
  .mic-circle svg {
   display: block;
   width: 26px;
   height: 26px;
   flex-shrink: 0;
   fill: currentColor;
  }

  /* ── Recording animation: pulsing ring on .mic-circle ───────────── */
  @keyframes mic-pulse {
   0%, 100% {
    box-shadow:
     inset 0 1px 0 rgba(255, 255, 255, 0.22),
     inset 0 -1px 0 rgba(0, 0, 0, 0.12),
     0 0 0 0 rgba(220, 53, 69, 0.7);
   }
   50% {
    box-shadow:
     inset 0 1px 0 rgba(255, 255, 255, 0.22),
     inset 0 -1px 0 rgba(0, 0, 0, 0.12),
     0 0 0 10px transparent;
   }
  }

  .mic-btn[data-listening='true'] .mic-circle {
   animation: mic-pulse 1.5s ease-in-out infinite;
  }

  @media (prefers-reduced-motion: reduce) {
   .mic-btn {
    transition: none;
   }

   .mic-circle {
    transition: none;
   }

   /* Static outline replaces animation */
   .mic-btn[data-listening='true'] .mic-circle {
    animation: none;
    outline: 3px solid color-mix(in srgb, var(--color-action-danger, #dc3545) 70%, white);
    outline-offset: 2px;
   }
  }

  /* ── Text labels below the button ───────────────────────────────── */
  .mic-label {
   font-size: 0.8rem;
   color: var(--color-text-primary, #333333);
   font-family: inherit;
   line-height: 1.4;
  }

  .mic-status {
   font-size: 0.8rem;
   color: var(--color-warning, #ca8a04);
   font-family: inherit;
   line-height: 1.4;
  }

  .mic-status[data-kind='error'] {
   color: var(--color-danger, #ef4444);
  }

  .mic-interim {
   font-size: 0.85rem;
   color: var(--color-text-muted, #707070);
   font-style: italic;
   overflow-wrap: anywhere;
   font-family: inherit;
   line-height: 1.4;
  }

  .mic-unsupported-label {
   font-size: 0.75rem;
   color: var(--color-text-muted, #707070);
   font-style: italic;
   font-family: inherit;
  }
 `;

 /** Visible label (also the aria-label on the button). */
 @property({ type: String })
 declare label: string;

 /**
  * Template with `{{transcript}}` placeholder. If absent or empty the raw
  * transcript is sent. Every `{{transcript}}` occurrence is replaced.
  */
 @property({ attribute: false })
 declare template: string | undefined;

 /** Interaction mode: `hold` (press-and-hold, default) or `tap` (toggle). */
 @property({ attribute: false })
 declare mode: 'hold' | 'tap';

 /** Disables the button. */
 @property({ type: Boolean })
 declare disabled: boolean;

 /** Optional extra action plan to run after the continue_conversation step. */
 @property({ attribute: false })
 declare onResult: unknown;

 /**
  * BCP-47 language tag passed to the browser recogniser (e.g. `"en-US"`).
  * Defaults to `navigator.language` when absent. Named `recognitionLang`
  * to avoid shadowing `HTMLElement.lang` (which is `string`, not `string|undefined`).
  */
 @property({ attribute: false })
 declare recognitionLang: string | undefined;

 /** Show live interim transcript below the button (default true). */
 @property({ type: Boolean })
 declare interim: boolean;

 /**
  * Safety timeout after calling stop() before forcing cleanup when a browser
  * (notably iOS Safari) fails to fire `onend`. Injectable for fast unit tests.
  */
 @property({ type: Number, attribute: 'stop-timeout-ms' })
 declare stopTimeoutMs: number;

 @state()
 declare private sessionState: MicSessionState;

 @state()
 declare private interimText: string;

 @state()
 declare private statusMessage: string | undefined;

 @state()
 declare private statusKind: 'info' | 'error';

 @state()
 declare private speechSupported: boolean;

 private recognition: SpeechRecognitionInstance | null = null;
 private aborted = false;
 private finalTranscript = '';
 private latestInterimTranscript = '';
 /** True while a keyboard Space/Enter is physically held (hold mode). */
 private keyHeld = false;
 /** Active touch/mouse pointer ID for hold mode window-level release tracking. */
 private activePointerId: number | null = null;
 /** True after a permission-denial to prevent retry loops. */
 private permissionDenied = false;
 private stopSafetyTimer: number | null = null;

 constructor() {
  super();
  this.label = 'Speak';
  this.template = undefined;
  this.mode = 'hold';
  this.disabled = false;
  this.onResult = undefined;
  this.recognitionLang = undefined;
  this.interim = true;
  this.stopTimeoutMs = 1500;
  this.sessionState = 'idle';
  this.interimText = '';
  this.statusMessage = undefined;
  this.statusKind = 'info';
  this.speechSupported = false;
 }

 static get is(): string {
  return 'wiki-page-app-mic-button';
 }

 private get isListening(): boolean {
  return this.sessionState === 'listening';
 }

 override connectedCallback(): void {
  super.connectedCallback();
  this.speechSupported = getSpeechRecognitionCtor() != null;
  document.addEventListener('visibilitychange', this.onVisibilityChange);
 }

 override disconnectedCallback(): void {
  super.disconnectedCallback();
  document.removeEventListener('visibilitychange', this.onVisibilityChange);
  this.detachWindowPointerListeners();
  this.clearStopSafetyTimer();
  this.abortAndResetSession();
 }

 private readonly onVisibilityChange = (): void => {
  if (document.visibilityState === 'hidden' && this.recognition != null) {
   this.abortAndResetSession();
  }
 };

 private detachRecognition(rec: SpeechRecognitionInstance): void {
  rec.onresult = null;
  rec.onerror = null;
  rec.onend = null;
  if (this.recognition === rec) {
   this.recognition = null;
  }
 }

 private clearStopSafetyTimer(): void {
  if (this.stopSafetyTimer !== null) {
   clearTimeout(this.stopSafetyTimer);
   this.stopSafetyTimer = null;
  }
 }

 private scheduleStopSafetyTimer(rec: SpeechRecognitionInstance): void {
  this.clearStopSafetyTimer();
  const timeoutMs = Math.max(0, this.stopTimeoutMs);
  this.stopSafetyTimer = window.setTimeout(() => {
   this.stopSafetyTimer = null;
   if (this.recognition !== rec) return;
   this.detachRecognition(rec);
   try {
    rec.abort();
   } catch {
    // Ignore abort errors on already-terminated browser instances.
   }
   this.completeSessionCleanup();
  }, timeoutMs);
 }

 private completeSessionCleanup(): void {
  this.clearStopSafetyTimer();
  this.detachWindowPointerListeners();
  this.sessionState = 'idle';
  this.keyHeld = false;
  this.activePointerId = null;
  if (!this.aborted) {
   this.dispatchTranscript();
  }
  this.finalTranscript = '';
  this.latestInterimTranscript = '';
  this.interimText = '';
 }

 private abortAndResetSession(): void {
  this.aborted = true;
  this.clearStopSafetyTimer();
  this.detachWindowPointerListeners();
  const rec = this.recognition;
  if (rec != null) {
   this.detachRecognition(rec);
   try {
    rec.abort();
   } catch {
    // Ignore abort errors on teardown.
   }
  }
  this.sessionState = 'idle';
  this.keyHeld = false;
  this.activePointerId = null;
  this.finalTranscript = '';
  this.latestInterimTranscript = '';
  this.interimText = '';
 }

 /**
  * Start recognition synchronously — MUST be called from a live user-gesture
  * call stack (pointerdown, click, or keydown). Deferred calls may fail
  * silently in browsers that require a gesture for microphone access.
  */
 private startRecognition(): void {
  const SR = getSpeechRecognitionCtor();
  if (SR == null || this.permissionDenied || this.isListening) return;

  // If an earlier session is still waiting for iOS onend, flush it cleanly
  // before starting a fresh session so its late events can never clobber us.
  if (this.recognition != null) {
   const previous = this.recognition;
   this.detachRecognition(previous);
   try {
    previous.abort();
   } catch {
    // Ignore abort errors on previous instance.
   }
   this.completeSessionCleanup();
  }

  this.aborted = false;
  this.finalTranscript = '';
  this.latestInterimTranscript = '';
  this.interimText = '';
  this.statusMessage = undefined;

  const rec = new SR();
  rec.continuous = this.mode === 'tap'; // tap mode uses continuous; hold stops on release
  rec.interimResults = this.interim;
  rec.maxAlternatives = 1;
  if (typeof this.recognitionLang === 'string' && this.recognitionLang !== '') {
   rec.lang = this.recognitionLang;
  }

  rec.onresult = (event: SpeechRecognitionResultEvent): void => {
   if (this.recognition !== rec) return;
   // Rebuild across the full cumulative result list rather than appending from
   // event.resultIndex: iOS Safari frequently resets resultIndex to 0 and
   // re-emits refined results, which otherwise duplicates earlier words.
   let finalAccum = '';
   let interimAccum = '';
   for (const result of Array.from(event.results)) {
    if (result == null) continue;
    const alt = result[0];
    const transcript = alt?.transcript ?? '';
    if (result.isFinal) {
     finalAccum = appendSpeechSegment(finalAccum, transcript);
    } else {
     interimAccum = appendSpeechSegment(interimAccum, transcript);
    }
   }
   this.finalTranscript = finalAccum;
   this.latestInterimTranscript = interimAccum;
   this.interimText = interimAccum;
  };

  rec.onerror = (event: SpeechRecognitionErrorEvent): void => {
   if (this.recognition !== rec) return;
   switch (event.error) {
    case 'not-allowed':
    case 'service-not-allowed':
     this.permissionDenied = true;
     this.aborted = true;
     this.statusMessage = 'Microphone access was blocked; allow it in your browser settings.';
     this.statusKind = 'error';
     break;
    case 'no-speech':
     this.statusMessage = "Didn't catch that — try again.";
     this.statusKind = 'info';
     break;
    case 'network':
     this.aborted = true;
     this.statusMessage = 'Speech recognition needs a network connection.';
     this.statusKind = 'error';
     break;
    case 'audio-capture':
     this.aborted = true;
     this.statusMessage = "Microphone isn't available — check if another app is using it.";
     this.statusKind = 'error';
     break;
    case 'aborted':
     this.aborted = true;
     break;
    default:
     this.aborted = true;
     this.statusMessage = 'Voice input failed — try again.';
     this.statusKind = 'error';
     break;
   }
   this.sessionState = 'stopping';
   this.scheduleStopSafetyTimer(rec);
  };

  rec.onend = (): void => {
   if (this.recognition !== rec) return;
   this.detachRecognition(rec);
   this.completeSessionCleanup();
  };

  this.recognition = rec;
  this.sessionState = 'listening';
  try {
   rec.start(); // synchronous within the gesture call stack
  } catch {
   this.detachRecognition(rec);
   this.detachWindowPointerListeners();
   this.sessionState = 'idle';
   this.keyHeld = false;
   this.activePointerId = null;
   this.statusMessage = "Couldn't start voice input — try again.";
   this.statusKind = 'error';
  }
 }

 private stopRecognition(abort: boolean): void {
  this.aborted = abort;
  this.detachWindowPointerListeners();
  this.activePointerId = null;
  const rec = this.recognition;
  if (rec == null) {
   this.sessionState = 'idle';
   return;
  }
  this.sessionState = 'stopping';
  this.scheduleStopSafetyTimer(rec);
  try {
   rec.stop(); // triggers onend asynchronously
  } catch {
   this.detachRecognition(rec);
   this.completeSessionCleanup();
  }
 }

 private dispatchTranscript(): void {
  const transcript = appendSpeechSegment(this.finalTranscript, this.latestInterimTranscript).trim();
  if (transcript === '') return; // empty/whitespace → no send

  const message = interpolateMicTemplate(this.template, transcript);
  const extraSteps = asPlan(this.onResult)?.steps ?? [];
  const plan: PlanLike = {
   steps: [
    { type: 'continue_conversation', message },
    ...extraSteps,
   ],
  };
  this.dispatchEvent(
   new CustomEvent<PageAppActionEventDetail>(PAGE_APP_ACTION_EVENT, {
    detail: { plan },
    bubbles: true,
    composed: true,
   }),
  );
 }

 // --- hold-mode pointer handlers ---

 private attachWindowPointerListeners(): void {
  window.addEventListener('pointerup', this.onWindowPointerUp);
  window.addEventListener('pointercancel', this.onWindowPointerCancel);
 }

 private detachWindowPointerListeners(): void {
  window.removeEventListener('pointerup', this.onWindowPointerUp);
  window.removeEventListener('pointercancel', this.onWindowPointerCancel);
 }

 private readonly onWindowPointerUp = (event: PointerEvent): void => {
  if (this.activePointerId !== null && event.pointerId !== this.activePointerId) return;
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(false);
  }
 };

 private readonly onWindowPointerCancel = (event: PointerEvent): void => {
  if (this.activePointerId !== null && event.pointerId !== this.activePointerId) return;
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(true);
  }
 };

 private readonly onPointerDown = (event: PointerEvent): void => {
  if (this.disabled || this.permissionDenied || this.mode !== 'hold') return;
  event.preventDefault(); // prevent text selection / focus stealing on some browsers
  this.activePointerId = event.pointerId;
  const target = event.currentTarget;
  if (target instanceof HTMLElement && typeof target.setPointerCapture === 'function') {
   try {
    target.setPointerCapture(event.pointerId);
   } catch {
    // Synthetic pointer events in tests have no active pointer to capture.
   }
  }
  this.attachWindowPointerListeners();
  ensureAudioUnlocked(); // unlock audio while gesture is live for any @Beep in onResult
  this.startRecognition(); // synchronous — must stay in this call stack
 };

 private readonly onPointerUp = (): void => {
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(false);
  }
 };

 private readonly onPointerCancel = (): void => {
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(true); // cancel = abort, no send
  }
 };

 private readonly onPointerLeave = (event: PointerEvent): void => {
  const target = event.currentTarget;
  // When pointer capture is actively held (real touch hold on iOS), do not
  // cut off speech just because the user's thumb drifted slightly off-button.
  if (
   target instanceof HTMLElement
   && typeof target.hasPointerCapture === 'function'
   && target.hasPointerCapture(event.pointerId)
  ) {
   return;
  }
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(false);
  }
 };

 private readonly onContextMenu = (event: Event): void => {
  event.preventDefault();
 };

 // --- tap-mode click handler ---

 private readonly onClickTap = (): void => {
  if (this.disabled || this.permissionDenied || this.mode !== 'tap') return;
  if (this.isListening) {
   this.stopRecognition(false);
  } else {
   ensureAudioUnlocked();
   this.startRecognition();
  }
 };

 // --- keyboard handler (both modes) ---

 private readonly onKeyDown = (event: KeyboardEvent): void => {
  const isActivate = event.code === 'Space' || event.code === 'Enter';
  const isEscape = event.code === 'Escape';

  if (isEscape && this.isListening) {
   this.stopRecognition(true); // Escape = abort, no send
   event.preventDefault();
   return;
  }

  if (this.mode === 'hold' && isActivate && !this.keyHeld && !this.isListening) {
   this.keyHeld = true;
   event.preventDefault(); // prevent Space from scrolling
   ensureAudioUnlocked();
   this.startRecognition();
  }
 };

 private readonly onKeyUp = (event: KeyboardEvent): void => {
  const isActivate = event.code === 'Space' || event.code === 'Enter';
  if (this.mode === 'hold' && isActivate && this.keyHeld) {
   this.keyHeld = false;
   if (this.isListening) {
    this.stopRecognition(false);
   }
  }
 };

 private readonly onBlur = (): void => {
  // Only stop on blur in hold mode; in tap mode, tapping or scrolling
  // elsewhere on iOS blurs the button and must not abort active dictation.
  if (this.mode === 'hold' && this.isListening) {
   this.stopRecognition(false);
  }
  this.keyHeld = false;
 };

 protected override render(): TemplateResult {
  const micGlyph = html`
   <span class="mic-circle">
    <svg width="26" height="26" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">${MIC_GLYPH}</svg>
   </span>`;

  if (!this.speechSupported) {
   return html`<div class="mic-wrapper">
    <button
     type="button"
     class="mic-btn"
     disabled
     aria-disabled="true"
     aria-label="${this.label} (voice input not supported in this browser)"
     title="Voice input isn't supported in this browser"
    >${micGlyph}</button>
    <span class="mic-label">${this.label}</span>
    <span class="mic-unsupported-label">Voice input not supported</span>
   </div>`;
  }

  return html`<div class="mic-wrapper">
   <button
    type="button"
    class="mic-btn"
    data-listening=${this.isListening ? 'true' : 'false'}
    aria-label=${this.label}
    aria-pressed=${this.isListening ? 'true' : 'false'}
    ?disabled=${this.disabled || this.permissionDenied}
    @pointerdown=${this.onPointerDown}
    @pointerup=${this.onPointerUp}
    @pointercancel=${this.onPointerCancel}
    @pointerleave=${this.onPointerLeave}
    @contextmenu=${this.onContextMenu}
    @click=${this.onClickTap}
    @keydown=${this.onKeyDown}
    @keyup=${this.onKeyUp}
    @blur=${this.onBlur}
   >${micGlyph}</button>
   <span class="mic-label">${this.label}</span>
   ${this.statusMessage != null
    ? html`<span class="mic-status" data-kind=${this.statusKind} role="status">${this.statusMessage}</span>`
    : nothing}
   ${this.interim && this.isListening && this.interimText !== ''
    ? html`<span class="mic-interim" aria-live="polite">${this.interimText}</span>`
    : nothing}
  </div>`;
 }
}

customElements.define(WikiPageAppMicButton.is, WikiPageAppMicButton);

/**
 * The curated icon names the wiki `Icon` component accepts. Unknown names
 * fail at parse time via the `name` enum.
 */
export const ICON_NAMES = [
 'check', 'close', 'info', 'warn', 'error', 'chevron-left',
 'chevron-right', 'arrow-left', 'arrow-right', 'play', 'pause',
 'calendar', 'clock', 'user', 'image',
 'plus', 'minus', 'trash', 'edit', 'search', 'star', 'heart',
 'flame', 'trophy', 'bell', 'refresh', 'home', 'link', 'settings',
 'filter', 'copy',
] as const;

/** A curated icon name. */
export type IconName = (typeof ICON_NAMES)[number];

/**
 * The curated inline SVG icon registry (PLAN-1302 PR5, issue #1320): 24×24
 * stroke glyphs painted with `currentColor` so icons follow the theme's text
 * color. Everything ships inside the wiki bundle — no external fetches.
 */
export const ICON_LIBRARY: Record<IconName, SVGTemplateResult> = {
 check: svg`<path d="M20 6L9 17l-5-5"/>`,
 close: svg`<path d="M18 6L6 18"/><path d="M6 6l12 12"/>`,
 info: svg`<circle cx="12" cy="12" r="9"/><path d="M12 8h.01"/><path d="M12 11v5"/>`,
 warn: svg`<path d="M10.3 3.9L1.8 18a2 2 0 001.7 3h17a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0z"/><path d="M12 9v4"/><path d="M12 17h.01"/>`,
 error: svg`<circle cx="12" cy="12" r="9"/><path d="M15 9l-6 6"/><path d="M9 9l6 6"/>`,
 'chevron-left': svg`<path d="M15 18l-6-6 6-6"/>`,
 'chevron-right': svg`<path d="M9 18l6-6-6-6"/>`,
 'arrow-left': svg`<path d="M19 12H5"/><path d="M12 19l-7-7 7-7"/>`,
 'arrow-right': svg`<path d="M5 12h14"/><path d="M12 5l7 7-7 7"/>`,
 play: svg`<path d="M7 4l13 8-13 8z"/>`,
 pause: svg`<path d="M8 5v14"/><path d="M16 5v14"/>`,
 calendar: svg`<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M16 3v4"/><path d="M8 3v4"/><path d="M3 11h18"/>`,
 clock: svg`<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`,
 user: svg`<circle cx="12" cy="8" r="4"/><path d="M5 21a7 7 0 0114 0"/>`,
 image: svg`<rect x="3" y="5" width="18" height="14" rx="2"/><circle cx="8.5" cy="10" r="1.5"/><path d="M5.5 17.5l4-4 3 3 3.5-3.5 2.5 2.5"/>`,
 plus: svg`<path d="M12 5v14"/><path d="M5 12h14"/>`,
 minus: svg`<path d="M5 12h14"/>`,
 trash: svg`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M6 6l1 14h10l1-14"/><path d="M10 11v6"/><path d="M14 11v6"/>`,
 edit: svg`<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 013 3L7 19l-4 1 1-4 12.5-12.5z"/>`,
 search: svg`<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.35-4.35"/>`,
 star: svg`<path d="M12 2l3.1 6.3 6.9 1-5 4.9 1.2 6.8L12 17.8 5.8 21 7 14.2 2 9.3l6.9-1L12 2z"/>`,
 heart: svg`<path d="M20.8 4.6a5.5 5.5 0 00-7.8 0L12 5.7l-1-1.1a5.5 5.5 0 00-7.8 7.8l1 1.1L12 21.3l7.8-7.8 1-1.1a5.5 5.5 0 000-7.8z"/>`,
 flame: svg`<path d="M12 2c1.5 3.5 5 5.5 5 10a5 5 0 01-10 0c0-2 1-3.5 2-5 0 1.5 1 2.5 2 2.5 0-2.5.5-5 1-7.5z"/>`,
 trophy: svg`<path d="M6 4h12v5a6 6 0 01-12 0V4z"/><path d="M6 6H3v2a3 3 0 003 3"/><path d="M18 6h3v2a3 3 0 01-3 3"/><path d="M12 15v4"/><path d="M8 21h8"/>`,
 bell: svg`<path d="M18 8a6 6 0 00-12 0c0 7-3 9-3 9h18s-3-2-3-9"/><path d="M13.7 21a2 2 0 01-3.4 0"/>`,
 refresh: svg`<path d="M21 12a9 9 0 11-2.6-6.4L21 8"/><path d="M21 3v5h-5"/>`,
 home: svg`<path d="M3 10.5L12 3l9 7.5"/><path d="M5 9.5V20h14V9.5"/>`,
 link: svg`<path d="M10 13a5 5 0 007.1 0l2.8-2.8a5 5 0 00-7.1-7.1L11 4.9"/><path d="M14 11a5 5 0 00-7.1 0L4.1 13.8a5 5 0 007.1 7.1L13 19.1"/>`,
 settings: svg`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 00.33 1.82l.06.06a2 2 0 01-2.83 2.83l-.06-.06a1.65 1.65 0 00-1.82-.33 1.65 1.65 0 00-1 1.51V21a2 2 0 01-4 0v-.09a1.65 1.65 0 00-1-1.51 1.65 1.65 0 00-1.82.33l-.06.06a2 2 0 01-2.83-2.83l.06-.06a1.65 1.65 0 00.33-1.82 1.65 1.65 0 00-1.51-1H3a2 2 0 010-4h.09a1.65 1.65 0 001.51-1 1.65 1.65 0 00-.33-1.82l-.06-.06a2 2 0 012.83-2.83l.06.06a1.65 1.65 0 001.82.33H9a1.65 1.65 0 001-1.51V3a2 2 0 014 0v.09a1.65 1.65 0 001 1.51 1.65 1.65 0 001.82-.33l.06-.06a2 2 0 012.83 2.83l-.06.06a1.65 1.65 0 00-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 010 4h-.09c-.66 0-1.25.4-1.51 1z"/>`,
 filter: svg`<path d="M22 3H2l8 9.5V19l4 2v-8.5L22 3z"/>`,
 copy: svg`<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/>`,
};

/**
 * Scheme-level allowlist for wiki image URLs (single source of truth, shared
 * by every `<img>`/CSS surface): only fully-qualified `https://` URLs or the
 * wiki FileStorageService upload surface (`/uploads/<hash>?...`) are safe.
 * `http://`, `javascript:`, `data:`, protocol-relative (`//…`), and anything
 * else are rejected.
 */
export function isSafeImageUrl(value: unknown): boolean {
 if (typeof value !== 'string') {
  return false;
 }
 const candidate = value.trim();
 if (candidate === '') {
  return false;
 }
 if (!/^(?:https:\/\/|\/uploads\/)/i.test(candidate)) {
  return false;
 }
 // Scheme-qualified so protocol-relative URLs fall through.
 return true;
}

/**
 * Render-time allowlist for Card's `backgroundImage`: `isSafeImageUrl` first,
 * then a bare-token check — no quotes, parens, backslashes, braces,
 * semicolons, angle brackets, or whitespace — so the value can be
 * interpolated into a CSS `url("...")` layer without breaking out of it.
 * Returns undefined for anything else; callers skip the backdrop styling.
 */
export function safeBackgroundImageUrl(value: unknown): string | undefined {
 if (typeof value !== 'string' || !isSafeImageUrl(value)) {
  return undefined;
 }
 const candidate = value.trim();
 if (!/^[^"'()\\<>{};\s]*$/.test(candidate)) {
  return undefined;
 }
 return candidate;
}

/** Compose the theme-tinted scrim + safe URL into the card's backdrop layers. */
function cardBackgroundImageStyle(safeUrl: string): string {
 return `background-image:var(--page-app-card-backdrop-scrim,transparent),url("${safeUrl}")`;
}

/**
 * Shared img-error handler: stamp the wrapper element `data-broken="true"` so
 * CSS can hide the broken `<img>` and reveal a fallback. Used by both Avatar
 * and Image components which share the same stamp-or-clear contract.
 */
function markImgBroken(event: Event): void {
 const image = event.currentTarget;
 if (image instanceof HTMLElement) image.parentElement?.setAttribute('data-broken', 'true');
}

/**
 * Companion to `markImgBroken`: clears the `data-broken` stamp on `@load` so
 * a re-render with a repaired `src` shows the image instead of latching the
 * stale fallback.
 */
function clearImgBroken(event: Event): void {
 const image = event.currentTarget;
 if (image instanceof HTMLElement) image.parentElement?.removeAttribute('data-broken');
}

/**
 * Shared boolean-change dispatcher for Switch and Checkbox. Reads the
 * live `.checked` from the input element when available; falls back to
 * inverting `isChecked` (e.g. for programmatic toggles).
 */
function dispatchBooleanChange(event: Event, onChange: unknown, isChecked: boolean): void {
 dispatchArtifactAction(event, {
  plan: asPlan(onChange),
  value: event.currentTarget instanceof HTMLInputElement ? event.currentTarget.checked : !isChecked,
 });
}

/**
 * Live readout preview while dragging a Slider: updates the sibling
 * `.wiki-page-app-slider-value` span immediately on `input` without
 * triggering a state-flush RPC on every drag pixel.
 */
function updateSliderReadout(event: Event): void {
 const input = event.currentTarget instanceof HTMLInputElement ? event.currentTarget : null;
 if (!input) return;
 const readout = input.parentElement?.querySelector('.wiki-page-app-slider-value');
 if (readout) {
  readout.textContent = input.value;
 }
}

const CHART_PIE_PALETTE = [
 'var(--color-action-confirm, #007bff)',
 'var(--color-action-success, #28a745)',
 'var(--color-action-warning, #f0ad4e)',
 'var(--color-action-danger, #dc3545)',
 '#6f42c1',
 '#17a2b8',
];

function renderBarChart(labels: string[], values: number[]): TemplateResult {
 const max = Math.max(1e-9, ...values.map((v) => Math.abs(v)));
 return html`<div class="wiki-page-app-chart-plot">
   ${labels.map((label, i) => {
  const value = values[i] ?? 0;
  const pct = Math.round((Math.abs(value) / max) * 100);
  return html`<span class="wiki-page-app-chart-row" title="${label}: ${value}">
      <span class="wiki-page-app-chart-label">${label}</span>
      <span class="wiki-page-app-chart-bar" style="width:${pct}%"></span>
      <span class="wiki-page-app-chart-value">${value}</span>
    </span>`;
 })}
 </div>`;
}

function renderLineChart(labels: string[], values: number[]): TemplateResult {
 const count = Math.max(labels.length, values.length);
 if (count === 0) {
  return html`<div class="wiki-page-app-chart-plot"></div>`;
 }
 const widthPx = 320;
 const heightPx = 120;
 const padLeftPx = 14;
 const padRightPx = 14;
 const padTopPx = 12;
 const padBottomPx = 14;
 const plotWidthPx = widthPx - padLeftPx - padRightPx;
 const plotHeightPx = heightPx - padTopPx - padBottomPx;
 const series = Array.from({ length: count }, (_, i) => ({
  label: labels[i] ?? String(i + 1),
  value: values[i] ?? 0,
 }));
 const minVal = Math.min(...series.map((pt) => pt.value));
 const maxVal = Math.max(...series.map((pt) => pt.value));
 const span = maxVal - minVal;
 const coords = series.map((pt, i) => {
  const x = count === 1 ? padLeftPx + plotWidthPx / 2 : padLeftPx + (i / (count - 1)) * plotWidthPx;
  const ratio = span === 0 ? 0.5 : (pt.value - minVal) / span;
  const y = padTopPx + (1 - ratio) * plotHeightPx;
  return { ...pt, x: Math.round(x * 10) / 10, y: Math.round(y * 10) / 10 };
 });
 const polylinePoints = coords.map((pt) => `${pt.x},${pt.y}`).join(' ');
 const baselineY = padTopPx + plotHeightPx;
 const firstX = coords[0]?.x ?? padLeftPx;
 const lastX = coords.at(-1)?.x ?? padLeftPx;
 const areaPoints = `${firstX},${baselineY} ${polylinePoints} ${lastX},${baselineY}`;
 const gridYLevels = [padTopPx, padTopPx + plotHeightPx / 2, baselineY];
 return html`<div class="wiki-page-app-chart-line-wrap">
   <svg class="wiki-page-app-chart-line-svg" viewBox="0 0 ${widthPx} ${heightPx}" role="img" aria-label="Line chart">
     ${gridYLevels.map((y) => svg`<line class="wiki-page-app-chart-gridline" x1="${padLeftPx}" y1="${y}" x2="${widthPx - padRightPx}" y2="${y}" />`)}
     ${count > 1 ? svg`<polygon class="wiki-page-app-chart-area" points="${areaPoints}" />` : nothing}
     <polyline class="wiki-page-app-chart-line" points="${polylinePoints}" />
     ${coords.map((pt) => svg`<circle class="wiki-page-app-chart-point" cx="${pt.x}" cy="${pt.y}" r="3.5"><title>${pt.label}: ${pt.value}</title></circle>`)}
   </svg>
   <div class="wiki-page-app-chart-axis">
     ${series.map((pt) => html`<span class="wiki-page-app-chart-axis-label" title="${pt.label}: ${pt.value}">${pt.label}</span>`)}
   </div>
 </div>`;
}

function renderPieChart(labels: string[], values: number[]): TemplateResult {
 const count = Math.max(labels.length, values.length);
 const items = Array.from({ length: count }, (_, i) => ({
  label: labels[i] ?? String(i + 1),
  value: Math.max(0, values[i] ?? 0),
  color: CHART_PIE_PALETTE[i % CHART_PIE_PALETTE.length] ?? CHART_PIE_PALETTE[0],
 }));
 const total = items.reduce((sum, entry) => sum + entry.value, 0);
 const radius = 42;
 const circumference = 2 * Math.PI * radius;
 let cumulativeOffset = 0;
 const segments = total > 0
  ? items.filter((entry) => entry.value > 0).map((entry) => {
   const fraction = entry.value / total;
   const length = fraction * circumference;
   const offset = -cumulativeOffset;
   cumulativeOffset += length;
   return { ...entry, length, offset, pct: Math.round(fraction * 100) };
  })
  : [];
 return html`<div class="wiki-page-app-chart-pie-wrap">
   <svg class="wiki-page-app-chart-pie-svg" viewBox="0 0 120 120" role="img" aria-label="Pie chart">
     <circle class="wiki-page-app-chart-pie-track" cx="60" cy="60" r="${radius}" />
     ${segments.map((seg) => svg`<circle
       class="wiki-page-app-chart-pie-segment"
       cx="60"
       cy="60"
       r="${radius}"
       stroke="${seg.color}"
       stroke-dasharray="${seg.length} ${circumference}"
       stroke-dashoffset="${seg.offset}"
       transform="rotate(-90 60 60)"
     ><title>${seg.label}: ${seg.value} (${seg.pct}%)</title></circle>`)}
     <text class="wiki-page-app-chart-pie-total" x="60" y="64" text-anchor="middle">${total}</text>
   </svg>
   <div class="wiki-page-app-chart-legend">
     ${items.map((entry) => {
  const pct = total > 0 ? Math.round((entry.value / total) * 100) : 0;
  return html`<span class="wiki-page-app-chart-slice" title="${entry.label}: ${entry.value} (${pct}%)">
      <span class="wiki-page-app-chart-swatch" style="background:${entry.color}"></span>
      <span class="wiki-page-app-chart-legend-label">${entry.label}</span>
      <span class="wiki-page-app-chart-legend-pct">${pct}%</span>
    </span>`;
 })}
   </div>
 </div>`;
}

/**
 * Resolve the "step N of M" indicator text, appending the current step's
 * trimmed label when `stepLabels` provides one for the active 1-based step.
 */
function resolveStepsIndicatorText(currentNum: number, totalNum: number, labels: string[]): string {
 if (currentNum >= 1 && currentNum <= labels.length) {
  const currentStepLabel = labels[currentNum - 1]?.trim() ?? '';
  if (currentStepLabel.length > 0) {
   return `step ${currentNum} of ${totalNum} — ${currentStepLabel}`;
  }
 }
 return `step ${currentNum} of ${totalNum}`;
}

/**
 * Resolve the label on Steps' primary next button when optional stepLabels
 * are provided: previews the upcoming step ("Next → <label>"), uses "Finish"
 * on the final step, and preserves "next" when stepLabels is omitted.
 */
function resolveStepsNextLabel(currentNum: number, totalNum: number, labels: string[]): string {
 if (currentNum >= 1 && currentNum < labels.length) {
  const nextStepLabel = labels[currentNum]?.trim() ?? '';
  if (nextStepLabel.length > 0) {
   return `Next → ${nextStepLabel}`;
  }
 }
 if (labels.length > 0 && totalNum > 0 && currentNum >= totalNum) {
  return 'Finish';
 }
 return 'next';
}

function renderStepsActions(
 onBack: unknown,
 onNext: unknown,
 nextText: string,
): TemplateResult | typeof nothing {
 const hasBack = onBack != null && onBack !== nothing;
 const hasNext = onNext != null && onNext !== nothing;
 if (!hasBack && !hasNext) {
  return nothing;
 }
 const leading = hasBack
  ? html`<div class="wiki-page-app-steps-actions-leading"><button class="wiki-page-app-button" data-variant="secondary" @click=${(event: Event) => dispatchArtifactAction(event, { plan: asPlan(onBack) })}>back</button></div>`
  : nothing;
 const primary = hasNext
  ? html`<div class="wiki-page-app-steps-actions-primary"><button class="wiki-page-app-button" data-variant="primary" @click=${(event: Event) => dispatchArtifactAction(event, { plan: asPlan(onNext) })}>${nextText}</button></div>`
  : nothing;
 return html`<div class="wiki-page-app-steps-actions">
        ${leading}
        ${primary}
      </div>`;
}

interface NormalizedActionBarSlot {
 hasContent: boolean;
 content: unknown;
}

/**
 * Normalize an optional component slot that accepts either a single child or
 * an array of children.
 */
function normalizeActionBarSlot(slot: unknown): NormalizedActionBarSlot {
 if (slot == null || slot === nothing) {
  return { hasContent: false, content: nothing };
 }
 if (Array.isArray(slot)) {
  return slot.length > 0 ? { hasContent: true, content: slot } : { hasContent: false, content: nothing };
 }
 return { hasContent: true, content: slot };
}

function renderActionBarLeading(
 secondarySlot: NormalizedActionBarSlot,
 destructiveSlot: NormalizedActionBarSlot,
): TemplateResult | typeof nothing {
 if (!secondarySlot.hasContent && !destructiveSlot.hasContent) {
  return nothing;
 }
 const destructiveEl = destructiveSlot.hasContent
  ? html`<div class="wiki-page-app-action-bar-destructive">${destructiveSlot.content}</div>`
  : nothing;
 const secondaryEl = secondarySlot.hasContent
  ? html`<div class="wiki-page-app-action-bar-secondary">${secondarySlot.content}</div>`
  : nothing;
 return html`<div class="wiki-page-app-action-bar-leading">
        ${destructiveEl}
        ${secondaryEl}
      </div>`;
}

/**
 * Gap tokens on the 4pt grid: sm=4px, md=8px, lg=16px, xl=24px.
 * A free-form CSS gap string is still accepted for off-rhythm exceptions.
 */
const GAP_TOKEN_PX: Record<string, string> = { sm: '4px', md: '8px', lg: '16px', xl: '24px' };
const ALIGN_VALUES = ['start', 'center', 'end', 'stretch'] as const;
const JUSTIFY_VALUES = ['start', 'center', 'end', 'between', 'around'] as const;
const ALIGN_SET: ReadonlySet<string> = new Set(ALIGN_VALUES);
const JUSTIFY_SET: ReadonlySet<string> = new Set(JUSTIFY_VALUES);

function resolveGapPx(gap: unknown): string | undefined {
 return typeof gap === 'string' ? (GAP_TOKEN_PX[gap] ?? gap) : undefined;
}

function resolveAlignAttr(align: unknown): string | typeof nothing {
 return typeof align === 'string' && ALIGN_SET.has(align) ? align : nothing;
}

function resolveJustifyAttr(justify: unknown): string | typeof nothing {
 return typeof justify === 'string' && JUSTIFY_SET.has(justify) ? justify : nothing;
}

function resolveWrapAttr(wrap: unknown): 'wrap' | 'nowrap' | undefined {
 if (wrap === true) {
  return 'wrap';
 }
 if (wrap === false) {
  return 'nowrap';
 }
 return undefined;
}

/**
 * Build the wiki library. Slot unions need every component's `.ref`, and
 * each component's own schema references those unions — refs are assembled
 * in dependency order, the full children union closes over all components
 * through `z.lazy` (Stack nests Stack, Card nests anything).
 */
function buildLibrary(): Library {
 const Text = defineComponent({
  name: 'Text',
  props: z.object({
   content: z.string(),
   variant: z.enum(['title', 'body', 'caption']).optional(),
  }),
  description:
   'A block of text rendered as a paragraph. Optional `variant` sets the size tier: `title` (large heading-style), `body` (default), or `caption` (small secondary).',
  component: (({ content, variant }) =>
   html`<p class="wiki-page-app-text" data-variant=${typeof variant === 'string' ? variant : nothing}>${typeof content === 'string' ? content : ''}</p>`) as WikiRenderer,
 });

 const Table = defineComponent({
  name: 'Table',
  props: z.object({
   columns: z.array(z.string()),
   rows: z.array(z.array(z.union([z.string(), z.number(), z.boolean(), z.null()]))).optional(),
  }),
  description: 'A data table. `columns` are the header labels, `rows` are arrays of cell values.',
  component: (({ columns, rows }) => {
   const headers = Array.isArray(columns) ? columns.filter((h): h is string => typeof h === 'string') : [];
   const body = Array.isArray(rows) ? rows.filter((r0): r0 is unknown[] => Array.isArray(r0)) : [];
   const headerCells = headers.map((h) => html`<th>${h}</th>`);
   const bodyRows = body.map((row) => {
    const rowCells = row.map((cell) => html`<td>${cell}</td>`);
    return html`<tr>${rowCells}</tr>`;
   });
   return html`<div class="wiki-page-app-table-wrap">
        <table class="wiki-page-app-table">
          <thead><tr>${headerCells}</tr></thead>
          <tbody>${bodyRows}</tbody>
        </table>
      </div>`;
  }) as WikiRenderer,
 });

 const Chart = defineComponent({
  name: 'Chart',
  props: z.object({
   type: z.enum(['bar', 'line', 'pie']),
   title: z.string().optional(),
   labels: z.array(z.string()).optional(),
   values: z.array(z.number()).optional(),
  }),
  description: 'A bar, inline SVG line, or inline SVG donut/pie chart drawn from `labels`/`values` pairs.',
  component: (({ type, title, labels, values }) => {
   const labelsList = Array.isArray(labels) ? labels.filter((x): x is string => typeof x === 'string') : [];
   const valuesList = Array.isArray(values) ? values.filter((x): x is number => typeof x === 'number') : [];
   const chartType = type === 'line' || type === 'pie' ? type : 'bar';
   let body: TemplateResult;
   if (chartType === 'line') {
    body = renderLineChart(labelsList, valuesList);
   } else if (chartType === 'pie') {
    body = renderPieChart(labelsList, valuesList);
   } else {
    body = renderBarChart(labelsList, valuesList);
   }
   return html`<figure class="wiki-page-app-chart" data-chart-type="${chartType}">
        ${typeof title === 'string' ? html`<figcaption>${title}</figcaption>` : nothing}
        ${body}
      </figure>`;
  }) as WikiRenderer,
 });

 /** Input's `value` and `disabled` props are reactive: state flows in, @Set/@Reset flows out. */
 const InputSchema = z.object({
  label: z.string().optional(),
  value: z.string().optional(),
  onChange: action().optional(),
  placeholder: z.string().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(InputSchema.shape.value);
 markReactive(InputSchema.shape.disabled);
 const Input = defineComponent({
  name: 'Input',
  props: InputSchema,
  description: 'A text input bound to a $variable; `onChange` runs live on keystroke (with debounced server persistence) and flushes immediately on blur/Enter — use @Set($var, $value). Optional trailing `disabled` boolean.',
  component: (({ label, placeholder, value, onChange, disabled }) => {
   const fireInput = (event: Event) => {
    dispatchArtifactAction(event, {
     plan: asPlan(onChange),
     value: event.currentTarget instanceof HTMLInputElement ? event.currentTarget.value : undefined,
     debounceFlush: true,
    });
   };
   const fireChange = (event: Event) => {
    dispatchArtifactAction(event, {
     plan: asPlan(onChange),
     value: event.currentTarget instanceof HTMLInputElement ? event.currentTarget.value : undefined,
    });
   };
   return html`<label class="wiki-page-app-field">
        ${typeof label === 'string' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
        <input
          class="wiki-page-app-input"
          placeholder="${typeof placeholder === 'string' ? placeholder : ''}"
          .value="${live(typeof value === 'string' ? value : '')}"
          ?disabled=${disabled === true}
          @input=${fireInput}
          @change=${fireChange}
        />
      </label>`;
  }) as WikiRenderer,
 });

 const SelectSchema = z.object({
  label: z.string().optional(),
  value: z.string().optional(),
  onChange: action().optional(),
  options: z.array(z.union([z.string(), z.number()])).optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(SelectSchema.shape.value);
 markReactive(SelectSchema.shape.disabled);
 const Select = defineComponent({
  name: 'Select',
  props: SelectSchema,
  description: 'A dropdown bound to a $variable choosing one of `options`. Optional trailing `disabled` boolean.',
  component: (({ label, options, value, onChange, disabled }) => {
   const fire = (event: Event) => {
    dispatchArtifactAction(event, {
     plan: asPlan(onChange),
     value: event.currentTarget instanceof HTMLSelectElement ? event.currentTarget.value : undefined,
    });
   };
   const choices = Array.isArray(options) ? options.filter((o): o is string | number => typeof o === 'string' || typeof o === 'number') : [];
   const selectedValue = typeof value === 'string' || typeof value === 'number' ? String(value) : '';
   return html`<label class="wiki-page-app-field">
        ${typeof label === 'string' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
        <select class="wiki-page-app-select" ?disabled=${disabled === true} @change=${fire}>
          ${choices.map(
    (option) =>
     html`<option value="${option}" ?selected=${String(option) === selectedValue}>${option}</option>`,
   )}
        </select>
      </label>`;
  }) as WikiRenderer,
 });

 /**
  * Combobox renders a type-to-filter autocomplete input bound to a $variable.
  * Accepts reactive `options` (e.g. from `Query(...)` + `@Pluck(...)`), narrows
  * suggestions as the user types, and allows custom entries when `allowCustom`
  * is true (the default).
  * Positional order: placeholder?, value, onChange, options, allowCustom?, label?, disabled?
  */
 const ComboboxSchema = z.object({
  placeholder: z.string().optional(),
  value: z.string().optional(),
  onChange: action().optional(),
  options: z.array(z.union([z.string(), z.number()])).optional(),
  allowCustom: z.boolean().optional(),
  label: z.string().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(ComboboxSchema.shape.value);
 markReactive(ComboboxSchema.shape.disabled);
 const Combobox = defineComponent({
  name: 'Combobox',
  props: ComboboxSchema,
  description:
   'A type-to-filter autocomplete combobox bound to a $variable: Combobox(placeholder?, value, onChange, options, allowCustom?, label?, disabled?). Narrows `options` (reactive string array, e.g. from @Pluck) as the user types. `allowCustom` defaults to true so new values can still be entered freely.',
  component: (({ placeholder, value, onChange, options, allowCustom, label, disabled }) => {
   const opts = Array.isArray(options)
    ? options.filter((o): o is string | number => typeof o === 'string' || typeof o === 'number').map(String)
    : [];
   const currentValue = typeof value === 'string' || typeof value === 'number' ? String(value) : '';
   return html`<wiki-page-app-combobox
    .placeholder=${typeof placeholder === 'string' ? placeholder : ''}
    .value=${currentValue}
    .onChangeAction=${onChange}
    .options=${opts}
    .allowCustom=${allowCustom !== false}
    .label=${typeof label === 'string' ? label : ''}
    .disabled=${disabled === true}
   ></wiki-page-app-combobox>`;
  }) as WikiRenderer,
 });

 const ButtonSchema = z.object({
  label: z.string(),
  action: action().optional(),
  variant: z.enum(['primary', 'secondary', 'ghost', 'danger']).optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(ButtonSchema.shape.disabled);
 const Button = defineComponent({
  name: 'Button',
  props: ButtonSchema,
  description:
   'A button that runs an action: @Set, @Reset, @Run, @ToAssistant, @OpenUrl, or Action([...]). A button with no action sends its label to the assistant. `variant` sets emphasis: `primary` (default), `secondary` (muted emphasis), `ghost` (tertiary), or `danger` (destructive). Optional fourth positional `disabled` boolean disables clicks. An empty or whitespace-only `label` is reported as an `empty-button-label` parse diagnostic.',
  component: (({ label, action: plan, variant, disabled }) => {
   const isDisabled = disabled === true;
   const fire = (event: Event) => {
    if (isDisabled) return;
    dispatchArtifactAction(event, {
     plan: (asPlan(plan) ?? { steps: [{ type: 'continue_conversation', message: typeof label === 'string' ? label : '' }] }),
    });
   };
   return html`<button class="wiki-page-app-button" data-variant=${typeof variant === 'string' ? variant : nothing} ?disabled=${isDisabled} @click=${fire}>${label}</button>`;
  }) as WikiRenderer,
 });

 /**
  * Countdown ticks down `seconds` and renders the remaining time; when it
  * hits zero it fires `onComplete` (e.g. @Set($step, $step + 1)). `seconds`
  * is reactive so a persisted/reassigned duration restarts the run.
  */
 const CountdownSchema = z.object({
  seconds: z.number(),
  label: z.string().optional(),
  onComplete: action().optional(),
  // Keep last so the natural positional forms Countdown(30),
  // Countdown(30, "label"), Countdown(30, "label", @action) bind correctly;
  // $binding flows by name in authored programs.
  running: z.boolean().optional(),
 });
 markReactive(CountdownSchema.shape.seconds);
 markReactive(CountdownSchema.shape.running);
 const Countdown = defineComponent({
  name: 'Countdown',
  props: CountdownSchema,
  description:
   'A live countdown from `seconds` down to 0, rendered as m:ss (h:mm:ss past an hour). It is IDLE until `running` is true — bind a $variable and start with @Set($running, true), e.g. Button("start", @Set($running, true)). running=false pauses; a fresh running=true after a finish restarts from full duration. When it reaches zero onComplete runs — pair the tally with @Set($running, false) there (Action([@Set($holds, $holds + 1), @Set($running, false)])) so the next start is a real false→true edge. The clock keeps ticking across seconds changes while running.',
  component: (({ seconds, label, running, onComplete }) => html`<wiki-page-app-countdown
        .seconds=${typeof seconds === 'number' ? seconds : 0}
        .label=${typeof label === 'string' ? label : ''}
        .running=${running === true}
        .onComplete=${onComplete}
      ></wiki-page-app-countdown>`) as WikiRenderer,
 });

 const Checklist = defineComponent({
  name: 'Checklist',
  props: z.object({
   name: z.string(),
   page: z.string().optional(),
   title: z.string().optional(),
  }),
  description:
   "A wiki checklist embedded in the page app, rendered from the page app page's checklist named `name`.",
  component: (({ name, page }) =>
   html`<wiki-checklist list-name="${name}" page="${typeof page === 'string' ? page : ''}"></wiki-checklist>`) as WikiRenderer,
 });

 const MapComponent = defineComponent({
  name: 'Map',
  props: z.object({
   name: z.string(),
   page: z.string().optional(),
  }),
  description: "A wiki map embedded in the page app, rendered from the page app page's map named `name`.",
  component: (({ name, page }) =>
   html`<wiki-map name="${name}" page="${typeof page === 'string' ? page : ''}"></wiki-map>`) as WikiRenderer,
 });

 const Survey = defineComponent({
  name: 'Survey',
  props: z.object({
   name: z.string(),
   page: z.string().optional(),
   title: z.string().optional(),
  }),
  description: "A wiki survey embedded in the page app, rendered from the page app page's survey named `name`.",
  component: (({ name, page }) =>
   html`<wiki-survey name="${name}" page="${typeof page === 'string' ? page : ''}"></wiki-survey>`) as WikiRenderer,
 });

 /**
  * Progress renders "N of M" with a progress bar. `current` is reactive so a
  * @Set to the bound $variable re-renders the bar live. Positional order
  * `total, current, label` matches the common call Progress($total, $done).
  */
 const ProgressSchema = z.object({
  total: z.number(),
  current: z.number().optional(),
  label: z.string().optional(),
 });
 markReactive(ProgressSchema.shape.current);
 const Progress = defineComponent({
  name: 'Progress',
  props: ProgressSchema,
  description:
   'A progress readout: "current of total" with a fill bar. Bind $variables — Progress($total, $done) — and @Set them to advance.',
  component: (({ total, current, label }) => {
   const totalNum = typeof total === 'number' ? total : 0;
   const currentNum = typeof current === 'number' ? current : 0;
   const pct = totalNum > 0 ? Math.min(100, Math.round((currentNum / totalNum) * 100)) : 0;
   return html`<div
       class="wiki-page-app-progress"
       role="progressbar"
       aria-valuemin="0"
       aria-valuemax="${totalNum}"
       aria-valuenow="${currentNum}"
     >
       <span class="wiki-page-app-progress-label">${typeof label === 'string' ? `${label}: ` : ''}${currentNum} of ${totalNum}</span>
       <div class="wiki-page-app-progress-bar"><div class="wiki-page-app-progress-fill" style="width:${pct}%"></div></div>
     </div>`;
  }) as WikiRenderer,
 });

 /**
  * Steps renders "step N of M" with optional back/next buttons wired to
  * actions and optional per-step labels. Positional order matches
  * Steps($i, 3, @Set($i, $i - 1), @Set($i, $i + 1), "label?", ["Step 1", ...]).
  */
 const StepsSchema = z.object({
  current: z.number(),
  total: z.number(),
  onBack: action().optional(),
  onNext: action().optional(),
  label: z.string().optional(),
  stepLabels: z.array(z.string()).optional(),
 });
 markReactive(StepsSchema.shape.current);
 markReactive(StepsSchema.shape.total);
 const Steps = defineComponent({
  name: 'Steps',
  props: StepsSchema,
  description:
   'A "step N of M" indicator for wizard-style apps with optional back/next buttons and optional per-step labels: Steps($i, 5, @Set($i, $i - 1), @Set($i, $i + 1), "label?", ["Warm-up", "Leg Swings", ...]). A button renders only when its action is provided, aligned with Back on the left and Next/Finish on the right. When `stepLabels` is provided, the indicator displays the current step name and the Next button previews the upcoming step ("Next → <label>", or "Finish" on the final step).',
  component: (({ current, total, onBack, onNext, label, stepLabels }) => {
   const currentNum = typeof current === 'number' ? current : 0;
   const totalNum = typeof total === 'number' ? total : 0;
   const labels = Array.isArray(stepLabels)
    ? stepLabels.filter((entry): entry is string => typeof entry === 'string')
    : [];
   const indicatorText = resolveStepsIndicatorText(currentNum, totalNum, labels);
   const nextText = resolveStepsNextLabel(currentNum, totalNum, labels);
   const labelEl = typeof label === 'string'
    ? html`<span class="wiki-page-app-steps-label">${label}</span>`
    : nothing;
   const actionsEl = renderStepsActions(onBack, onNext, nextText);
   return html`<div class="wiki-page-app-steps">
       ${labelEl}
       <span class="wiki-page-app-steps-indicator">${indicatorText}</span>
       ${actionsEl}
     </div>`;
  }) as WikiRenderer,
 });

 /**
  * MicButton renders a voice-input button that transcribes speech via the
  * browser's Web Speech API and submits the transcript to the page's chat as
  * a `continue_conversation` turn. `template` lets the page app encode intent
  * around the utterance — `{{transcript}}` is replaced with the recognised
  * text. Hold mode (default) records while the button is pressed and held;
  * tap mode toggles recording on and off with successive clicks.
  *
  * Browsers that do not support `SpeechRecognition` / `webkitSpeechRecognition`
  * (e.g. Firefox) render a disabled, labelled button — no errors, no blocking.
  * Note: Chrome's implementation sends audio to Google's servers; inform users
  * of this for self-hosted, privacy-sensitive deployments.
  */
 const MicButtonSchema = z.object({
  label: z.string(),
  template: z.string().optional(),
  mode: z.enum(['hold', 'tap']).optional(),
  disabled: z.boolean().optional(),
  onResult: action().optional(),
  lang: z.string().optional(),
  interim: z.boolean().optional(),
 });
 const MicButton = defineComponent({
  name: 'MicButton',
  props: MicButtonSchema,
  description:
   'A voice-input button that records speech (Web Speech API) and sends the recognised text to the page\'s chat assistant as a `continue_conversation` turn. `label` is the button text. `template` frames the utterance for the assistant — write any context and use `{{transcript}}` as the placeholder for the recognised speech (e.g. `"Research and price-check this idea: {{transcript}}"`); when absent the raw transcript is sent. `mode`: `"hold"` (press-and-hold, default) or `"tap"` (click to start, click again to stop). `disabled` disables the button. `onResult` is an optional extra action plan that runs in addition to the send (e.g. `@Set($draft, "")`). `lang` overrides the browser\'s default recognition language (BCP-47, e.g. `"en-US"`). `interim` controls whether a live partial transcript shows below the button while recording (default true). Degrades gracefully to a disabled control in browsers without SpeechRecognition support (Firefox). Note: browser-based speech recognition typically sends audio to an external service (e.g. Google) — inform users in privacy-sensitive deployments.',
  component: (({ label, template, mode, disabled, onResult, lang, interim }) =>
   html`<wiki-page-app-mic-button
    .label=${typeof label === 'string' ? label : 'Speak'}
    .template=${typeof template === 'string' ? template : undefined}
    .mode=${mode === 'tap' ? 'tap' : 'hold'}
    .disabled=${disabled === true}
    .onResult=${onResult}
    .recognitionLang=${typeof lang === 'string' ? lang : undefined}
    .interim=${interim !== false}
   ></wiki-page-app-mic-button>`) as WikiRenderer,
 });

 /**
  * The children union closes over every component, filled in once all refs
  * exist; schemas hold a `z.lazy` placeholder until then.
  */
 const childrenUnion: { current?: z.ZodType } = {};
 const childrenSlot = (): z.ZodType => z.lazy(() => { if (childrenUnion.current == null) { throw new Error('children union not yet built'); } return childrenUnion.current; });

 const Stack = defineComponent({
  name: 'Stack',
  props: z.object({
   children: childrenSlot(),
   direction: z.enum(['vertical', 'horizontal']).optional(),
   gap: z.union([z.string(), z.enum(['sm', 'md', 'lg', 'xl'])]).optional(),
   align: z.enum(ALIGN_VALUES).optional(),
   justify: z.enum(JUSTIFY_VALUES).optional(),
   wrap: z.boolean().optional(),
  }),
  description:
   'A flex container laying out children in one direction (default vertical). `gap` accepts spacing tokens on the 4pt grid ("sm"=4, "md"=8, "lg"=16, "xl"=24) or a raw CSS gap value. Optional `align` (cross-axis: "start" | "center" | "end" | "stretch"), `justify` (main-axis: "start" | "center" | "end" | "between" | "around"), and `wrap` (boolean: true wraps on overflow — default for horizontal Stacks — false disables wrapping). Horizontal Stacks stay horizontal on mobile and wrap only when children overflow container width; for compact horizontal rows without passing "horizontal", prefer `Flex`.',
  component: (({ direction, gap, align, justify, wrap, children }) => {
   const gapPx = resolveGapPx(gap);
   return html`<div
       class="wiki-page-app-stack"
       data-direction=${direction === 'horizontal' ? 'horizontal' : 'vertical'}
       data-align=${resolveAlignAttr(align)}
       data-justify=${resolveJustifyAttr(justify)}
       data-wrap=${resolveWrapAttr(wrap) ?? nothing}
       style=${gapPx != null
     ? `gap:${gapPx}`
     : nothing
    }
     >
       ${children ?? nothing}
     </div>`;
  }) as WikiRenderer,
 });

 /**
  * Flex is a horizontal-first CSS flexbox container that stays horizontal on
  * mobile and wraps cleanly only when children actually overflow the container
  * width.
  */
 const Flex = defineComponent({
  name: 'Flex',
  props: z.object({
   children: childrenSlot(),
   gap: z.union([z.string(), z.enum(['sm', 'md', 'lg', 'xl'])]).optional(),
   align: z.enum(ALIGN_VALUES).optional(),
   justify: z.enum(JUSTIFY_VALUES).optional(),
   wrap: z.boolean().optional(),
   direction: z.enum(['row', 'column']).optional(),
  }),
  description:
   'A horizontal-first CSS flexbox container that keeps items side-by-side on mobile and wraps cleanly only when children overflow the container width. Use `Flex` for compact inline rows like `[Text(name), Badge("Tag")]`, button pairs `[Button("Shop"), Button("Restocked")]`, wrapping chip/badge rows, or centering standalone controls like `Flex([MicButton("Dictate")], "sm", "center", "center")`. Positional args: children, `gap?` ("sm"=4, "md"=8, "lg"=16, "xl"=24, or CSS gap; default 8px), `align?` ("start" | "center" | "end" | "stretch"; default "center" in row, "stretch" in column), `justify?` ("start" | "center" | "end" | "between" | "around"), `wrap?` (boolean; default true), `direction?` ("row" | "column"; default "row").',
  component: (({ gap, align, justify, wrap, direction, children }) => {
   const gapPx = resolveGapPx(gap);
   return html`<div
       class="wiki-page-app-flex"
       data-direction=${direction === 'column' ? 'column' : 'row'}
       data-align=${resolveAlignAttr(align)}
       data-justify=${resolveJustifyAttr(justify)}
       data-wrap=${resolveWrapAttr(wrap) ?? 'wrap'}
       style=${gapPx != null
     ? `gap:${gapPx}`
     : nothing
    }
     >
       ${children ?? nothing}
     </div>`;
  }) as WikiRenderer,
 });

 const CardSchema = z.object({
  title: z.string().optional(),
  children: z.union([z.string(), childrenSlot()]),
  // Variant LAST in key order so positional Card("title", [...]) is untouched.
  // backgroundImage binds AFTER variant (fourth positional); the `Image`
  // component (PLAN-1320 imagery) renders uploads as standalone content.
  variant: z.enum(['default', 'elevated', 'outlined', 'filled', 'accent']).optional(),
  // Only accepted through the render-time allowlist (safeBackgroundImageUrl);
  // the parse layer type-checks strings, the renderer drops unsafe schemes so
  // no javascript:/data:/protocol-relative value can reach a CSS url() token.
  backgroundImage: z.string().optional(),
 });

 const Card = defineComponent({
  name: 'Card',
  props: CardSchema,
  description:
   'A card with an optional title and content — a plain string or the card\'s children. The program entry is `root = Card(...)` with children as the second positional argument. Optional third positional `variant`: "elevated" (stronger shadow), "outlined" (flat border), "filled" (sunken bg), or "accent" (accent-tinted wash). Optional fourth positional `backgroundImage`: a fully-qualified https:// URL or a wiki upload URL (/uploads/<hash>?filename=...) rendered as a cover-fit backdrop with an automatic theme-tinted contrast scrim; unsafe values (javascript:, data:, protocol-relative, http://) are silently dropped.',
  component: (({ title, children, variant, backgroundImage }) => {
   const safeCardBackgroundUrl = safeBackgroundImageUrl(backgroundImage);
   return html`<div
     class="wiki-page-app-card"
     data-variant=${typeof variant === 'string' ? variant : nothing}
     data-bg-image=${safeCardBackgroundUrl != null ? 'true' : nothing}
     style=${safeCardBackgroundUrl != null ? cardBackgroundImageStyle(safeCardBackgroundUrl) : nothing}
   >
     ${typeof title === 'string'
     ? html`<h3 class="wiki-page-app-card-title">${title}</h3>`
     : nothing}
     <div class="wiki-page-app-card-body">
       ${children ?? nothing}
     </div>
   </div>`;
  }) as WikiRenderer,
 });


 /**
  * Grid lays out children in a multi-column grid: `Grid([...], 2, "lg")` or the
  * `Grid([...], "sidebar")` preset (240px + rest). Children first, matching every
  * other container in the library; `cols` accepts 2, 3, or "sidebar"; `gap` reuses
  * the Stack spacing tokens. Grids collapse to a single column below 520px.
  */
 const Grid = defineComponent({
  name: 'Grid',
  props: z.object({
   children: childrenSlot(),
   // zod v4 renders multi-value z.literal as a JSON-schema enum leaf, which
   // lang-core DOES validate (composite anyOf slots are skipped, enum leaves are
   // not) — out-of-vocabulary cols is rejected at parse time with type-mismatch.
   cols: z.literal([2, 3, 'sidebar']).optional(),
   gap: z.union([z.string(), z.enum(['sm', 'md', 'lg', 'xl'])]).optional(),
  }),
  description:
   'A grid container with 2 or 3 columns (children span one column each) or the "sidebar" preset (240px main column + flexible rest). Children FIRST, then cols (2, 3, or "sidebar"), then optional gap ("sm"=4, "md"=8, "lg"=16, "xl"=24 on the 4pt grid). Wrap children in Span(n, [...]) to span n columns. Collapses to one column on small screens.',
  component: (({ cols, gap, children }) => {
   const gapPx = resolveGapPx(gap);
   const colsAttr = cols === 2 || cols === 3 || cols === 'sidebar' ? cols : nothing;
   return html`<div
      class="wiki-page-app-grid"
      data-cols=${colsAttr}
      style=${gapPx != null ? `gap:${gapPx}` : nothing}
    >
      ${Array.isArray(children) ? children : []}
    </div>`;
  }) as WikiRenderer,
 });

 /**
  * Span(n, [...]) wraps Grid children that should span n columns. Count FIRST
  * (deliberately unlike Grid): `n` is a mandatory typed integer, so a reversed
  * `Span([children], 2)` call fails validation instead of silently mis-binding.
  * Outside a Grid it renders as a plain block.
  */
 const Span = defineComponent({
  name: 'Span',
  props: z.object({
   // z.literal([1,2,3]) renders a JSON-schema enum leaf — lang-core DOES validate
   // those (composite anyOf slots are skipped): Span(5) is a parse-time type-mismatch,
   // matching Grid's cols enforcement. Renderer emits grid-column: span n inline.
   n: z.literal([1, 2, 3]),
   children: childrenSlot(),
  }),
  description:
   'A wrapper making its children span n grid columns inside a Grid (count FIRST: Span(2, [children])). n accepts 1, 2, or 3 — out-of-range values are rejected at parse time. Rendered as grid-column: span n inline (a span wider than the grid\'s columns creates implicit CSS-grid columns — prefer spans ≤ the grid\'s cols); collapses on small screens; outside a Grid it renders as a plain block.',
  component: (({ n, children }) => {
   // lang-core's enum check skips non-scalars, so a reversed Span([children], n)
   // can slip an array into n — guard here: non-numeric n renders a plain block.
   const isNum = typeof n === 'number';
   return html`<div
      class="wiki-page-app-span"
      data-span=${isNum ? n : nothing}
      style=${isNum ? `grid-column: span ${n}` : nothing}
    >
      ${Array.isArray(children) ? children : []}
    </div>`;
  }) as WikiRenderer,
 });

 /**
  * Divider renders a horizontal rule separating content blocks.
  */
 const Divider = defineComponent({
  name: 'Divider',
  props: z.object({}),
  description: 'A horizontal rule separating content blocks.',
  component: (() => html`<hr class="wiki-page-app-divider">`) as WikiRenderer,
 });

 const actionBarItemSlot = (): z.ZodType => z.lazy(() => {
  const item = z.union([Button.ref, MicButton.ref, Text.ref, Badge.ref]);
  return z.union([item, z.array(item)]);
 });

 /**
  * ActionBar renders a canonical footer bar for card/wizard/form views:
  * - `primary` (first positional, required): the single primary CTA, pinned to the trailing (right) edge.
  * - `secondary` (second positional, optional): Back/Cancel/secondary buttons on the leading (left) edge.
  * - `destructive` (third positional, optional): Reset/Delete actions isolated on the far leading edge, never adjacent to primary.
  */
 const ActionBar = defineComponent({
  name: 'ActionBar',
  props: z.object({
   primary: actionBarItemSlot(),
   secondary: actionBarItemSlot().optional(),
   destructive: actionBarItemSlot().optional(),
  }),
  description:
   'Canonical footer action bar for step/wizard/form cards: ActionBar(primary, secondary?, destructive?). Pins `primary` (the single primary CTA, e.g. Button("Next → …", @action)) to the right edge — even on step 1 when `secondary` is omitted (never use empty-label ghost buttons as spacers). Places `secondary` (Back/Cancel/ghost or secondary buttons) on the left edge, and visually isolates `destructive` (Reset/Delete danger actions) on the far left away from the primary CTA.',
  component: (({ primary, secondary, destructive }) => {
   const primarySlot = normalizeActionBarSlot(primary);
   const secondarySlot = normalizeActionBarSlot(secondary);
   const destructiveSlot = normalizeActionBarSlot(destructive);
   const leadingEl = renderActionBarLeading(secondarySlot, destructiveSlot);
   return html`<div class="wiki-page-app-action-bar" role="group" aria-label="Actions">
       ${leadingEl}
       <div class="wiki-page-app-action-bar-primary">
         ${primarySlot.content}
       </div>
     </div>`;
  }) as WikiRenderer,
 });

 /**
  * SectionHeader renders a titled section divider: title, hairline rule, optional
  * trailing content (a Badge, a count Text). Positional: title, trailing?
  */
 const SectionHeader = defineComponent({
  name: 'SectionHeader',
  props: z.object({
   title: z.string(),
   trailing: childrenSlot().optional(),
  }),
  description:
   'A section header row: the `title` on the left, a hairline rule, then optional trailing content (e.g. a Badge). SectionHeader("Workout", [Badge("4 sets")]).',
  component: (({ title, trailing }) =>
   html`<div class="wiki-page-app-section-header">
      <h4 class="wiki-page-app-section-header-title">${typeof title === 'string' ? title : ''}</h4>
      <span class="wiki-page-app-section-header-rule"></span>
      ${Array.isArray(trailing) ? trailing : nothing}
    </div>`) as WikiRenderer,
 });

 /**
  * Badge renders a small inline pill label. Kinds reuse the existing
  * opaque semantic token pairs (PLAN-1302): accent pair, sunken chip,
  * transparent ghost, error pair, with "accent" outlined heavier.
  * Non-interactive — purely visual.
  */
 const Badge = defineComponent({
  name: 'Badge',
  props: z.object({
   label: z.string(),
   variant: z.enum(['default', 'primary', 'secondary', 'ghost', 'danger', 'accent']).optional(),
  }),
  description:
   'A small inline pill label for statuses and counts. `label` is the text; optional second positional `variant` sets emphasis: "primary" (default, accent-tinted), "secondary" (muted bordered chip), "ghost" (transparent), "danger" (error-tinted), or "accent" (accent-tinted with matching outline). Non-interactive.',
  component: (({ label, variant }) =>
   html`<span
    class="wiki-page-app-badge"
    aria-label=${typeof label === 'string' ? label : ''}
    data-variant=${typeof variant === 'string' ? variant : nothing}
   >${typeof label === 'string' ? label : ''}</span>`) as WikiRenderer,
 });


 /** True only when `value` names an icon in the curated registry. */
 const isIconName = (value: string): value is IconName => value in ICON_LIBRARY;

 /**
  * Icon renders a curated inline SVG glyph by name (PLAN-1302 PR5, issue
  * #1320). It inherits the surrounding text color via `stroke="currentColor"`,
  * sizes with `font-size`/`1em`, and never fetches anything external. It is
  * non-interactive — purely visual, dispatches no action, and takes no
  * children.
  */
 const Icon = defineComponent({
  name: 'Icon',
  props: z.object({
   name: z.enum(ICON_NAMES),
  }),
  description:
   'A small inline SVG icon drawn from the wiki-curated set: check, close, info, warn, error, chevron-left, chevron-right, arrow-left, arrow-right, play, pause, calendar, clock, user, image. The icon follows the current text color and never fetches anything external. Non-interactive.',
  component: (({ name }) => {
   const label = typeof name === 'string' && isIconName(name) ? name : undefined;
   if (label === undefined) return html`${nothing}`;
   const fragment = ICON_LIBRARY[label];
   return html`<span
    class="wiki-page-app-icon"
    data-icon="${label}"
    aria-hidden="true"
   ><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${fragment}</svg></span>`;
  }) as WikiRenderer,
 });


 /**
  * Avatar renders a circular avatar image with an initials fallback
  * (issue #1320, PLAN-1302 B3): `src` accepts an uploaded-file
  * (`FileStorageService` `/uploads/...`) URL or an http(s) image URL;
  * unsafe scheme literals and non-strings render the fallback instead of
  * the image. When `src` is absent or the image fails to load the browser
  * fires `error` and the wrapper gets `data-broken`, revealing the
  * `initials` fallback (blank initials render the curated `user` glyph).
  * Non-interactive — purely visual, dispatches no action, no children.
  */
 const Avatar = defineComponent({
  name: 'Avatar',
  props: z.object({
   src: z.string().optional(),
   initials: z.string().optional(),
   size: z.enum(['sm', 'md', 'lg']).optional(),
  }),
  description:
   'A circular avatar image. `src` accepts an uploaded-file URL (a FileStorageService `/uploads/...` link) or an http(s) image URL; when `src` is absent, unsafe, or fails to load, the `initials` fallback shows instead (blank initials fall back to a person glyph). `size` sets the diameter: "md" (32px, default), "sm" (24px), or "lg" (48px). Non-interactive.',
  component: (({ src, initials, size }) => {
   // An agent-authored program is untrusted data: only http(s) URLs and
   // same-origin relative paths (the FileStorageService `/uploads/...`
   // shape) become an `<img>` fetch. Anything else falls back outright.
   const srcStr = typeof src === 'string' ? src : '';
   const srcIsSafe = /^https?:\/\//i.test(srcStr) || (srcStr.startsWith('/') && !srcStr.startsWith('//'));
   const initialsText =
    typeof initials === 'string' ? initials.trim().slice(0, 2).toUpperCase() : '';
   // A failed `<img>` load fires `error`: stamp the wrapper so CSS hides
   // the image and reveals the un-scaled initials underneath. `@load`
   // clears the stamp again so a later re-render with a repaired `src`
   // shows the image instead of latching on the stale fallback forever.
   const fallback = initialsText !== ''
    ? html`<span class="wiki-page-app-avatar-fallback">${initialsText}</span>`
    : html`<span class="wiki-page-app-avatar-fallback"
       aria-hidden="true"
      ><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${ICON_LIBRARY.user}</svg></span>`;
   return html`<span
    class="wiki-page-app-avatar"
    data-size=${size === 'sm' || size === 'lg' ? size : 'md'}
    role="img"
    aria-label=${initialsText || 'avatar'}
   >${fallback}${srcStr !== '' && srcIsSafe
     ? html`<img
       class="wiki-page-app-avatar-img"
       src=${srcStr}
       alt=""
       loading="lazy"
       @error=${markImgBroken}
      @load=${clearImgBroken}
      />`
     : nothing}</span>`;
  }) as WikiRenderer,
 });

 /**
  * Skeleton renders a stateless shimmer placeholder that marks content
  * still loading (issue #1320, PLAN-1302 PR5): pure CSS — the span's
  * `data-kind` picks the shape ("text" line by default, "title" shorter
  * block, "card" block, "circle" placeholder matching Avatar md). The
  * optional second positional `loading` is a reactive `$boolean` gate for
  * Query-backed apps (PLAN-1320 "API alignment"):
  * while it is bound `false` the block disappears so the real content
  * takes its place — leave it unset and the shimmer shows
  * unconditionally. aria-hidden: it is decoration, not content.
  */
 const SkeletonSchema = z.object({
  kind: z.enum(['text', 'title', 'card', 'circle']).optional(),
  loading: z.boolean().optional(),
 });
 markReactive(SkeletonSchema.shape.loading);
 const Skeleton = defineComponent({
  name: 'Skeleton',
  props: SkeletonSchema,
  description:
   'A shimmering placeholder block for content still loading. `kind` sets the shape: "text" (default, a full-width line), "title" (a shorter block), "card" (a full-width rounded block), or "circle" (a 32px circular placeholder sized to match Avatar md). Optional second positional `loading`: bind a `$boolean` (Query-friendly) and the block disappears while it is false; leave it unset and the shimmer always shows. Pure CSS, stateless, non-interactive.',
  component: (({ kind, loading }) => {
   if (loading === false) return html`${nothing}`;
   return html`<span
   class="wiki-page-app-skeleton"
   data-kind=${kind === 'title' || kind === 'card' || kind === 'circle' ? kind : 'text'}
   aria-hidden="true"
  ></span>`;
  }) as WikiRenderer,
 });

 /**
  * List renders a bulleted or numbered list (issue #1320, PLAN-1320 B5):
  * `items` is an array of plain strings or Text children — strings render
  * as the bullet text, and any component child (typically Text) renders in
  * the bullet. `ordered` switches the semantic wrapper from `<ul>` to
  * `<ol>`. Entries that are neither a string nor a rendered child are
  * dropped at render time (an agent-authored program is untrusted data).
  * Non-interactive — purely visual, dispatches no action.
  */
 const List = defineComponent({
  name: 'List',
  props: z.object({
   items: z.array(z.union([z.string(), childrenSlot()])),
   ordered: z.boolean().optional(),
  }),
  description:
   'A bulleted or numbered list of items. First positional `items` is an array of plain strings (or Text children); the optional second positional `ordered` renders a numbered list when true (bulleted by default). Non-interactive.',
  component: (({ items, ordered }) => {
   // An agent-authored program is untrusted data: plain strings render as
   // the bullet text and rendered component children (typically Text)
   // render inside the li. Anything else — raw scalars, nested arrays —
   // is dropped at render time rather than interpolated.
   const entries = (Array.isArray(items) ? items : []).filter(
    (item): item is string | TemplateResult =>
     typeof item === 'string'
     // The `_$litType$` probe is Lit's private template marker (the same
     // discriminator renderer.ts's isTemplate uses); lit's class form can't
     // be shared here without an import cycle (renderer imports this file).
     || (typeof item === 'object' && item !== null && '_$litType$' in item),
   );
   if (entries.length === 0) return html`${nothing}`;
   const bullets = entries.map((item) => html`<li>${item}</li>`);
   return ordered === true
    ? html`<ol class="wiki-page-app-list">${bullets}</ol>`
    : html`<ul class="wiki-page-app-list">${bullets}</ul>`;
  }) as WikiRenderer,
 });

 /**
  * Image renders a content image from a validated URL (issue #1320,
  * PLAN-1320 B7 imagery): `src` accepts an uploaded-file
  * (`FileStorageService` `/uploads/...`) URL or a fully-qualified https://
  * URL; `http://`, `javascript:`, `data:`, and protocol-relative values are
  * rejected by the shared `isSafeImageUrl` allowlist and render the broken
  * fallback eagerly (no fetch is ever attempted). `alt` decides semantics —
  * non-empty alt makes an informative image (real `alt` text on the `<img>`);
  * an empty/absent alt makes a decorative one (`aria-hidden`, `alt=""`).
  * `width`/`height` are optional CSS-pixel numbers emitted as native
  * attributes; `fit` picks the object-fit: "cover" (default), "contain",
  * or "fill". A failed upload fetch fires `error` and stamps the wrapper
  * `data-broken` (mirroring Avatar's stamp-or-placeholder contract), which
  * hides the `<img>` and reveals a curated `image`-glyph fallback; `@load`
  * clears the stamp so a repaired src is not latched hidden.
  * Non-interactive — purely visual, dispatches no action, no children.
  */
 const Image = defineComponent({
  name: 'Image',
  props: z.object({
   src: z.string(),
   alt: z.string().optional(),
   width: z.number().optional(),
   height: z.number().optional(),
   fit: z.enum(['cover', 'contain', 'fill']).optional(),
  }),
  description:
   'A content image. First positional `src` accepts an uploaded-file URL (a FileStorageService `/uploads/...` link) or a fully-qualified https:// URL; unsafe values (http://, javascript:, data:, protocol-relative) are rejected and render a broken-image fallback instead of fetching. Optional `alt` (decorative when empty or absent — pass real alt text for informative images), `width`/`height` in CSS pixels, and `fit`: "cover" (default), "contain", or "fill". Non-interactive.',
  component: (({ src, alt, width, height, fit }) => {
   // An agent-authored program is untrusted data: the shared scheme
   // allowlist decides whether an <img> fetch may happen at all. An unsafe
   // or non-string src renders the fallback eagerly (stamped data-broken,
   // no <img>) rather than dropping the component.
   const srcStr = typeof src === 'string' ? src : '';
   const srcIsSafe = isSafeImageUrl(srcStr);
   const safeUrl = srcIsSafe ? srcStr.trim() : undefined;
   const altText = typeof alt === 'string' ? alt : '';
   const decorative = altText === '';
   const widthPx = typeof width === 'number' ? width : undefined;
   const heightPx = typeof height === 'number' ? height : undefined;
   const fitValue = fit === 'contain' || fit === 'fill' ? fit : 'cover';
   const widthAttr = widthPx ?? nothing;
   const heightAttr = heightPx ?? nothing;
   const fallback = html`<span
     class="wiki-page-app-image-fallback"
     aria-hidden="true"
    ><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${ICON_LIBRARY.image}</svg></span>`;
   return html`<span
     class="wiki-page-app-image"
     data-fit=${fitValue}
     data-broken=${srcIsSafe ? nothing : 'true'}
     aria-hidden=${decorative ? 'true' : nothing}
     role=${decorative ? nothing : 'img'}
     aria-label=${decorative ? nothing : altText}
    >${fallback}${safeUrl != null
     ? html`<img
        class="wiki-page-app-image-img"
        src=${safeUrl}
        alt=${altText}
        width=${widthAttr}
        height=${heightAttr}
        loading="lazy"
        @error=${markImgBroken}
       @load=${clearImgBroken}
       />`
     : nothing}</span>`;
  }) as WikiRenderer,
 });

 /**
 * Tooltip wraps any children with a hover tooltip showing `text`.
 * Uses a CSS ::after pseudo-element driven by data-tooltip — no per-element
 * IDs, no JS, no popover API. Works in any slot; composable with Button,
 * Text, SectionHeader, etc.
 */
 const Tooltip = defineComponent({
  name: 'Tooltip',
  props: z.object({
   text: z.string(),
   children: childrenSlot().optional(),
  }),
  description:
   'Wraps children with a hover tooltip that shows `text`. CSS-only — no IDs needed. Tooltip("More info", [Button("?")]). Composes with any child: Button, Text, SectionHeader, etc.',
  component: (({ text, children }) =>
   html`<div
     class="wiki-page-app-tooltip-wrap"
     data-tooltip=${typeof text === 'string' ? text : ''}
     title=${typeof text === 'string' ? text : ''}
   >
     ${Array.isArray(children) ? children : nothing}
   </div>`) as WikiRenderer,
 });

 /**
  * Drawer renders a slide-in panel from one side of the viewport when `open`
  * is true. Clicking the backdrop dispatches `onClose`. Default placement is
  * right (most common for detail panels); "left", "bottom" are supported too.
  */
 const DrawerSchema = z.object({
  open: z.boolean().optional(),
  placement: z.enum(['left', 'right', 'bottom']).optional(),
  children: childrenSlot(),
  onClose: action().optional(),
 });
 markReactive(DrawerSchema.shape.open);
 const Drawer = defineComponent({
  name: 'Drawer',
  props: DrawerSchema,
  description:
   'A slide-in panel from one edge of the viewport when `open` is true. Bind `$open = false` and use @Set to open/close; clicking the backdrop dispatches `onClose` — use @Set($open, false). `placement` sets the edge: "right" (default), "left", or "bottom".',
  component: (({ open, placement, children, onClose }) => {
   if (open !== true) return html`${nothing}`;
   const close = (event: Event) => {
    dispatchArtifactAction(event, { plan: asPlan(onClose) });
   };
   const stopProp = (event: Event) => { event.stopPropagation(); };
   const side = typeof placement === 'string' ? placement : 'right';
   return html`<div class="wiki-page-app-drawer-backdrop" @click=${close}>
     <div
       class="wiki-page-app-drawer"
       data-placement=${side}
       role="dialog"
       aria-modal="true"
       @click=${stopProp}
     >
       <div class="wiki-page-app-drawer-body">
         ${Array.isArray(children) ? children : []}
       </div>
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 /**
  * Dialog renders a modal overlay when `open` is true. It uses CSS
  * position:fixed so it escapes normal page flow and overlays the viewport.
  * Bind `$open = false` and use @Set($open, true/false) to open/close.
  * Clicking the backdrop or the × button dispatches `onClose`.
  */
 const DialogSchema = z.object({
  title: z.string().optional(),
  open: z.boolean().optional(),
  children: childrenSlot(),
  onClose: action().optional(),
 });
 markReactive(DialogSchema.shape.open);
 const Dialog = defineComponent({
  name: 'Dialog',
  props: DialogSchema,
  description:
   'A modal overlay shown when `open` is true. Bind `$open = false` and open with @Set($open, true); close (backdrop click or × button) dispatches `onClose` — use @Set($open, false) there. `title` is the dialog header; `children` the content. Example: Dialog("Confirm", $open, Stack([Text("Sure?"), Button("yes"), Button("cancel", @Set($open, false), "secondary")]), @Set($open, false))',
  component: (({ title, open, children, onClose }) => {
   if (open !== true) return html`${nothing}`;
   const close = (event: Event) => {
    dispatchArtifactAction(event, { plan: asPlan(onClose) });
   };
   const stopProp = (event: Event) => { event.stopPropagation(); };
   return html`<div class="wiki-page-app-dialog-backdrop" @click=${close}>
     <div class="wiki-page-app-dialog" role="dialog" aria-modal="true" @click=${stopProp}>
       <div class="wiki-page-app-dialog-header">
         ${typeof title === 'string' ? html`<h3 class="wiki-page-app-dialog-title">${title}</h3>` : nothing}
         <button class="wiki-page-app-dialog-close" aria-label="Close" @click=${close}>×</button>
       </div>
       <div class="wiki-page-app-dialog-body">
         ${Array.isArray(children) ? children : []}
       </div>
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 /**
  * Toast renders a transient notification anchored to the bottom-right of the
  * viewport when `visible` is true. Clicking the × button dispatches `onDismiss`.
  * Positional order: message, visible, kind?, onDismiss?
  */
 const ToastSchema = z.object({
  message: z.string(),
  visible: z.boolean().optional(),
  kind: z.enum(['info', 'success', 'warning', 'error']).optional(),
  onDismiss: action().optional(),
  durationMs: z.number().optional(),
 });
 markReactive(ToastSchema.shape.visible);
 const Toast = defineComponent({
  name: 'Toast',
  props: ToastSchema,
  description:
   'A transient notification fixed at the bottom-right of the viewport when `visible` is true. `message` first; bind `$visible = false` and set to true to show it; `kind` tints: "info" (default), "success" (green), "warning" (amber), "error" (red). `onDismiss` fires when the × is clicked — use @Set($visible, false). Optional fifth positional `durationMs` auto-dismisses after that many milliseconds.',
  component: (({ message, visible, kind, onDismiss, durationMs }) => {
   if (visible !== true) return html`${nothing}`;
   const dismiss = (event: Event) => {
    dispatchArtifactAction(event, { plan: asPlan(onDismiss) });
   };
   const inner = html`<div
     class="wiki-page-app-toast"
     data-kind=${typeof kind === 'string' ? kind : 'info'}
     role="status"
   >
     <span class="wiki-page-app-toast-message">${typeof message === 'string' ? message : ''}</span>
     <button class="wiki-page-app-toast-dismiss" aria-label="Dismiss" @click=${dismiss}>×</button>
   </div>`;
   if (typeof durationMs === 'number' && durationMs > 0) {
    return html`<wiki-page-app-auto-toast
      .visible=${true}
      .durationMs=${durationMs}
      .onDismiss=${onDismiss}
    >${inner}</wiki-page-app-auto-toast>`;
   }
   return inner;
  }) as WikiRenderer,
 });

 /**
  * Switch renders a boolean toggle control bound to a $variable. Unlike
  * restyled Buttons, Switch communicates a binary on/off state visually.
  * Positional order: label, checked, onChange — mirrors Input/Select.
  */
 const SwitchSchema = z.object({
  label: z.string().optional(),
  checked: z.boolean().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(SwitchSchema.shape.checked);
 markReactive(SwitchSchema.shape.disabled);
 const Switch = defineComponent({
  name: 'Switch',
  props: SwitchSchema,
  description:
   'A toggle switch bound to a boolean $variable. `label` is the display label; `checked` the boolean state (bind a $variable); `onChange` the action that runs when the toggle fires — use @Set($var, $value) where $value is the new boolean. Optional trailing `disabled` boolean. Example: `Switch("Struggled", $struggled, @Set($struggled, $value))`.',
  component: (({ label, checked, onChange, disabled }) => {
   const isChecked = checked === true;
   const fire = (event: Event) => dispatchBooleanChange(event, onChange, isChecked);
   return html`<label class="wiki-page-app-switch-field">
     <span class="wiki-page-app-switch-track" aria-hidden="true">
       <input
         class="wiki-page-app-switch-input"
         type="checkbox"
         .checked=${isChecked}
         ?disabled=${disabled === true}
         @change=${fire}
       />
       <span class="wiki-page-app-switch-thumb"></span>
     </span>
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-switch-label">${label}</span>` : nothing}
   </label>`;
  }) as WikiRenderer,
 });

 /**
  * Checkbox renders a native boolean checkbox bound to a $variable. Unlike
  * the Switch's on/off visual metaphor, Checkbox is the standard square
  * checkmark control for boolean states like item completion or opt-ins.
  * Positional order: label, checked, onChange, disabled? — mirrors Switch.
  */
 const CheckboxSchema = z.object({
  label: z.string().optional(),
  checked: z.boolean().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(CheckboxSchema.shape.checked);
 markReactive(CheckboxSchema.shape.disabled);
 const Checkbox = defineComponent({
  name: 'Checkbox',
  props: CheckboxSchema,
  description:
   'A checkbox bound to a boolean $variable. `label` is the display label; `checked` the boolean state (bind a $variable); `onChange` the action that runs when the checkbox toggles — use @Set($var, $value) where $value is the new boolean. Optional trailing `disabled` boolean. Example: `Checkbox("Done", $done, @Set($done, $value))`.',
  component: (({ label, checked, onChange, disabled }) => {
   const isChecked = checked === true;
   const fire = (event: Event) => dispatchBooleanChange(event, onChange, isChecked);
   return html`<label class="wiki-page-app-checkbox-field">
     <input
       class="wiki-page-app-checkbox-input"
       type="checkbox"
       .checked=${isChecked}
       ?disabled=${disabled === true}
       @change=${fire}
     />
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-checkbox-label">${label}</span>` : nothing}
   </label>`;
  }) as WikiRenderer,
 });
 /**
  * Radio renders a single-choice radio group bound to a $variable. Each entry
  * in `options` becomes a radio button; exactly one matches `selected`.
  * Positional order: label, options, selected, onSelect, disabled? — mirrors Select.
  */
 const RadioSchema = z.object({
  label: z.string().optional(),
  options: z.array(z.union([z.string(), z.number()])).optional(),
  selected: z.union([z.string(), z.number()]).optional(),
  onSelect: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(RadioSchema.shape.selected);
 markReactive(RadioSchema.shape.disabled);
 const Radio = defineComponent({
  name: 'Radio',
  props: RadioSchema,
  description:
   'A radio group bound to a $variable choosing one of `options`. `label` is the group display label (optional); `options` the array of choices; `selected` the current choice (bind a $variable); `onSelect` the action that runs when the user picks an option — use @Set($var, $value) where $value is the chosen option. Optional trailing `disabled` boolean. Example: `Radio("Size", ["sm", "md", "lg"], $size, @Set($size, $value))`.',
  component: (({ label, options, selected, onSelect, disabled }) => {
   const choices = Array.isArray(options) ? options.filter((o): o is string | number => typeof o === 'string' || typeof o === 'number') : [];
   const selectedValue = typeof selected === 'string' || typeof selected === 'number' ? String(selected) : '';
   const isDisabled = disabled === true;
   const fire = (event: Event) => {
    dispatchArtifactAction(event, {
     plan: asPlan(onSelect),
     value: event.currentTarget instanceof HTMLInputElement ? event.currentTarget.value : undefined,
    });
   };
   const groupName = `wiki-page-app-radio-${Math.random().toString(36).slice(2, 10)}`;
   return html`<div class="wiki-page-app-radio-group" role="radiogroup">
    ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-radio-group-label">${label}</span>` : nothing}
    ${choices.map(
    (option) =>
     html`<label class="wiki-page-app-radio-field">
       <input
         class="wiki-page-app-radio-input"
         type="radio"
         name=${groupName}
         value="${option}"
         .checked=${String(option) === selectedValue}
         ?disabled=${isDisabled}
         @change=${fire}
       />
       <span class="wiki-page-app-radio-label">${option}</span>
     </label>`,
   )}
  </div>`;
  }) as WikiRenderer,
 });



 /**
  * Slider renders a numeric range control bound to a $variable. The value
  * stays on the bound $variable — @Set($var, $value) with the new numeric
  * value flows out on change so state survives reloads. `value` is reactive
  * so moves via @Set/@Reset flow back into the slider position.
  * Positional order: label, min, max, step, value, onChange, disabled? — mirrors Input.
  */
 const SliderSchema = z.object({
  label: z.string().optional(),
  min: z.number().optional(),
  max: z.number().optional(),
  step: z.number().optional(),
  value: z.number().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(SliderSchema.shape.value);
 markReactive(SliderSchema.shape.disabled);
 const Slider = defineComponent({
  name: 'Slider',
  props: SliderSchema,
  description:
   'A numeric range slider bound to a $variable. `label` is the display label; `min` the lowest allowed value (default 0); `max` the highest (default 100); `step` the granularity (default 1); `value` the current number (bind a $variable); `onChange` the action that runs when the slider changes — use @Set($var, $value) where $value is the new number. Optional trailing `disabled` boolean. Example: `Slider("Hold seconds", 5, 120, 5, $holdSeconds, @Set($holdSeconds, $value))`.',
  component: (({ label, min, max, step, value, onChange, disabled }) => {
   const minNum = typeof min === 'number' ? min : 0;
   const maxNum = typeof max === 'number' ? max : 100;
   const stepNum = typeof step === 'number' && step > 0 ? step : 1;
   const valueNum = typeof value === 'number' ? value : minNum;
   const fire = (event: Event) => {
    dispatchArtifactAction(event, {
     plan: asPlan(onChange),
     value: event.currentTarget instanceof HTMLInputElement ? Number(event.currentTarget.value) : undefined,
    });
   };
   return html`<label class="wiki-page-app-field wiki-page-app-slider-field">
        ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
        <input
          class="wiki-page-app-slider"
          type="range"
          min="${minNum}"
          max="${maxNum}"
          step="${stepNum}"
          .value="${valueNum}"
          ?disabled=${disabled === true}
          @input=${updateSliderReadout}
          @change=${fire}
        />
        <span class="wiki-page-app-slider-value">${valueNum}</span>
      </label>`;
  }) as WikiRenderer,
 });

 /**
  * NumberInput renders a numeric text field bound to a $variable. The value
  * stays on the bound $variable — @Set($var, $value) with the new numeric
  * value flows out on commit (the `change` event, not per keystroke) so state
  * survives reloads. `value` is reactive so @Set/@Reset flows back into the
  * field. Non-numeric input is rejected: the commit is ignored and the field
  * re-renders from the bound $variable. Positional order: label, min, max,
  * step, value, onChange, disabled? — mirrors Slider/Input.
  */
 const NumberInputSchema = z.object({
  label: z.string().optional(),
  min: z.number().optional(),
  max: z.number().optional(),
  step: z.number().optional(),
  value: z.number().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(NumberInputSchema.shape.value);
 markReactive(NumberInputSchema.shape.disabled);
 const NumberInput = defineComponent({
  name: 'NumberInput',
  props: NumberInputSchema,
  description:
   'A numeric input field bound to a $variable, committing on change (not per keystroke). `label` is the display label; `min` and `max` bound the allowed range when set; `step` is the increment granularity (default 1); `value` the current number (bind a $variable); `onChange` the action that runs when the value is committed — use @Set($var, $value) where $value is the new number. Non-numeric input is rejected. Optional trailing `disabled` boolean. Example: `NumberInput("Reps", 1, 100, 1, $reps, @Set($reps, $value))`.',
  component: (({ label, min, max, step, value, onChange, disabled }) => {
   const valueNum = typeof value === 'number' ? value : undefined;
   const fire = (event: Event) => {
    const input = event.currentTarget instanceof HTMLInputElement ? event.currentTarget : null;
    if (!input) return;
    if (input.value === '') {
     // Preserve-empty: no dispatch. The re-render from the reactive
     // $variable restores the committed value.
     return;
    }
    const parsed = Number(input.value);
    if (Number.isNaN(parsed)) {
     // Reject non-numeric input: do not dispatch. The re-render from the
     // reactive $variable restores the committed value.
     return;
    }
    dispatchArtifactAction(event, { plan: asPlan(onChange), value: parsed });
   };
   return html`<label class="wiki-page-app-field wiki-page-app-number-field">
        ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
        <input
          class="wiki-page-app-number-input"
          type="number"
          min="${typeof min === 'number' ? min : ''}"
          max="${typeof max === 'number' ? max : ''}"
          step="${typeof step === 'number' && step > 0 ? step : 1}"
          .value="${valueNum ?? ''}"
          ?disabled=${disabled === true}
          @change=${fire}
        />
      </label>`;
  }) as WikiRenderer,
 });


 /**
  * Textarea renders a multiline text field bound to a $variable. The value
  * stays on the bound $variable — @Set($var, $value) with the new text flows
  * out on commit (the `change` event, not per keystroke) so state survives
  * reloads. `value` is reactive so @Set/@Reset flows back into the field.
  * Positional order: label, placeholder, rows, value, onChange, disabled? — rows
  * defaults to 4.
  */
 const TextareaSchema = z.object({
  label: z.string().optional(),
  placeholder: z.string().optional(),
  rows: z.number().optional(),
  value: z.string().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(TextareaSchema.shape.value);
 markReactive(TextareaSchema.shape.disabled);
 const Textarea = defineComponent({
  name: 'Textarea',
  props: TextareaSchema,
  description:
   'A multiline text field bound to a $variable, committing on change (blur or Enter, not per keystroke). `label` is the display label; `placeholder` the hint text when empty; `rows` the visible line count (default 4); `value` the current text (bind a $variable); `onChange` the action that runs when the value is committed — use @Set($var, $value) where $value is the new text. Optional trailing `disabled` boolean. Example: `Textarea("Notes", undefined, 6, $notes, @Set($notes, $value))`.',
  component: (({ label, placeholder, rows, value, onChange, disabled }) => {
   const rowsNum = typeof rows === 'number' && rows > 0 ? Math.floor(rows) : 4;
   const fire = (event: Event) => {
    const textarea = event.currentTarget instanceof HTMLTextAreaElement ? event.currentTarget : null;
    if (!textarea) return;
    dispatchArtifactAction(event, { plan: asPlan(onChange), value: textarea.value });
   };
   return html`<label class="wiki-page-app-field wiki-page-app-textarea-field">
       ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
       <textarea
         class="wiki-page-app-textarea"
         rows="${rowsNum}"
         placeholder="${typeof placeholder === 'string' ? placeholder : ''}"
         .value="${typeof value === 'string' ? value : ''}"
         ?disabled=${disabled === true}
         @change=${fire}
       ></textarea>
     </label>`;
  }) as WikiRenderer,
 });

 /**
  * DatePicker renders a native date input bound to a $variable. The value
  * stays on the bound $variable — @Set($var, $value) with the new ISO date
  * string (yyyy-mm-dd) flows out on commit (the `change` event) so state
  * survives reloads. `value` is reactive so @Set/@Reset flows back into the
  * field. Date validity is enforced natively by the browser's `type=date`
  * input — no custom validation.
  * Positional order: label, value, onChange, disabled?.
  */
 const DatePickerSchema = z.object({
  label: z.string().optional(),
  value: z.string().optional(),
  onChange: action().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(DatePickerSchema.shape.value);
 markReactive(DatePickerSchema.shape.disabled);
 const DatePicker = defineComponent({
  name: 'DatePicker',
  props: DatePickerSchema,
  description:
   'A date picker bound to a $variable, committing on change. `label` is the display label; `value` the current date as an ISO string (yyyy-mm-dd, bind a $variable); `onChange` the action that runs when a date is picked — use @Set($var, $value) where $value is the new ISO date string. A missing or invalid value renders the empty (unset) picker. Optional trailing `disabled` boolean. Example: `DatePicker("Due date", $due, @Set($due, $value))`.',
  component: (({ label, value, onChange, disabled }) => {
   const valueStr = typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) ? value : '';
   const fire = (event: Event) => {
    const input = event.currentTarget instanceof HTMLInputElement ? event.currentTarget : null;
    if (!input) return;
    if (input.value === '') {
     // Preserve-empty: no dispatch. The re-render from the reactive
     // $variable restores the committed value.
     return;
    }
    dispatchArtifactAction(event, { plan: asPlan(onChange), value: input.value });
   };
   return html`<label class="wiki-page-app-field wiki-page-app-datepicker-field">
      ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
      <input
        class="wiki-page-app-datepicker"
        type="date"
        .value="${valueStr}"
        ?disabled=${disabled === true}
        @change=${fire}
      />
    </label>`;
  }) as WikiRenderer,
 });

 /**
  * Tabs renders a tab bar that shows one panel at a time. `labels` is the
  * array of tab headers (positional first), `children` the matching array of
  * content panels. Bind `$tab = 0` to persist the active tab across reloads:
  *   Tabs(["A","B"], [contentA, contentB], $tab, @Set($tab, $value))
  * Without `active`/`onTabChange` the first tab shows by default.
  */
 const TabsSchema = z.object({
  labels: z.array(z.string()),
  children: childrenSlot(),
  active: z.number().optional(),
  onTabChange: action().optional(),
 });
 markReactive(TabsSchema.shape.active);
 const Tabs = defineComponent({
  name: 'Tabs',
  props: TabsSchema,
  description:
   'A tab bar showing one panel at a time. `labels` first (array of tab header strings), `children` second (array of matching content panels). Bind `$tab = 0` → `Tabs(["A","B"], [contentA, contentB], $tab, @Set($tab, $value))` to make tab-switching persistent across reloads. Without binding, clicking tabs has no visible effect.',
  component: (({ labels, children, active, onTabChange }) => {
   const labelList = Array.isArray(labels) ? labels.filter((l): l is string => typeof l === 'string') : [];
   const childList = Array.isArray(children) ? children : [];
   const activeIdx = typeof active === 'number'
    ? Math.max(0, Math.min(Math.floor(active), labelList.length - 1))
    : 0;
   const tabButtons = labelList.map((label, i) => {
    const fire = (event: Event) => {
     dispatchArtifactAction(event, { plan: asPlan(onTabChange), value: i });
    };
    return html`<button
       class="wiki-page-app-tabs-tab"
       data-active=${i === activeIdx ? 'true' : 'false'}
       role="tab"
       aria-selected=${i === activeIdx ? 'true' : 'false'}
       @click=${fire}
     >${label}</button>`;
   });
   return html`<div class="wiki-page-app-tabs">
     <div class="wiki-page-app-tabs-list" role="tablist">${tabButtons}</div>
     <div class="wiki-page-app-tabs-panel" role="tabpanel">
       ${childList[activeIdx] ?? nothing}
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 /**
  * Accordion renders a collapsible section via the native <details>/<summary>
  * elements. The browser manages open/close state natively — no $variable needed.
  * Stack multiple Accordion components to form an accordion group.
  */
 const Accordion = defineComponent({
  name: 'Accordion',
  props: z.object({
   title: z.string(),
   children: childrenSlot(),
  }),
  description:
   'A collapsible section with a clickable header. `title` is the header label (positional first); `children` the collapsed content. The browser manages expanded state natively — no $variable needed. Stack multiple Accordions to form a group.',
  component: (({ title, children }) =>
   html`<details class="wiki-page-app-accordion">
     <summary class="wiki-page-app-accordion-summary">${typeof title === 'string' ? title : ''}</summary>
     <div class="wiki-page-app-accordion-content">
       ${Array.isArray(children) ? children : []}
     </div>
   </details>`) as WikiRenderer,
 });

 const StatSchema = z.object({
  label: z.string(),
  value: z.union([z.string(), z.number()]),
  delta: z.string().optional(),
  trend: z.enum(['up', 'down', 'neutral']).optional(),
  caption: z.string().optional(),
 });
 markReactive(StatSchema.shape.value);
 markReactive(StatSchema.shape.delta);
 const Stat = defineComponent({
  name: 'Stat',
  props: StatSchema,
  description:
   'A KPI metric tile displaying a prominent `value` under `label`, with optional `delta` pill (`trend`: "up" | "down" | "neutral") and `caption`. Pairs naturally with Grid and @Count/@Sum/@Avg.',
  component: (({ label, value, delta, trend, caption }) => {
   const valueText = typeof value === 'string' || typeof value === 'number' ? String(value) : '';
   const trendAttr = trend === 'up' || trend === 'down' || trend === 'neutral' ? trend : 'neutral';
   return html`<div class="wiki-page-app-stat">
     <span class="wiki-page-app-stat-label">${typeof label === 'string' ? label : ''}</span>
     <div class="wiki-page-app-stat-main">
       <span class="wiki-page-app-stat-value">${valueText}</span>
       ${typeof delta === 'string' && delta !== ''
        ? html`<span class="wiki-page-app-stat-delta" data-trend=${trendAttr}>${delta}</span>`
        : nothing}
     </div>
     ${typeof caption === 'string' && caption !== ''
      ? html`<span class="wiki-page-app-stat-caption">${caption}</span>`
      : nothing}
   </div>`;
  }) as WikiRenderer,
 });

 const Sparkline = defineComponent({
  name: 'Sparkline',
  props: z.object({
   values: z.array(z.number()),
   label: z.string().optional(),
   kind: z.enum(['line', 'bar']).optional(),
  }),
  description:
   'A compact inline SVG trend sparkline from numeric `values`. Optional `label` and `kind`: "line" (default) or "bar".',
  component: (({ values, label, kind }) => {
   const nums = Array.isArray(values) ? values.filter((v): v is number => typeof v === 'number') : [];
   const sparkKind = kind === 'bar' ? 'bar' : 'line';
   return renderSparkline(nums, typeof label === 'string' ? label : undefined, sparkKind);
  }) as WikiRenderer,
 });

 const StreakCalendar = defineComponent({
  name: 'StreakCalendar',
  props: z.object({
   dates: z.array(z.string()),
   weeks: z.number().optional(),
   label: z.string().optional(),
  }),
  description:
   'A GitHub-style habit heatmap calendar built from an array of ISO `YYYY-MM-DD` date strings. Optional `weeks` (default 12, clamped 1..52) and `label`. Displays current streak and total logged entries.',
  component: (({ dates, weeks, label }) => {
   const dateList = Array.isArray(dates) ? dates.filter((d): d is string => typeof d === 'string') : [];
   return renderStreakCalendar(
    dateList,
    typeof weeks === 'number' ? weeks : undefined,
    typeof label === 'string' ? label : undefined,
   );
  }) as WikiRenderer,
 });

 const Callout = defineComponent({
  name: 'Callout',
  props: z.object({
   title: z.string(),
   message: z.string(),
   kind: z.enum(['info', 'success', 'warning', 'error']).optional(),
  }),
  description:
   'An inline persistent alert banner inside a card: Callout(title, message, kind?). `kind`: "info" (default), "success", "warning", or "error".',
  component: (({ title, message, kind }) => {
   const calloutKind = kind === 'success' || kind === 'warning' || kind === 'error' ? kind : 'info';
   return html`<div class="wiki-page-app-callout" data-kind=${calloutKind} role="note">
     <strong class="wiki-page-app-callout-title">${typeof title === 'string' ? title : ''}</strong>
     <p class="wiki-page-app-callout-message">${typeof message === 'string' ? message : ''}</p>
   </div>`;
  }) as WikiRenderer,
 });

 const KeyValue = defineComponent({
  name: 'KeyValue',
  props: z.object({
   items: z.array(z.array(z.union([z.string(), z.number(), z.boolean()]))),
  }),
  description:
   'An aligned label/value definition list: KeyValue([["Prep", "10 min"], ["Servings", 4]]).',
  component: (({ items }) => {
   const pairs = Array.isArray(items)
    ? items.filter((entry): entry is (string | number | boolean)[] => Array.isArray(entry) && entry.length >= 2)
    : [];
   return html`<dl class="wiki-page-app-kv">
     ${pairs.map((pair) => html`<div class="wiki-page-app-kv-row">
       <dt>${String(pair[0])}</dt>
       <dd>${String(pair[1])}</dd>
     </div>`)}
   </dl>`;
  }) as WikiRenderer,
 });

 const EmptyState = defineComponent({
  name: 'EmptyState',
  props: z.object({
   title: z.string(),
   description: z.string().optional(),
   icon: z.enum(ICON_NAMES).optional(),
   action: z.lazy(() => Button.ref).optional(),
  }),
  description:
   'A centered zero-state block when a Query returns no rows: EmptyState(title, description?, icon?, actionButton?).',
  component: (({ title, description, icon, action: actionChild }) => {
   const iconGlyph = typeof icon === 'string' && isIconName(icon) ? ICON_LIBRARY[icon] : undefined;
   const hasAction = actionChild != null && actionChild !== nothing;
   return html`<div class="wiki-page-app-empty-state">
     ${iconGlyph
      ? html`<span class="wiki-page-app-icon wiki-page-app-empty-state-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${iconGlyph}</svg></span>`
      : nothing}
     <strong class="wiki-page-app-empty-state-title">${typeof title === 'string' ? title : ''}</strong>
     ${typeof description === 'string' && description !== ''
      ? html`<p class="wiki-page-app-empty-state-desc">${description}</p>`
      : nothing}
     ${hasAction ? html`<div class="wiki-page-app-empty-state-action">${actionChild}</div>` : nothing}
   </div>`;
  }) as WikiRenderer,
 });

 const SegmentedControlSchema = z.object({
  options: z.array(z.union([z.string(), z.number()])),
  selected: z.union([z.string(), z.number()]).optional(),
  onSelect: action().optional(),
  label: z.string().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(SegmentedControlSchema.shape.selected);
 markReactive(SegmentedControlSchema.shape.disabled);
 const SegmentedControl = defineComponent({
  name: 'SegmentedControl',
  props: SegmentedControlSchema,
  description:
   'A compact horizontal pill selector bound to a $variable: SegmentedControl(["7d", "30d", "All"], $range, @Set($range, $value), "Window?", disabled?).',
  component: (({ options, selected, onSelect, label, disabled }) => {
   const choices = Array.isArray(options) ? options.filter((o): o is string | number => typeof o === 'string' || typeof o === 'number') : [];
   const selectedStr = typeof selected === 'string' || typeof selected === 'number' ? String(selected) : '';
   const isDisabled = disabled === true;
   return html`<div class="wiki-page-app-segmented-field">
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
     <div class="wiki-page-app-segmented" role="radiogroup" aria-label=${typeof label === 'string' && label !== '' ? label : 'Options'}>
       ${choices.map((opt) => {
    const active = String(opt) === selectedStr;
    return html`<button
          type="button"
          class="wiki-page-app-segmented-btn"
          role="radio"
          aria-checked=${active ? 'true' : 'false'}
          data-active=${active ? 'true' : 'false'}
          ?disabled=${isDisabled}
          @click=${(event: Event) => {
      if (isDisabled) return;
      dispatchArtifactAction(event, { plan: asPlan(onSelect), value: opt });
     }}
        >${String(opt)}</button>`;
   })}
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 const RatingSchema = z.object({
  value: z.number().optional(),
  max: z.number().optional(),
  onChange: action().optional(),
  label: z.string().optional(),
  kind: z.enum(['star', 'heart', 'scale']).optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(RatingSchema.shape.value);
 markReactive(RatingSchema.shape.disabled);
 const Rating = defineComponent({
  name: 'Rating',
  props: RatingSchema,
  description:
   'A 1..max clickable rating control bound to a numeric $variable: Rating($score, 5, @Set($score, $value), "Difficulty?", "star"|"heart"|"scale", disabled?).',
  component: (({ value, max, onChange, label, kind, disabled }) => {
   const maxCount = typeof max === 'number' && Number.isFinite(max) ? Math.min(10, Math.max(1, Math.floor(max))) : 5;
   const currentVal = typeof value === 'number' && Number.isFinite(value) ? value : 0;
   const ratingKind = kind === 'heart' || kind === 'scale' ? kind : 'star';
   const isDisabled = disabled === true;
   const indices = Array.from({ length: maxCount }, (_, idx) => idx + 1);
   const glyphFor = (n: number): string => {
    if (ratingKind === 'scale') return String(n);
    if (ratingKind === 'heart') return n <= currentVal ? '♥' : '♡';
    return n <= currentVal ? '★' : '☆';
   };
   return html`<div class="wiki-page-app-rating-field">
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
     <div class="wiki-page-app-rating" data-kind=${ratingKind} role="radiogroup" aria-label=${typeof label === 'string' && label !== '' ? label : 'Rating'}>
       ${indices.map((n) => html`<button
         type="button"
         class="wiki-page-app-rating-btn"
         data-filled=${n <= currentVal ? 'true' : 'false'}
         aria-label="${n} of ${maxCount}"
         aria-checked=${n === currentVal ? 'true' : 'false'}
         ?disabled=${isDisabled}
         @click=${(event: Event) => {
     if (isDisabled) return;
     dispatchArtifactAction(event, { plan: asPlan(onChange), value: n });
    }}
       >${glyphFor(n)}</button>`)}
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 const StepperSchema = z.object({
  value: z.number(),
  onChange: action().optional(),
  min: z.number().optional(),
  max: z.number().optional(),
  step: z.number().optional(),
  label: z.string().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(StepperSchema.shape.value);
 markReactive(StepperSchema.shape.disabled);
 const Stepper = defineComponent({
  name: 'Stepper',
  props: StepperSchema,
  description:
   'A tactile − / + counter bound to a numeric $variable: Stepper($reps, @Set($reps, $value), min?, max?, step?, label?, disabled?).',
  component: (({ value, onChange, min, max, step, label, disabled }) => {
   const current = typeof value === 'number' && Number.isFinite(value) ? value : 0;
   const stepNum = typeof step === 'number' && step > 0 ? step : 1;
   const minNum = typeof min === 'number' && Number.isFinite(min) ? min : undefined;
   const maxNum = typeof max === 'number' && Number.isFinite(max) ? max : undefined;
   const isDisabled = disabled === true;
   const atMin = minNum !== undefined && current <= minNum;
   const atMax = maxNum !== undefined && current >= maxNum;
   const dec = (event: Event) => {
    if (isDisabled || atMin) return;
    const nextVal = minNum !== undefined ? Math.max(minNum, current - stepNum) : current - stepNum;
    dispatchArtifactAction(event, { plan: asPlan(onChange), value: nextVal });
   };
   const inc = (event: Event) => {
    if (isDisabled || atMax) return;
    const nextVal = maxNum !== undefined ? Math.min(maxNum, current + stepNum) : current + stepNum;
    dispatchArtifactAction(event, { plan: asPlan(onChange), value: nextVal });
   };
   return html`<div class="wiki-page-app-stepper-field">
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
     <div class="wiki-page-app-stepper">
       <button type="button" class="wiki-page-app-stepper-dec" aria-label="Decrease" ?disabled=${isDisabled || atMin} @click=${dec}>−</button>
       <span class="wiki-page-app-stepper-value">${current}</span>
       <button type="button" class="wiki-page-app-stepper-inc" aria-label="Increase" ?disabled=${isDisabled || atMax} @click=${inc}>+</button>
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 const ChipSelectSchema = z.object({
  options: z.array(z.string()),
  selected: z.array(z.string()).optional(),
  onChange: action().optional(),
  label: z.string().optional(),
  disabled: z.boolean().optional(),
 });
 markReactive(ChipSelectSchema.shape.selected);
 markReactive(ChipSelectSchema.shape.disabled);
 const ChipSelect = defineComponent({
  name: 'ChipSelect',
  props: ChipSelectSchema,
  description:
   'A multi-select toggleable chip group bound to a $string[] array: ChipSelect(["a", "b"], $tags, @Set($tags, $value), "Tags?", disabled?).',
  component: (({ options, selected, onChange, label, disabled }) => {
   const choices = Array.isArray(options) ? options.filter((o): o is string => typeof o === 'string') : [];
   const activeList = Array.isArray(selected) ? selected.filter((s): s is string => typeof s === 'string') : [];
   const activeSet = new Set(activeList);
   const isDisabled = disabled === true;
   return html`<div class="wiki-page-app-chips-field">
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-field-label">${label}</span>` : nothing}
     <div class="wiki-page-app-chips" role="group" aria-label=${typeof label === 'string' && label !== '' ? label : 'Choices'}>
       ${choices.map((opt) => {
    const isActive = activeSet.has(opt);
    return html`<button
          type="button"
          class="wiki-page-app-chip"
          aria-pressed=${isActive ? 'true' : 'false'}
          data-active=${isActive ? 'true' : 'false'}
          ?disabled=${isDisabled}
          @click=${(event: Event) => {
      if (isDisabled) return;
      const next = isActive ? activeList.filter((entry) => entry !== opt) : [...activeList, opt];
      dispatchArtifactAction(event, { plan: asPlan(onChange), value: next });
     }}
        >${opt}</button>`;
   })}
     </div>
   </div>`;
  }) as WikiRenderer,
 });

 const StopwatchSchema = z.object({
  label: z.string().optional(),
  running: z.boolean().optional(),
  onLap: action().optional(),
  onStop: action().optional(),
 });
 markReactive(StopwatchSchema.shape.running);
 const Stopwatch = defineComponent({
  name: 'Stopwatch',
  props: StopwatchSchema,
  description:
   'A count-up stopwatch with Start/Pause, Lap splits, and Reset: Stopwatch(label?, running?, onLap?, onStop?). `onLap` and `onStop` receive elapsed seconds as `$value`.',
  component: (({ label, running, onLap, onStop }) => html`<wiki-page-app-stopwatch
    .label=${typeof label === 'string' ? label : ''}
    .running=${running === true}
    .onLap=${onLap}
    .onStop=${onStop}
  ></wiki-page-app-stopwatch>`) as WikiRenderer,
 });

 const IntervalPhaseSchema = z.object({
  label: z.string(),
  seconds: z.number(),
 });
 const IntervalTimerSchema = z.object({
  phases: z.array(IntervalPhaseSchema),
  running: z.boolean().optional(),
  onPhaseComplete: action().optional(),
  onComplete: action().optional(),
 });
 markReactive(IntervalTimerSchema.shape.running);
 const isIntervalPhase = (value: unknown): value is IntervalPhase => {
  if (typeof value !== 'object' || value === null) return false;
  return (
   'label' in value && typeof value.label === 'string'
   && 'seconds' in value && typeof value.seconds === 'number'
  );
 };

 const IntervalTimer = defineComponent({
  name: 'IntervalTimer',
  props: IntervalTimerSchema,
  description:
   'A multi-phase routine timer that auto-advances through `{ label, seconds }` phases: IntervalTimer([{ label: "Hold", seconds: 30 }, { label: "Rest", seconds: 10 }], running?, onPhaseComplete?, onComplete?). `onPhaseComplete` receives the finished phase label as `$value`.',
  component: (({ phases, running, onPhaseComplete, onComplete }) => {
   const validPhases: IntervalPhase[] = Array.isArray(phases) ? phases.filter(isIntervalPhase) : [];
   return html`<wiki-page-app-interval-timer
     .phases=${validPhases}
     .running=${running === true}
     .onPhaseComplete=${onPhaseComplete}
     .onComplete=${onComplete}
   ></wiki-page-app-interval-timer>`;
  }) as WikiRenderer,
 });

 const WikiLink = defineComponent({
  name: 'WikiLink',
  props: z.object({
   page: z.string(),
   label: z.string().optional(),
   variant: z.enum(['link', 'button', 'secondary']).optional(),
  }),
  description:
   'An in-app navigation link to another wiki page (`/<page>/view`) without opening a new tab: WikiLink("hamstring_routine", "Open routine?", "link"|"button"|"secondary"). Unsafe identifiers render as plain text.',
  component: (({ page, label, variant }) => {
   const pageStr = typeof page === 'string' ? page.trim() : '';
   const text = typeof label === 'string' && label !== '' ? label : pageStr;
   if (!SAFE_WIKI_PAGE_RE.test(pageStr)) {
    return html`<span class="wiki-page-app-wikilink-invalid">${text}</span>`;
   }
   const linkVariant = variant === 'button' || variant === 'secondary' ? variant : 'link';
   return html`<a
     class="wiki-page-app-wikilink"
     data-variant=${linkVariant}
     href="/${encodeURIComponent(pageStr)}/view"
   >${text}</a>`;
  }) as WikiRenderer,
 });

 const CopyButton = defineComponent({
  name: 'CopyButton',
  props: z.object({
   label: z.string(),
   text: z.string(),
   variant: z.enum(['primary', 'secondary', 'ghost']).optional(),
  }),
  description:
   'A one-tap button that copies `text` to the clipboard and flashes "Copied!" confirmation: CopyButton("Copy list", $summary, "secondary"?).',
  component: (({ label, text, variant }) => html`<wiki-page-app-copy-button
    .label=${typeof label === 'string' ? label : 'Copy'}
    .text=${typeof text === 'string' ? text : ''}
    .variant=${typeof variant === 'string' ? variant : 'secondary'}
  ></wiki-page-app-copy-button>`) as WikiRenderer,
 });

 childrenUnion.current = z.union([
  Text.ref,
  Button.ref,
  Stack.ref,
  Flex.ref,
  Card.ref,
  Grid.ref,
  Span.ref,
  Divider.ref,
  SectionHeader.ref,
  ActionBar.ref,
  Table.ref,
  Chart.ref,
  Input.ref,
  Select.ref,
  Combobox.ref,
  Switch.ref,
  Checkbox.ref,
  Radio.ref,
  Slider.ref,
  NumberInput.ref,
  Textarea.ref,
  DatePicker.ref,
  Drawer.ref,
  Dialog.ref,
  Toast.ref,
  Checklist.ref,
  MapComponent.ref,
  Survey.ref,
  Countdown.ref,
  Progress.ref,
  Steps.ref,
  Tabs.ref,
  Accordion.ref,
  Tooltip.ref,
  Badge.ref,
  Icon.ref,
  Avatar.ref,
  Skeleton.ref,
  List.ref,
  Image.ref,
  MicButton.ref,
  Stat.ref,
  Sparkline.ref,
  StreakCalendar.ref,
  Callout.ref,
  KeyValue.ref,
  EmptyState.ref,
  SegmentedControl.ref,
  Rating.ref,
  Stepper.ref,
  ChipSelect.ref,
  Stopwatch.ref,
  IntervalTimer.ref,
  WikiLink.ref,
  CopyButton.ref,
 ]);

 /**
  * `@Beep([kind])` — a library action step that plays a short synthesized
  * tone. Fires wherever an action plan runs: Button clicks and Countdown
  * `onComplete`. Rendered with the Web Audio API (no external assets);
  * the browser's autoplay policy gates it, so it only sounds on runs the
  * user started (e.g. a Button that @Set($running, true)).
  */
 const Beep = defineAction({
  name: 'Beep',
  description: 'Play a short synthesized tone for audio feedback, e.g. when a Countdown completes. No external assets.',
  params: z.object({
   kind: z.enum(['beep', 'double', 'low']).optional(),
  }),
 });

 const CopyAction = defineAction({
  name: 'Copy',
  description: 'Copy text to the system clipboard (e.g. @Copy("groceries: milk, eggs")).',
  params: z.object({
   text: z.string(),
  }),
 });

 const SpeakAction = defineAction({
  name: 'Speak',
  description: 'Speak a short cue aloud via the browser Web Speech Synthesis API for eyes-free routines (e.g. @Speak("Switch to right leg", 1.0)). Degrades silently when unsupported.',
  params: z.object({
   text: z.string(),
   rate: z.number().optional(),
  }),
 });

 const NotifyAction = defineAction({
  name: 'Notify',
  description: 'Show a transient self-dismissing toast notification without manual $visible state: @Notify("Session saved!", "success"?).',
  params: z.object({
   message: z.string(),
   kind: z.enum(['info', 'success', 'warning', 'error']).optional(),
  }),
 });

 const CallAction = defineAction({
  name: 'Call',
  description:
   'Invoke an allowlisted wiki tool directly from an action without an assistant round-trip '
   + '(e.g. @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, merge: { status: "out" } })). '
   + 'Self-page mutations pin page to the host page; $value resolves to the emitting control value; remaining Action([...]) steps halt on failure.',
  params: z.object({
   tool: z.string(),
   args: z.record(z.string(), z.unknown()).optional(),
  }),
 });

 const NavigateAction = defineAction({
  name: 'Navigate',
  description:
   'Navigate in-app to another wiki page (`/<page>/view` or `/<page>/bare` when bare is true) without opening a new tab: '
   + '@Navigate("grocery_list") or @Navigate("pomodoro", true). Unsafe page identifiers surface an action error.',
  params: z.object({
   page: z.string(),
   bare: z.boolean().optional(),
  }),
 });

 const Pluck = defineFunction({
  name: 'Pluck',
  description: 'Extracts a named field from each object in an array (e.g. @Pluck(fm.frontmatter.pantry.items, "name")). Supports dot-separated field paths and omits missing/null values.',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   field: z.string(),
  }),
  returns: z.array(z.unknown()),
  fn: ({ array, field }) => pluckArray(array, field),
 });

 const SearchFn = defineFunction({
  name: 'Search',
  description: 'Case-insensitive substring search across an array of objects or strings: @Search(items, $query) or @Search(items, $query, ["name", "category"]). Empty query returns all items.',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   query: z.unknown().optional(),
   fields: z.union([z.string(), z.array(z.string())]).optional(),
  }),
  returns: z.array(z.unknown()),
  fn: ({ array, query, fields }) => searchArray(array, query, fields),
 });

 const UniqueFn = defineFunction({
  name: 'Unique',
  description: 'Deduplicates an array (or values plucked from an optional field path) preserving first-seen order: @Unique(items, "category") or @Unique(["a", "b", "a"]).',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   field: z.string().optional(),
  }),
  returns: z.array(z.unknown()),
  fn: ({ array, field }) => uniqueArray(array, field),
 });

 const GroupByFn = defineFunction({
  name: 'GroupBy',
  description: 'Groups an array of objects by a dot-separated field into [{ key, items, count }] buckets preserving first-seen order: @GroupBy(items, "category").',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   field: z.string(),
  }),
  returns: z.array(z.unknown()),
  fn: ({ array, field }) => groupByArray(array, field),
 });

 const FindFn = defineFunction({
  name: 'Find',
  description: 'Returns the first object in an array whose field strictly equals value, or null: @Find(items, "name", $selected).',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   field: z.string(),
   value: z.unknown(),
  }),
  returns: z.unknown(),
  fn: ({ array, field, value }) => findInArray(array, field, value),
 });

 const SliceFn = defineFunction({
  name: 'Slice',
  description: 'Returns a sub-slice of an array: @Slice(items, 0, 5) or @Slice(items, 5).',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   start: z.number(),
   end: z.number().optional(),
  }),
  returns: z.array(z.unknown()),
  fn: ({ array, start, end }) => sliceArray(array, start, end),
 });

 const JoinFn = defineFunction({
  name: 'Join',
  description: 'Joins an array into a string with an optional separator (default ", "): @Join(@Pluck(lowItems, "name"), ", ").',
  params: z.object({
   array: z.array(z.unknown()).optional(),
   separator: z.string().optional(),
  }),
  returns: z.string(),
  fn: ({ array, separator }) => joinArray(array, separator),
 });

 const ConcatFn = defineFunction({
  name: 'Concat',
  description: 'Concatenates two arrays (e.g. @Concat(["All"], @Unique(items, "category"))) or two strings.',
  params: z.object({
   a: z.unknown(),
   b: z.unknown(),
  }),
  returns: z.unknown(),
  fn: ({ a, b }) => concatValues(a, b),
 });

 const IncludesFn = defineFunction({
  name: 'Includes',
  description: 'Returns true if an array contains value (or a string contains substring): @Includes($selectedTags, item.category).',
  params: z.object({
   haystack: z.unknown(),
   needle: z.unknown(),
  }),
  returns: z.boolean(),
  fn: ({ haystack, needle }) => includesValue(haystack, needle),
 });

 const TodayFn = defineFunction({
  name: 'Today',
  description: 'Returns the local calendar date as YYYY-MM-DD (matches DatePicker values and frontmatter dates): @Today().',
  params: z.object({}),
  returns: z.string(),
  fn: () => todayIso(),
 });

 const NowFn = defineFunction({
  name: 'Now',
  description: 'Returns the current UTC ISO-8601 timestamp: @Now().',
  params: z.object({}),
  returns: z.string(),
  fn: () => nowIso(),
 });

 const LowerFn = defineFunction({
  name: 'Lower',
  description: 'Converts a string to lowercase: @Lower(text).',
  params: z.object({
   text: z.unknown(),
  }),
  returns: z.string(),
  fn: ({ text }) => lowerString(text),
 });

 const UpperFn = defineFunction({
  name: 'Upper',
  description: 'Converts a string to uppercase: @Upper(text).',
  params: z.object({
   text: z.unknown(),
  }),
  returns: z.string(),
  fn: ({ text }) => upperString(text),
 });

 const TrimFn = defineFunction({
  name: 'Trim',
  description: 'Trims leading and trailing whitespace from a string: @Trim($input).',
  params: z.object({
   text: z.unknown(),
  }),
  returns: z.string(),
  fn: ({ text }) => trimString(text),
 });

 return createLibrary({
  components: [
   Text,
   Button,
   Stack,
   Flex,
   Card,
   Grid,
   Span,
   Divider,
   SectionHeader,
   ActionBar,
   Table,
   Chart,
   Input,
   Select,
   Combobox,
   Switch,
   Checkbox,
   Radio,
   Slider,
   NumberInput,
   Textarea,
   DatePicker,
   Drawer,
   Dialog,
   Toast,
   Checklist,
   MapComponent,
   Survey,
   Countdown,
   Progress,
   Steps,
   Tabs,
   Accordion,
   Tooltip,
   Badge,
   Icon,
   Avatar,
   Skeleton,
   List,
   Image,
   MicButton,
   Stat,
   Sparkline,
   StreakCalendar,
   Callout,
   KeyValue,
   EmptyState,
   SegmentedControl,
   Rating,
   Stepper,
   ChipSelect,
   Stopwatch,
   IntervalTimer,
   WikiLink,
   CopyButton,
  ],
  functions: [
   Pluck,
   SearchFn,
   UniqueFn,
   GroupByFn,
   FindFn,
   SliceFn,
   JoinFn,
   ConcatFn,
   IncludesFn,
   TodayFn,
   NowFn,
   LowerFn,
   UpperFn,
   TrimFn,
  ],
  actions: [Beep, CopyAction, SpeakAction, NotifyAction, CallAction, NavigateAction],
  root: WIKI_ROOT_COMPONENT,
  id: WIKI_LIBRARY_VERSION,
 });
}

/**
 * The wiki component library.
 */
export const wikiLibrary: Library = buildLibrary();

/**
 * Named accessor so consumers depend on the module that owns the value.
 */
export function createLibraryDefinition(): Library {
 return wikiLibrary;
}

/**
 * Tools the page app runtime exposes to programs via Query()/Mutation()/@Call().
 * Qualified ids as in the wiki MCP catalog; derived directly from the pinned
 * allowlist in `openui-lang/toolProvider.ts` so they can never drift.
 */
export const WIKI_TOOLS: ToolDescriptor[] = [...WIKI_TOOL_ALLOWLIST];

/**
 * JSON-schema shape of a library action's params, wide enough for the
 * signature builder (lang-core's action params are JSON schemas whose
 * property order is the positional order in programs).
 */
interface LibraryActionDef {
 description?: string;
 params?: Record<string, unknown>;
}

/**
 * Build the `Name(param?, ...)` prompt signature for a library action
 * from its JSON-schema params (property order is positional order).
 * lang-core's `lib.toSpec()` would do the same via the schema registry;
 * the spec handed to generateSystemPrompt here is hand-built, so actions
 * need their signatures inlined the same way components get `${name}`.
 */
function buildSignatureFromAction(name: string, def: LibraryActionDef): string {
 const rawProps = def.params?.['properties'];
 const props: Record<string, unknown> = rawProps != null && typeof rawProps === 'object' && !Array.isArray(rawProps)
  ? Object.fromEntries(Object.entries(rawProps))
  : {};
 const rawRequired = def.params?.['required'];
 const required: string[] = Array.isArray(rawRequired)
  ? rawRequired.filter((item): item is string => typeof item === 'string')
  : [];
 const args = Object.entries(props).map(([param, schema]) => {
  const optional = required.includes(param) ? '' : '?';
  const schemaType = schema != null && typeof schema === 'object' && 'type' in schema
   ? schema.type
   : undefined;
  let kind = 'string';
  if (schemaType === 'number') {
   kind = 'number';
  } else if (schemaType === 'object') {
   kind = 'object';
  } else if (schemaType === 'boolean') {
   kind = 'boolean';
  }
  return `${param}${optional}: ${kind}`;
 });
 return args.length > 0 ? `${name}(${args.join(', ')})` : `${name}()`;
}

let cachedPrompt: string | undefined;

export function generateWikiSystemPrompt(): string {
 const wikiFunctions = wikiLibrary.toSpec().functions;
 const wikiSchema = wikiLibrary.toJSONSchema();
 cachedPrompt ??= generateSystemPrompt({
  library: {
   id: wikiLibrary.id ?? WIKI_LIBRARY_VERSION,
   root: wikiLibrary.root ?? WIKI_ROOT_COMPONENT,
   components: Object.fromEntries(
    Object.entries(wikiLibrary.components).map(([name, component]) => [
     name,
     { signature: `${name}`, description: component.description },
    ]),
   ),
   actions: Object.fromEntries(
    Object.entries(wikiSchema.actions ?? {}).map(([name, def]) => [
     name,
     {
      signature: buildSignatureFromAction(name, def),
      ...(def.description !== undefined ? { description: def.description } : {}),
     },
    ]),
   ),
   ...(wikiFunctions ? { functions: wikiFunctions } : {}),
   schema: wikiSchema,
  },
  promptOptions: {
   tools: WIKI_TOOLS,
   toolCalls: true,
   bindings: true,
  },
 });
 return cachedPrompt;
}