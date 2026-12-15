import { expect } from '@open-wc/testing';
import {
  AGUIChatClient,
  AGUIHttpError,
  computeJitteredDelayMs,
  isTransientAGUIError,
  parseAGUIEventLine,
  type AGUIEvent,
} from './agui-chat-client.js';

function createSSEResponse(chunks: string[]): Response {
  const encoder = new TextEncoder();
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(encoder.encode(chunk));
      }
      controller.close();
    },
  });
  return new Response(stream, {
    status: 200,
    headers: { 'Content-Type': 'text/event-stream' },
  });
}

describe('AGUIChatClient', () => {
  describe('parseAGUIEventLine', () => {
    it('parses standard data: lines and bare data: lines', () => {
      const evt1 = parseAGUIEventLine('data: {"type":"RUN_STARTED","threadId":"home","runId":"r1"}');
      expect(evt1).to.deep.equal({ type: 'RUN_STARTED', threadId: 'home', runId: 'r1' });

      const evt2 = parseAGUIEventLine('data:{"type":"TEXT_MESSAGE_CONTENT","messageId":"m1","delta":"hi"}');
      expect(evt2).to.deep.equal({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: 'hi' });
    });

    it('ignores comments, event headers, blank lines, and malformed JSON', () => {
      expect(parseAGUIEventLine('')).to.be.null;
      expect(parseAGUIEventLine(': keepalive')).to.be.null;
      expect(parseAGUIEventLine('event: RUN_STARTED')).to.be.null;
      expect(parseAGUIEventLine('data: [DONE]')).to.be.null;
      expect(parseAGUIEventLine('data: {bad-json')).to.be.null;
      expect(parseAGUIEventLine('data: {"noType":true}')).to.be.null;
    });
  });

  describe('computeJitteredDelayMs & isTransientAGUIError', () => {
    it('computes equal jitter in [0.5x, 1.0x]', () => {
      expect(computeJitteredDelayMs(1000, 0)).to.equal(500);
      expect(computeJitteredDelayMs(1000, 0.5)).to.equal(750);
      expect(computeJitteredDelayMs(1000, 1)).to.equal(1000);
    });

    it('classifies transient vs permanent HTTP errors accurately', () => {
      expect(isTransientAGUIError(new AGUIHttpError(503, 'unavailable'))).to.be.true;
      expect(isTransientAGUIError(new AGUIHttpError(502, 'bad gateway'))).to.be.true;
      expect(isTransientAGUIError(new AGUIHttpError(429, 'rate limited'))).to.be.true;
      expect(isTransientAGUIError(new AGUIHttpError(400, 'bad request'))).to.be.false;
      expect(isTransientAGUIError(new AGUIHttpError(404, 'not found'))).to.be.false;
    });
  });

  describe('HTTP requests with retry and backoff', () => {
    it('posts RunAgentInput to /api/agui/run with Accept: application/json and retries transient 503', async () => {
      const calls: { url: string; init: RequestInit | undefined }[] = [];
      const sleeps: number[] = [];
      const client = new AGUIChatClient(
        async (input, init) => {
          calls.push({ url: String(input), init });
          if (calls.length === 1) {
            return new Response('warming up', { status: 503 });
          }
          return new Response(
            JSON.stringify({ threadId: 'home', runId: 'r1', messageId: 'u1', assistantMessageId: 'a1' }),
            { status: 202, headers: { 'Content-Type': 'application/json' } },
          );
        },
        () => 0.5,
        async (delayMs) => { sleeps.push(delayMs); },
      );

      const res = await client.sendMessage('home', 'hello world');
      expect(calls).to.have.lengthOf(2);
      expect(calls[0]!.url).to.equal('/api/agui/run');
      expect(sleeps).to.deep.equal([188]); // 250 * 0.75 rounded
      expect(res.runId).to.equal('r1');
      expect(res.assistantMessageId).to.equal('a1');
    });

    it('does not retry permanent 400 errors', async () => {
      let count = 0;
      const client = new AGUIChatClient(
        async () => {
          count += 1;
          return new Response('bad threadId', { status: 400 });
        },
        () => 0.5,
        async () => {},
      );

      let caught: unknown;
      try {
        await client.sendMessage('', 'hi');
      } catch (err) {
        caught = err;
      }
      expect(count).to.equal(1);
      expect(caught).to.be.instanceOf(AGUIHttpError);
      expect((caught as AGUIHttpError).statusCode).to.equal(400);
    });

    it('sends resumeInterrupt, cancelThread, clearThread, and getThreadStatus to canonical AG-UI URLs', async () => {
      const seen: { method: string; url: string; body: string }[] = [];
      const client = new AGUIChatClient(
        async (input, init) => {
          seen.push({
            method: init?.method ?? 'GET',
            url: String(input),
            body: typeof init?.body === 'string' ? init.body : '',
          });
          return new Response(JSON.stringify({ ok: true, connected: true, running: false, messageCount: 0, pendingInterruptCount: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        },
        () => 0.5,
        async () => {},
      );

      await client.resumeInterrupt('my page', 'perm-1', 'allow-once');
      await client.cancelThread('my page');
      await client.clearThread('my page');
      await client.getThreadStatus('my page');

      expect(seen[0]).to.deep.equal({
        method: 'POST',
        url: '/api/agui/run',
        body: JSON.stringify({ threadId: 'my page', resume: [{ interruptId: 'perm-1', response: 'allow-once' }] }),
      });
      expect(seen[1]!.method).to.equal('POST');
      expect(seen[1]!.url).to.equal('/api/agui/threads/my%20page/cancel');
      expect(seen[2]!.method).to.equal('DELETE');
      expect(seen[2]!.url).to.equal('/api/agui/threads/my%20page');
      expect(seen[3]!.method).to.equal('GET');
      expect(seen[3]!.url).to.equal('/api/agui/threads/my%20page/status');
    });
  });

  describe('subscribeThreadEvents', () => {
    it('parses chunked SSE frames spanning multiple chunks and ignores keepalives', async () => {
      const client = new AGUIChatClient(async () =>
        createSSEResponse([
          ': keepalive\n\n',
          'data: {"type":"MESSAGES_SNAPSHOT","messages":[]}\n\n',
          'data: {"type":"TEXT_MESSAGE_CONT',
          'ENT","messageId":"m1","delta":"hello"}\n\n',
          'data: {"type":"RUN_FINISHED","threadId":"home","runId":"r1","status":"success"}\n\n',
        ]),
      );

      const events: AGUIEvent[] = [];
      const ac = new AbortController();
      for await (const evt of client.subscribeThreadEvents('home', ac.signal)) {
        events.push(evt);
      }

      expect(events.map((e) => e.type)).to.deep.equal([
        'MESSAGES_SNAPSHOT',
        'TEXT_MESSAGE_CONTENT',
        'RUN_FINISHED',
      ]);
    });
  });
});
