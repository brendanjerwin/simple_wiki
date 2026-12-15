export type ChatMessageRole = 'user' | 'assistant' | 'system';

export const OPEN_CHAT_PANEL_EVENT = 'simple-wiki:open-chat-panel';

export interface OpenChatPanelEventDetail {
  page: string;
}

export interface AGUIThreadStatus {
  threadId: string;
  connected: boolean;
  running: boolean;
  agentId?: string;
  agentDisplayName?: string;
  messageCount: number;
  pendingInterruptCount: number;
  healthError?: string;
}

export interface AGUIStartRunResult {
  threadId: string;
  runId: string;
  messageId?: string;
  assistantMessageId?: string;
  alreadyResolved?: boolean;
}

export interface AGUIInterruptOption {
  optionId: string;
  label: string;
  description?: string;
}

export interface AGUIInterrupt {
  id: string;
  reason?: string;
  message?: string;
  options?: AGUIInterruptOption[];
}

export interface AGUISnapshotToolCallFunction {
  name: string;
  arguments?: string;
}

export interface AGUISnapshotToolCall {
  id: string;
  type?: string;
  function: AGUISnapshotToolCallFunction;
  status?: string;
  kind?: string;
  detail?: string;
  result?: string;
  errorMessage?: string;
  startedAtMs?: number;
  completedAtMs?: number;
}

export interface AGUISnapshotMessage {
  id: string;
  role: string;
  content: string;
  name?: string;
  reasoning?: string;
  toolCalls?: AGUISnapshotToolCall[];
  agentId?: string;
  agentDisplayName?: string;
  replyToId?: string;
  edited?: boolean;
  timestamp?: number;
  systemEvent?: boolean;
}

export interface AGUIRunStartedEvent {
  type: 'RUN_STARTED';
  threadId: string;
  runId: string;
  timestamp?: number;
}

export interface AGUIRunFinishedEvent {
  type: 'RUN_FINISHED';
  threadId: string;
  runId: string;
  status?: string;
  interrupts?: AGUIInterrupt[];
  timestamp?: number;
}

export interface AGUIRunErrorEvent {
  type: 'RUN_ERROR';
  message: string;
  code?: string;
  timestamp?: number;
}

export interface AGUIStepEvent {
  type: 'STEP_STARTED' | 'STEP_FINISHED';
  stepName: string;
  timestamp?: number;
}

export interface AGUITextMessageStartEvent {
  type: 'TEXT_MESSAGE_START';
  messageId: string;
  role: string;
  name?: string;
  agentId?: string;
  agentDisplayName?: string;
  replyToId?: string;
  timestamp?: number;
}

export interface AGUITextMessageContentEvent {
  type: 'TEXT_MESSAGE_CONTENT' | 'TEXT_MESSAGE_CHUNK';
  messageId: string;
  delta: string;
  timestamp?: number;
}

export interface AGUITextMessageEndEvent {
  type: 'TEXT_MESSAGE_END';
  messageId: string;
  timestamp?: number;
}

export interface AGUIReasoningStartEvent {
  type: 'REASONING_START' | 'REASONING_END';
  messageId: string;
  timestamp?: number;
}

export interface AGUIReasoningMessageStartEvent {
  type: 'REASONING_MESSAGE_START';
  messageId: string;
  role?: string;
  timestamp?: number;
}

export interface AGUIReasoningMessageContentEvent {
  type: 'REASONING_MESSAGE_CONTENT' | 'REASONING_MESSAGE_CHUNK';
  messageId: string;
  delta: string;
  timestamp?: number;
}

export interface AGUIReasoningMessageEndEvent {
  type: 'REASONING_MESSAGE_END';
  messageId: string;
  timestamp?: number;
}

export interface AGUIToolCallStartEvent {
  type: 'TOOL_CALL_START';
  toolCallId: string;
  toolCallName: string;
  parentMessageId?: string;
  timestamp?: number;
}

export interface AGUIToolCallArgsEvent {
  type: 'TOOL_CALL_ARGS';
  toolCallId: string;
  delta: string;
  timestamp?: number;
}

export interface AGUIToolCallEndEvent {
  type: 'TOOL_CALL_END';
  toolCallId: string;
  timestamp?: number;
}

export interface AGUIToolCallResultEvent {
  type: 'TOOL_CALL_RESULT';
  messageId?: string;
  toolCallId: string;
  content: string;
  role?: string;
  isError?: boolean;
  timestamp?: number;
}

export interface AGUIMessagesSnapshotEvent {
  type: 'MESSAGES_SNAPSHOT';
  messages: AGUISnapshotMessage[];
  timestamp?: number;
}

export interface AGUIActivitySnapshotEvent {
  type: 'ACTIVITY_SNAPSHOT';
  messageId: string;
  activityType: string;
  content: unknown;
  replace?: boolean;
  timestamp?: number;
}

export interface AGUIStateSnapshotEvent {
  type: 'STATE_SNAPSHOT';
  snapshot: unknown;
  timestamp?: number;
}

export interface AGUIStateDeltaEvent {
  type: 'STATE_DELTA';
  delta: unknown[];
  timestamp?: number;
}

export interface AGUICustomEvent {
  type: 'CUSTOM';
  name: string;
  value?: unknown;
  timestamp?: number;
}

export type AGUIEvent =
  | AGUIRunStartedEvent
  | AGUIRunFinishedEvent
  | AGUIRunErrorEvent
  | AGUIStepEvent
  | AGUITextMessageStartEvent
  | AGUITextMessageContentEvent
  | AGUITextMessageEndEvent
  | AGUIReasoningStartEvent
  | AGUIReasoningMessageStartEvent
  | AGUIReasoningMessageContentEvent
  | AGUIReasoningMessageEndEvent
  | AGUIToolCallStartEvent
  | AGUIToolCallArgsEvent
  | AGUIToolCallEndEvent
  | AGUIToolCallResultEvent
  | AGUIMessagesSnapshotEvent
  | AGUIActivitySnapshotEvent
  | AGUIStateSnapshotEvent
  | AGUIStateDeltaEvent
  | AGUICustomEvent;

export interface RetryBudgetMs {
  attemptTimeoutMs: number;
  overallDeadlineMs: number;
  baseBackoffMs: number;
  maxBackoffMs: number;
  maxAttempts: number;
}

const DEFAULT_MUTATION_RETRY: RetryBudgetMs = {
  attemptTimeoutMs: 10_000,
  overallDeadlineMs: 25_000,
  baseBackoffMs: 250,
  maxBackoffMs: 2_000,
  maxAttempts: 3,
};

const DEFAULT_CONTROL_RETRY: RetryBudgetMs = {
  attemptTimeoutMs: 5_000,
  overallDeadlineMs: 12_000,
  baseBackoffMs: 200,
  maxBackoffMs: 1_000,
  maxAttempts: 2,
};

const DEFAULT_STATUS_RETRY: RetryBudgetMs = {
  attemptTimeoutMs: 5_000,
  overallDeadlineMs: 10_000,
  baseBackoffMs: 150,
  maxBackoffMs: 600,
  maxAttempts: 2,
};

const SSE_CONNECT_TIMEOUT_MS = 15_000;

export class AGUIHttpError extends Error {
  readonly statusCode: number;
  readonly body: string;

  constructor(statusCode: number, body: string) {
    const trimmed = body.trim();
    super(trimmed ? `AG-UI request failed (${statusCode}): ${trimmed}` : `AG-UI request failed (${statusCode})`);
    this.name = 'AGUIHttpError';
    this.statusCode = statusCode;
    this.body = trimmed;
  }
}

export function isTransientAGUIError(err: unknown): boolean {
  if (err instanceof Error && err.name === 'AbortError') {
    return false;
  }
  if (err instanceof AGUIHttpError) {
    return err.statusCode === 429 || err.statusCode === 502 || err.statusCode === 503 || err.statusCode === 504;
  }
  return true;
}

export function computeJitteredDelayMs(baseDelayMs: number, sample: number): number {
  if (baseDelayMs <= 0) return 0;
  const clamped = Math.max(0, Math.min(1, sample));
  return Math.round(baseDelayMs * (0.5 + 0.5 * clamped));
}

function isObjectRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function isAGUIEvent(value: unknown): value is AGUIEvent {
  if (!isObjectRecord(value)) {
    return false;
  }
  return typeof value['type'] === 'string' && value['type'] !== '';
}

function readStringField(record: Record<string, unknown>, key: string): string {
  const val = record[key];
  return typeof val === 'string' ? val : '';
}

function readBooleanField(record: Record<string, unknown>, key: string): boolean {
  return Boolean(record[key]);
}

function readNumberField(record: Record<string, unknown>, key: string): number {
  const val = record[key];
  return typeof val === 'number' && Number.isFinite(val) ? val : 0;
}

function parseStartRunResult(raw: unknown): AGUIStartRunResult {
  const rec = isObjectRecord(raw) ? raw : {};
  const result: AGUIStartRunResult = {
    threadId: readStringField(rec, 'threadId'),
    runId: readStringField(rec, 'runId'),
  };
  const messageId = readStringField(rec, 'messageId');
  if (messageId) result.messageId = messageId;
  const assistantMessageId = readStringField(rec, 'assistantMessageId');
  if (assistantMessageId) result.assistantMessageId = assistantMessageId;
  if (typeof rec['alreadyResolved'] === 'boolean') {
    result.alreadyResolved = rec['alreadyResolved'];
  }
  return result;
}

function parseThreadStatus(raw: unknown): AGUIThreadStatus {
  const rec = isObjectRecord(raw) ? raw : {};
  const status: AGUIThreadStatus = {
    threadId: readStringField(rec, 'threadId'),
    connected: readBooleanField(rec, 'connected'),
    running: readBooleanField(rec, 'running'),
    messageCount: readNumberField(rec, 'messageCount'),
    pendingInterruptCount: readNumberField(rec, 'pendingInterruptCount'),
  };
  const agentId = readStringField(rec, 'agentId');
  if (agentId) status.agentId = agentId;
  const agentDisplayName = readStringField(rec, 'agentDisplayName');
  if (agentDisplayName) status.agentDisplayName = agentDisplayName;
  const healthError = readStringField(rec, 'healthError');
  if (healthError) status.healthError = healthError;
  return status;
}

function parseCancelResult(raw: unknown): { cancelled: boolean } {
  const rec = isObjectRecord(raw) ? raw : {};
  return { cancelled: readBooleanField(rec, 'cancelled') };
}

function parseClearResult(raw: unknown): { cleared: boolean } {
  const rec = isObjectRecord(raw) ? raw : {};
  return { cleared: readBooleanField(rec, 'cleared') };
}

export function parseAGUIEventLine(line: string): AGUIEvent | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.startsWith(':') || trimmed.startsWith('event:') || trimmed.startsWith('id:') || trimmed.startsWith('retry:')) {
    return null;
  }
  if (!trimmed.startsWith('data:')) {
    return null;
  }
  const payload = trimmed.slice('data:'.length).trim();
  if (!payload || payload === '[DONE]') {
    return null;
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(payload);
  } catch {
    return null;
  }
  if (!isAGUIEvent(parsed)) {
    return null;
  }
  return parsed;
}

function waitWithAbortMs(delayMs: number, signal?: AbortSignal): Promise<void> {
  if (delayMs <= 0) return Promise.resolve();
  if (signal?.aborted) {
    return Promise.reject(createAbortError());
  }
  return new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, delayMs);
    const onAbort = () => {
      clearTimeout(timer);
      reject(createAbortError());
    };
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

function createAbortError(): Error {
  const err = new Error('The operation was aborted');
  err.name = 'AbortError';
  return err;
}

function createTimeoutError(timeoutMs: number): Error {
  const err = new Error(`AG-UI request timed out after ${timeoutMs}ms`);
  err.name = 'TimeoutError';
  return err;
}

export type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export class AGUIChatClient {
  private readonly fetchFn: FetchLike;
  private readonly randomFn: () => number;
  private readonly sleepFn: (delayMs: number, signal?: AbortSignal) => Promise<void>;

  constructor(
    fetchFn?: FetchLike,
    randomFn?: () => number,
    sleepFn?: (delayMs: number, signal?: AbortSignal) => Promise<void>,
  ) {
    this.fetchFn = fetchFn ?? ((input, init) => globalThis.fetch(input, init));
    this.randomFn = randomFn ?? (() => Math.random());
    this.sleepFn = sleepFn ?? waitWithAbortMs;
  }

  async sendMessage(page: string, content: string, signal?: AbortSignal): Promise<AGUIStartRunResult> {
    const messageId = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `msg-${Date.now()}`;
    const raw = await this.fetchJSONWithRetry(
      '/api/agui/run',
      {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
        },
        body: JSON.stringify({
          threadId: page,
          messages: [{ id: messageId, role: 'user', content }],
        }),
      },
      DEFAULT_MUTATION_RETRY,
      signal,
    );
    return parseStartRunResult(raw);
  }

  async resumeInterrupt(
    page: string,
    interruptId: string,
    response: string | boolean,
    signal?: AbortSignal,
  ): Promise<AGUIStartRunResult> {
    const raw = await this.fetchJSONWithRetry(
      '/api/agui/run',
      {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
        },
        body: JSON.stringify({
          threadId: page,
          resume: [{ interruptId, response }],
        }),
      },
      DEFAULT_MUTATION_RETRY,
      signal,
    );
    return parseStartRunResult(raw);
  }

  async cancelThread(page: string, signal?: AbortSignal): Promise<{ cancelled: boolean }> {
    const raw = await this.fetchJSONWithRetry(
      `/api/agui/threads/${encodeURIComponent(page)}/cancel`,
      {
        method: 'POST',
        headers: { Accept: 'application/json' },
      },
      DEFAULT_CONTROL_RETRY,
      signal,
    );
    return parseCancelResult(raw);
  }

  async clearThread(page: string, signal?: AbortSignal): Promise<{ cleared: boolean }> {
    const raw = await this.fetchJSONWithRetry(
      `/api/agui/threads/${encodeURIComponent(page)}`,
      {
        method: 'DELETE',
        headers: { Accept: 'application/json' },
      },
      DEFAULT_CONTROL_RETRY,
      signal,
    );
    return parseClearResult(raw);
  }

  async getThreadStatus(page: string, signal?: AbortSignal): Promise<AGUIThreadStatus> {
    const raw = await this.fetchJSONWithRetry(
      `/api/agui/threads/${encodeURIComponent(page)}/status`,
      {
        method: 'GET',
        headers: { Accept: 'application/json' },
      },
      DEFAULT_STATUS_RETRY,
      signal,
    );
    return parseThreadStatus(raw);
  }

  async *subscribeThreadEvents(page: string, signal: AbortSignal): AsyncGenerator<AGUIEvent, void, void> {
    const url = `/api/agui/threads/${encodeURIComponent(page)}/events`;
    const response = await this.openSSEConnection(url, signal, SSE_CONNECT_TIMEOUT_MS);

    if (!response.body) {
      throw new Error('AG-UI event stream returned an empty response body');
    }

    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';

    try {
      while (!signal.aborted) {
        // eslint-disable-next-line no-await-in-loop -- sequential SSE stream consumption
        const { done, value } = await reader.read();
        if (done) {
          break;
        }
        buffer += decoder.decode(value, { stream: true });
        const lines = buffer.split(/\r?\n/);
        buffer = lines.pop() ?? '';

        for (const line of lines) {
          const evt = parseAGUIEventLine(line);
          if (evt !== null) {
            yield evt;
          }
        }
      }
      buffer += decoder.decode();
      if (buffer.trim() !== '') {
        const evt = parseAGUIEventLine(buffer);
        if (evt !== null) {
          yield evt;
        }
      }
    } finally {
      await reader.cancel().catch(() => {});
    }
  }

  nextReconnectDelayMs(currentDelayMs: number, maxDelayMs: number): number {
    return Math.min(currentDelayMs * 2, maxDelayMs);
  }

  jitteredReconnectDelayMs(delayMs: number): number {
    return computeJitteredDelayMs(delayMs, this.randomFn());
  }

  private async openSSEConnection(url: string, parentSignal: AbortSignal, connectTimeoutMs: number): Promise<Response> {
    const controller = new AbortController();
    let timedOut = false;

    const onParentAbort = () => controller.abort();
    if (parentSignal.aborted) {
      throw createAbortError();
    }
    parentSignal.addEventListener('abort', onParentAbort, { once: true });

    const connectTimer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, connectTimeoutMs);

    try {
      const response = await this.fetchFn(url, {
        method: 'GET',
        headers: { Accept: 'text/event-stream' },
        signal: controller.signal,
      });
      clearTimeout(connectTimer);
      if (!response.ok) {
        const body = await response.text().catch(() => '');
        throw new AGUIHttpError(response.status, body);
      }
      return response;
    } catch (err) {
      clearTimeout(connectTimer);
      parentSignal.removeEventListener('abort', onParentAbort);
      if (timedOut && !parentSignal.aborted) {
        throw createTimeoutError(connectTimeoutMs);
      }
      throw err;
    }
  }

  private async fetchJSONWithRetry(
    url: string,
    init: RequestInit,
    budget: RetryBudgetMs,
    parentSignal?: AbortSignal,
  ): Promise<unknown> {
    const deadlineMs = Date.now() + budget.overallDeadlineMs;
    let backoffMs = budget.baseBackoffMs;
    let lastErr: unknown = new Error('AG-UI request failed');

    for (let attempt = 0; attempt < budget.maxAttempts; attempt++) {
      if (parentSignal?.aborted) {
        throw createAbortError();
      }
      const remainingBudgetMs = deadlineMs - Date.now();
      if (remainingBudgetMs <= 0) {
        throw lastErr instanceof Error ? lastErr : createTimeoutError(budget.overallDeadlineMs);
      }
      const attemptTimeoutMs = Math.min(budget.attemptTimeoutMs, remainingBudgetMs);

      try {
        // eslint-disable-next-line no-await-in-loop -- intentional sequential retry attempts
        return await this.executeSingleJSONAttempt(url, init, attemptTimeoutMs, parentSignal);
      } catch (err) {
        lastErr = err;
        const canRetry = !parentSignal?.aborted
          && attempt < budget.maxAttempts - 1
          && isTransientAGUIError(err)
          && Date.now() < deadlineMs;
        if (!canRetry) {
          throw err;
        }
        const jitterMs = computeJitteredDelayMs(backoffMs, this.randomFn());
        const boundedSleepMs = Math.min(jitterMs, Math.max(0, deadlineMs - Date.now()));
        // eslint-disable-next-line no-await-in-loop -- intentional sequential retry backoff
        await this.sleepFn(boundedSleepMs, parentSignal);
        backoffMs = Math.min(backoffMs * 2, budget.maxBackoffMs);
      }
    }
    throw lastErr;
  }

  private async executeSingleJSONAttempt(
    url: string,
    init: RequestInit,
    attemptTimeoutMs: number,
    parentSignal?: AbortSignal,
  ): Promise<unknown> {
    const controller = new AbortController();
    let timedOut = false;

    const onParentAbort = () => controller.abort();
    parentSignal?.addEventListener('abort', onParentAbort, { once: true });

    const timer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, attemptTimeoutMs);

    try {
      const response = await this.fetchFn(url, { ...init, signal: controller.signal });
      if (!response.ok) {
        const body = await response.text().catch(() => '');
        throw new AGUIHttpError(response.status, body);
      }
      const decoded: unknown = await response.json();
      return decoded;
    } catch (err) {
      if (timedOut && !parentSignal?.aborted) {
        throw createTimeoutError(attemptTimeoutMs);
      }
      throw err;
    } finally {
      clearTimeout(timer);
      parentSignal?.removeEventListener('abort', onParentAbort);
    }
  }
}
