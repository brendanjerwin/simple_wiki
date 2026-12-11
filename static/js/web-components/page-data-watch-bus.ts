/**
 * Shared, reference-counted per-page data-change watch bus for WikiPageAppHost
 * instances (top-level, bare mode, and inline embedded widgets).
 *
 * Prevents connection fan-out on pages with many inline widgets (e.g. 100+
 * per-item openui bars): at most ONE WatchPageApp stream is ever open per
 * watched page across the entire browser tab, and top-level hosts already
 * watching their own page share that stream with sibling inline widgets at
 * zero extra RPC cost.
 */
import { ConnectError, Code } from '@connectrpc/connect';
import {
 WatchPageAppResponse_Kind,
 type WatchPageAppResponse,
} from '../gen/api/v1/page_app_pb.js';

export type PageDataChangeListener = (dataVersionHash: string) => void;

export type PageWatchStreamFactory = (
 page: string,
 signal: AbortSignal,
) => AsyncIterable<WatchPageAppResponse>;

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function trimChar(input: string, ch: string): string {
 let start = 0;
 let end = input.length;
 while (start < end && input[start] === ch) start += 1;
 while (end > start && input[end - 1] === ch) end -= 1;
 return input.slice(start, end);
}

function isUpperAscii(ch: string): boolean {
 return ch >= 'A' && ch <= 'Z';
}

function isLowerOrDigitAscii(ch: string): boolean {
 return (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9');
}

function camelToSnake(input: string): string {
 let out = '';
 for (let i = 0; i < input.length; i += 1) {
  const ch = input[i] ?? '';
  const prev = i > 0 ? (input[i - 1] ?? '') : '';
  const next = i + 1 < input.length ? (input[i + 1] ?? '') : '';
  const boundaryAfterLower = isUpperAscii(ch) && isLowerOrDigitAscii(prev);
  const boundaryBeforeLower = isUpperAscii(ch) && isUpperAscii(prev) && next >= 'a' && next <= 'z';
  if (boundaryAfterLower || boundaryBeforeLower) {
   out += '_';
  }
  out += ch === '-' ? '_' : ch.toLowerCase();
 }
 return out;
}

/**
 * Normalize page identifiers consistently with Go's `wikiidentifiers.MungeIdentifier`
 * (trim leading/trailing slashes and whitespace, preserve UUIDs, snake_case
 * CamelCase/hyphens/separators, collapse consecutive underscores, and preserve a
 * single explicit leading underscore).
 */
export function canonicalizeWatchPageKey(page: string): string {
 const trimmed = trimChar(page.trim(), '/');
 if (trimmed === '') return '';

 const hasSingleLeadingUnderscore = trimmed.length >= 2
  && trimmed.startsWith('_')
  && trimmed[1] !== '_';

 const cleaned = trimmed.replace(/[^A-Za-z0-9_-]+/g, '_');
 if (UUID_PATTERN.test(cleaned)) {
  return cleaned.toLowerCase();
 }

 const snaked = camelToSnake(cleaned);
 const collapsed = trimChar(snaked.replace(/_+/g, '_'), '_');
 if (collapsed === '') return '';
 return hasSingleLeadingUnderscore ? `_${collapsed}` : collapsed;
}

interface PageWatchChannel {
 rawPage: string;
 listeners: Set<PageDataChangeListener>;
 hostStreamIds: Set<symbol>;
 streamFactory: PageWatchStreamFactory | null;
 stopBusStream: (() => void) | null;
 retryTimerId: ReturnType<typeof globalThis.setTimeout> | null;
 retryAttempt: number;
 terminalError: boolean;
 lastDataVersionHash: string | undefined;
}

export const WATCH_RETRY_MAX_ATTEMPTS = 6;
export const WATCH_RETRY_BASE_MS = 1000;
export const WATCH_RETRY_MAX_MS = 30_000;

/** Terminal ConnectError codes that must NOT be retried. */
export function isTerminalWatchError(err: unknown): boolean {
 if (err instanceof ConnectError) {
  return err.code === Code.NotFound
   || err.code === Code.InvalidArgument
   || err.code === Code.PermissionDenied
   || err.code === Code.Unauthenticated
   || err.code === Code.FailedPrecondition;
 }
 return false;
}

/** Full-jitter exponential backoff delay in milliseconds. */
export function watchBackoffDelayMs(attempt: number): number {
 const expMs = WATCH_RETRY_BASE_MS * 2 ** attempt;
 const boundedMs = Math.min(expMs, WATCH_RETRY_MAX_MS);
 return Math.floor(Math.random() * boundedMs);
}

/**
 * Coordinates WatchPageApp DATA_CHANGED delivery across all page app hosts in
 * the same document/tab.
 */
export class PageDataWatchBus {
 private readonly channels = new Map<string, PageWatchChannel>();

 /**
  * Declare that a top-level host is actively maintaining its own WatchPageApp
  * stream for `page` (and forwarding DATA_CHANGED events via `publish`). Any
  * redundant bus-owned stream for `page` is closed immediately; if the host
  * later unregisters while listeners remain, the bus seamlessly opens a shared
  * fallback stream.
  */
 registerHostStream(page: string, hostId: symbol): () => void {
  const key = canonicalizeWatchPageKey(page);
  if (key === '') return () => {};

  const channel = this.getOrCreateChannel(key, page);
  channel.hostStreamIds.add(hostId);
  channel.terminalError = false;
  this.stopChannelBusStream(channel);

  let released = false;
  return () => {
   if (released) return;
   released = true;
   channel.hostStreamIds.delete(hostId);
   this.reconcileChannel(key, channel);
  };
 }

 /**
  * Subscribe a listener to page-data change events for `page`. Opens at most
  * one shared WatchPageApp stream for `page` when no top-level host stream is
  * already active.
  */
 subscribe(
  page: string,
  listener: PageDataChangeListener,
  streamFactory: PageWatchStreamFactory,
 ): () => void {
  const key = canonicalizeWatchPageKey(page);
  if (key === '') return () => {};

  const channel = this.getOrCreateChannel(key, page);
  channel.listeners.add(listener);
  channel.streamFactory = streamFactory;
  if (!channel.terminalError && channel.retryAttempt >= WATCH_RETRY_MAX_ATTEMPTS) {
   channel.retryAttempt = 0;
  }
  this.reconcileChannel(key, channel);

  let unsubscribed = false;
  return () => {
   if (unsubscribed) return;
   unsubscribed = true;
   channel.listeners.delete(listener);
   this.reconcileChannel(key, channel);
  };
 }

 /**
  * Broadcast a page-data change notification to every listener watching `page`.
  * Called both when a WatchPageApp stream emits data changes and immediately
  * after a local frontmatter write succeeds.
  */
 publish(page: string, dataVersionHash = ''): void {
  const key = canonicalizeWatchPageKey(page);
  const channel = this.channels.get(key);
  if (!channel) return;
  if (dataVersionHash !== '') {
   channel.lastDataVersionHash = dataVersionHash;
  }
  for (const listener of new Set(channel.listeners)) {
   listener(dataVersionHash);
  }
 }

 /** Wake any degraded/backed-off bus streams when connectivity or visibility returns. */
 wakeAll(): void {
  for (const [key, channel] of this.channels.entries()) {
   if (
    !channel.terminalError
    && channel.listeners.size > 0
    && channel.hostStreamIds.size === 0
    && channel.stopBusStream === null
   ) {
    this.clearChannelRetry(channel);
    channel.retryAttempt = 0;
    this.reconcileChannel(key, channel);
   }
  }
 }

 /** Clear all channels and abort active streams (intended for test cleanup). */
 reset(): void {
  for (const channel of this.channels.values()) {
   this.stopChannelBusStream(channel);
   channel.listeners.clear();
   channel.hostStreamIds.clear();
  }
  this.channels.clear();
 }

 private getOrCreateChannel(key: string, rawPage: string): PageWatchChannel {
  let channel = this.channels.get(key);
  if (!channel) {
   channel = {
    rawPage,
    listeners: new Set(),
    hostStreamIds: new Set(),
    streamFactory: null,
    stopBusStream: null,
    retryTimerId: null,
    retryAttempt: 0,
    terminalError: false,
    lastDataVersionHash: undefined,
   };
   this.channels.set(key, channel);
  }
  return channel;
 }

 private reconcileChannel(key: string, channel: PageWatchChannel): void {
  if (channel.listeners.size === 0 && channel.hostStreamIds.size === 0) {
   this.stopChannelBusStream(channel);
   this.channels.delete(key);
   return;
  }
  if (channel.listeners.size === 0 || channel.hostStreamIds.size > 0) {
   this.stopChannelBusStream(channel);
   return;
  }
  if (
   !channel.terminalError
   && channel.stopBusStream === null
   && channel.retryTimerId === null
   && channel.streamFactory !== null
  ) {
   this.startChannelBusStream(key, channel);
  }
 }

 private clearChannelRetry(channel: PageWatchChannel): void {
  if (channel.retryTimerId !== null) {
   globalThis.clearTimeout(channel.retryTimerId);
   channel.retryTimerId = null;
  }
 }

 private stopChannelBusStream(channel: PageWatchChannel): void {
  this.clearChannelRetry(channel);
  channel.stopBusStream?.();
  channel.stopBusStream = null;
  channel.retryAttempt = 0;
 }

 private handleBusEvent(channel: PageWatchChannel, evt: WatchPageAppResponse): void {
  channel.retryAttempt = 0;
  const hash = evt.dataVersionHash;
  if (evt.kind === WatchPageAppResponse_Kind.DATA_CHANGED) {
   this.publish(channel.rawPage, hash);
   return;
  }
  if (evt.kind === WatchPageAppResponse_Kind.INITIAL) {
   if (channel.lastDataVersionHash !== undefined && hash !== '' && hash !== channel.lastDataVersionHash) {
    this.publish(channel.rawPage, hash);
    return;
   }
   if (hash !== '') {
    channel.lastDataVersionHash = hash;
   }
   return;
  }
  if (
   (evt.kind === WatchPageAppResponse_Kind.UPDATED || evt.kind === WatchPageAppResponse_Kind.CLEARED)
   && hash !== ''
   && hash !== channel.lastDataVersionHash
  ) {
   this.publish(channel.rawPage, hash);
  }
 }

 private async consumeBusStream(
  channel: PageWatchChannel,
  factory: PageWatchStreamFactory,
  signal: AbortSignal,
 ): Promise<unknown> {
  try {
   for await (const evt of factory(channel.rawPage, signal)) {
    if (signal.aborted) return null;
    this.handleBusEvent(channel, evt);
   }
   return null;
  } catch (err) {
   return err;
  }
 }

 private scheduleChannelRetry(key: string, channel: PageWatchChannel, streamErr: unknown): void {
  if (streamErr !== null && isTerminalWatchError(streamErr)) {
   channel.terminalError = true;
   return;
  }
  if (channel.listeners.size === 0 || channel.hostStreamIds.size > 0) {
   return;
  }
  if (channel.retryAttempt >= WATCH_RETRY_MAX_ATTEMPTS) {
   return;
  }
  const delayMs = watchBackoffDelayMs(channel.retryAttempt);
  channel.retryAttempt += 1;
  channel.retryTimerId = globalThis.setTimeout(() => {
   channel.retryTimerId = null;
   if (this.channels.get(key) === channel) {
    this.reconcileChannel(key, channel);
   }
  }, delayMs);
 }

 private startChannelBusStream(key: string, channel: PageWatchChannel): void {
  const factory = channel.streamFactory;
  if (!factory) return;

  const abort = new AbortController();
  const signal = abort.signal;
  channel.stopBusStream = () => abort.abort();

  void (async () => {
   const streamErr = await this.consumeBusStream(channel, factory, signal);
   if (signal.aborted) return;
   channel.stopBusStream = null;
   this.scheduleChannelRetry(key, channel, streamErr);
  })();
 }
}

/** Default document-wide shared bus used by WikiPageAppHost instances. */
export const sharedPageDataWatchBus = new PageDataWatchBus();
