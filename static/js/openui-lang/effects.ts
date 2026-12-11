/**
 * Shared leaf helpers and browser side-effect utilities for `wiki-core@7`
 * page app components: event contract, duration formatting, clipboard copy,
 * and Web Speech Synthesis. All side effects degrade gracefully when a
 * browser API is unavailable — never throwing in unsupported environments.
 */
import type { PlanLike } from './narrow.js';

/** CustomEvent name dispatched by interactive page app components. */
export const PAGE_APP_ACTION_EVENT = 'wiki-page-app-action';

/** Detail carried by `PAGE_APP_ACTION_EVENT` events. */
export interface PageAppActionEventDetail {
 /** Evaluated action plan from lang-core; host executes each step. */
 plan: PlanLike | undefined;
 /** Optional form control value (Input/Select/Stepper/etc.) bound as `$value`. */
 value?: unknown;
 /**
  * When true, mutate the live in-memory store immediately (so reactive UI
  * bindings like `disabled` update on every keystroke) while debouncing the
  * server-side `MergePageAppState` flush.
  */
 debounceFlush?: boolean;
}

/**
 * Format a non-negative second count as `m:ss` (or `h:mm:ss` past an hour).
 * Clamped at zero so display never shows negative values.
 */
export function formatDurationSeconds(seconds: number): string {
 const clamped = Math.max(0, Math.floor(Number.isFinite(seconds) ? seconds : 0));
 const hours = Math.floor(clamped / 3600);
 const minutes = Math.floor((clamped % 3600) / 60);
 const secs = clamped % 60;
 const pad = (n: number) => String(n).padStart(2, '0');
 return hours > 0 ? `${hours}:${pad(minutes)}:${pad(secs)}` : `${minutes}:${pad(secs)}`;
}

/**
 * Copy `text` to the system clipboard via the async Clipboard API.
 * Returns `true` when copied, `false` when empty, unsupported, or denied.
 */
export async function copyToClipboard(text: string): Promise<boolean> {
 if (text === '') return false;
 const clipboard = globalThis.navigator?.clipboard;
 if (clipboard == null || typeof clipboard.writeText !== 'function') {
  return false;
 }
 try {
  await clipboard.writeText(text);
  return true;
 } catch {
  return false;
 }
}

/**
 * Speak `text` aloud using the browser's Web Speech Synthesis API.
 * Returns `true` when queued, `false` when unsupported or empty.
 */
export function speakText(text: string, rate?: number): boolean {
 const trimmed = text.trim();
 if (trimmed === '') return false;
 const synth = globalThis.speechSynthesis;
 const UtteranceCtor = globalThis.SpeechSynthesisUtterance;
 if (synth == null || typeof synth.speak !== 'function' || typeof UtteranceCtor !== 'function') {
  return false;
 }
 try {
  const utterance = new UtteranceCtor(trimmed);
  if (typeof rate === 'number' && Number.isFinite(rate)) {
   utterance.rate = Math.min(2, Math.max(0.5, rate));
  }
  if (typeof synth.cancel === 'function') {
   synth.cancel();
  }
  synth.speak(utterance);
  return true;
 } catch {
  return false;
 }
}
