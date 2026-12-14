import { expect, fixture, html } from '@open-wc/testing';
import { stub, spy, useFakeTimers, type SinonStub, type SinonSpy, type SinonFakeTimers } from 'sinon';
import { ConnectError, Code } from '@connectrpc/connect';
import { PageChatPanel, extractClipboardFiles, dataUrlToFile } from './page-chat-panel.js';
import type { ChatMessageState } from './page-chat-panel.js';
import { Sender, ChatAgentChangedSchema, ChatMessageSchema } from '../gen/api/v1/chat_pb.js';
import { create } from '@bufbuild/protobuf';
import { resetForTesting } from './drawer-coordinator.js';

// Stub localStorage before tests
let localStorageStub: { getItem: SinonStub; setItem: SinonStub; removeItem: SinonStub };
let fetchStub: SinonStub;
let startStreamStub: SinonStub;
let pollChatStatusStub: SinonStub;

describe('PageChatPanel', () => {
  beforeEach(() => {
    localStorageStub = {
      getItem: stub(localStorage, 'getItem'),
      setItem: stub(localStorage, 'setItem'),
      removeItem: stub(localStorage, 'removeItem'),
    };
    // Stub fetch to prevent real network calls (e.g., from sendMessage)
    fetchStub = stub(window, 'fetch');
    fetchStub.resolves(new Response(new Uint8Array(0), { status: 200 }));
    // Stub startStream and pollChatStatus on the prototype to prevent background
    // gRPC streaming calls and reconnect loops that crash the browser during tests.
    // These are private methods accessed via prototype for testing purposes.
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    startStreamStub = stub(PageChatPanel.prototype as any, 'startStream').resolves();
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    pollChatStatusStub = stub(PageChatPanel.prototype as any, 'pollChatStatus').resolves();
  });

  afterEach(() => {
    localStorageStub.getItem.restore();
    localStorageStub.setItem.restore();
    localStorageStub.removeItem.restore();
    fetchStub.restore();
    startStreamStub.restore();
    pollChatStatusStub.restore();
    resetForTesting();
  });

  describe('when agent is not connected', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    it('should render the FAB with disabled class', () => {
      const fab = el.shadowRoot!.querySelector('.fab');
      expect(fab).to.exist;
      expect(fab!.classList.contains('disabled')).to.equal(true);
    });

    it('should not have aria-disabled on the FAB (FAB is always clickable to view status)', () => {
      const fab = el.shadowRoot!.querySelector('.fab');
      expect(fab!.hasAttribute('aria-disabled')).to.equal(false);
    });

    it('should show disconnected banner when panel is open', async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      const banner = el.shadowRoot!.querySelector('.status-banner.disconnected');
      expect(banner).to.exist;
      expect(banner!.textContent).to.contain('TestPersona is not connected');
    });

    it('should disable the composer input when panel is open', async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      const composerInput = el.shadowRoot!.querySelector('.composer-input');
      expect(composerInput!.getAttribute('contenteditable')).to.equal('false');
      expect(composerInput!.getAttribute('aria-disabled')).to.equal('true');
    });

    it('should disable the send button when panel is open', async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'draft';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
      const btn = el.shadowRoot!.querySelector('.send-button') as HTMLButtonElement;
      expect(btn.disabled).to.equal(true);
    });
  });

  describe('FAB rendering', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
    });

    it('should render the FAB button', () => {
      const fab = el.shadowRoot!.querySelector('.fab');
      expect(fab).to.exist;
    });

    it('should have correct aria-label', () => {
      const fab = el.shadowRoot!.querySelector('.fab');
      expect(fab!.getAttribute('aria-label')).to.equal('Chat with TestPersona');
    });

    it('should show robot icon when panel is closed', () => {
      const icon = el.shadowRoot!.querySelector('.fab i');
      expect(icon!.classList.contains('fa-robot')).to.equal(true);
    });
  });

  describe('when FAB is clicked', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
      const fab = el.shadowRoot!.querySelector('.fab') as HTMLElement;
      fab.click();
      await el.updateComplete;
    });

    it('should open the panel', () => {
      const panel = el.shadowRoot!.querySelector('.panel');
      expect(panel!.classList.contains('open')).to.equal(true);
    });

    it('should hide the FAB', () => {
      const fab = el.shadowRoot!.querySelector('.fab') as HTMLButtonElement | null;
      expect(fab).to.exist;
      expect(fab!.hidden).to.equal(true);
    });

    it('should save state to localStorage', () => {
      expect(localStorageStub.setItem.calledWith('chat-panel-open', 'true')).to.equal(true);
    });
  });

  describe('when FAB is clicked then close button is clicked', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
      const fab = el.shadowRoot!.querySelector('.fab') as HTMLElement;
      fab.click();
      await el.updateComplete;
      const closeBtn = el.shadowRoot!.querySelector('.close-button') as HTMLElement;
      closeBtn.click();
      await el.updateComplete;
    });

    it('should close the panel', () => {
      const panel = el.shadowRoot!.querySelector('.panel');
      expect(panel!.classList.contains('open')).to.equal(false);
    });

    it('should save closed state to localStorage', () => {
      expect(localStorageStub.setItem.calledWith('chat-panel-open', 'false')).to.equal(true);
    });
  });

  describe('when clear chat button is clicked', () => {
    let el: PageChatPanel;
    let clearChatStub: SinonStub;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      clearChatStub = stub().resolves();
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      const msgState: ChatMessageState = {
        id: 'clear-msg',
        sender: Sender.USER,
        content: 'Clear me',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'User',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [],
        edited: false,
        toolCalls: [],
        plan: [],
        memories: [],
        backgroundTask: null,
        sequence: 0n,
      };
      el.messages = [msgState];
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('clear-msg', msgState);
      el.waitingForAssistant = true;
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
      (el as any).chatClient = { clearChat: clearChatStub };
      await el.updateComplete;

      const clearBtn = el.shadowRoot!.querySelector('.clear-button') as HTMLElement;
      clearBtn.click();
      await Promise.resolve();
      await el.updateComplete;
    });

    it('should call chatClient.clearChat', () => {
      expect(clearChatStub.callCount).to.equal(1);
    });

    it('should pass the page to clearChat', () => {
      expect(clearChatStub.firstCall.args[0].page).to.equal('test-page');
    });

    it('should clear messages', () => {
      expect(el.messages).to.have.length(0);
    });

    it('should clear message lookup state', () => {
      const messagesById = (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById;
      expect(messagesById.size).to.equal(0);
    });

    it('should clear waiting state', () => {
      expect(el.waitingForAssistant).to.equal(false);
    });
  });

  describe('when localStorage has panel open', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    it('should restore the open state', () => {
      expect(el.drawerOpen).to.equal(true);
    });

    it('should show the panel as open', () => {
      const panel = el.shadowRoot!.querySelector('.panel');
      expect(panel!.classList.contains('open')).to.equal(true);
    });
  });

  describe('panel accessibility', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    it('should have role="log" on messages container', () => {
      const container = el.shadowRoot!.querySelector('.messages-container');
      expect(container!.getAttribute('role')).to.equal('log');
    });

    it('should have aria-live="polite" on messages container', () => {
      const container = el.shadowRoot!.querySelector('.messages-container');
      expect(container!.getAttribute('aria-live')).to.equal('polite');
    });

    it('should have aria-label on messages container', () => {
      const container = el.shadowRoot!.querySelector('.messages-container');
      expect(container!.getAttribute('aria-label')).to.equal('Chat messages');
    });

    it('should have id="chat-panel" on the panel element', () => {
      const panel = el.shadowRoot!.querySelector('#chat-panel');
      expect(panel).to.exist;
    });

    describe('FAB aria attributes', () => {
      it('should have aria-controls="chat-panel" on the FAB', () => {
        const fab = el.shadowRoot!.querySelector('.fab');
        expect(fab!.getAttribute('aria-controls')).to.equal('chat-panel');
      });

      it('should have aria-expanded="false" when panel is closed', () => {
        const fab = el.shadowRoot!.querySelector('.fab');
        expect(fab!.getAttribute('aria-expanded')).to.equal('false');
      });

      describe('when the panel is open', () => {
        beforeEach(async () => {
          el.drawerOpen = true;
          await el.updateComplete;
        });

        it('should have aria-expanded="true" on the FAB', () => {
          const fab = el.shadowRoot!.querySelector('.fab');
          expect(fab!.getAttribute('aria-expanded')).to.equal('true');
        });
      });
    });
  });

  describe('when close button is clicked', () => {
    let el: PageChatPanel;
    let fabFocusSpy: ReturnType<typeof spy>;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.drawerOpen = true;
      await el.updateComplete;

      const fab = el.shadowRoot!.querySelector('.fab') as HTMLButtonElement;
      fabFocusSpy = spy(fab, 'focus');

      const closeBtn = el.shadowRoot!.querySelector('.close-button') as HTMLElement;
      closeBtn.click();
      await el.updateComplete;
    });

    it('should return focus to the FAB', () => {
      expect(fabFocusSpy.calledOnce).to.equal(true);
    });
  });

  describe('text input', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    it('should have a contenteditable composer input', () => {
      const composerInput = el.shadowRoot!.querySelector('.composer-input');
      expect(composerInput).to.exist;
      expect(composerInput!.getAttribute('role')).to.equal('textbox');
    });

    it('should clamp input text to 2000 characters', async () => {
      el.agentConnected = true;
      await el.updateComplete;
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'a'.repeat(2500);
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
      expect(composerInput.textContent!.length).to.equal(2000);
    });

    it('should not render a send button while the draft is empty (#1349)', async () => {
      expect(el.shadowRoot!.querySelector('.send-button')).to.not.exist;
    });
  });

  describe('when Enter key is pressed', () => {
    let el: PageChatPanel;
    let sendSpy: SinonSpy;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
      // We can't easily spy on the private sendMessage method, but we can test
      // that Enter doesn't insert a newline (default prevented)
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'test message';
      const event = new KeyboardEvent('keydown', {
        key: 'Enter',
        cancelable: true,
        bubbles: true,
      });
      sendSpy = spy(event, 'preventDefault');
      composerInput.dispatchEvent(event);
    });

    it('should prevent default (no newline)', () => {
      expect(sendSpy.calledOnce).to.equal(true);
    });
  });

  describe('when Shift+Enter is pressed', () => {
    let el: PageChatPanel;
    let preventDefaultCalled: boolean;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'test message';
      const event = new KeyboardEvent('keydown', {
        key: 'Enter',
        shiftKey: true,
        cancelable: true,
        bubbles: true,
      });
      preventDefaultCalled = false;
      event.preventDefault = () => {
        preventDefaultCalled = true;
      };
      composerInput.dispatchEvent(event);
    });

    it('should not prevent default (allows newline)', () => {
      expect(preventDefaultCalled).to.equal(false);
    });
  });

  describe('empty state', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    it('should show empty state message when no messages', () => {
      const empty = el.shadowRoot!.querySelector('.empty-state');
      expect(empty).to.exist;
      expect(empty!.textContent).to.contain('Send a message');
    });
  });

  describe('visibility change handling', () => {
    let addEventListenerSpy: SinonSpy;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      addEventListenerSpy = spy(document, 'addEventListener');
      await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    afterEach(() => {
      addEventListenerSpy.restore();
    });

    it('should add visibilitychange listener on connect', () => {
      const visibilityCalls = addEventListenerSpy.getCalls().filter(
        (call) => call.args[0] === 'visibilitychange',
      );
      expect(visibilityCalls.length).to.be.greaterThan(0);
    });
  });

  describe('error banner', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      el.streamState = 'disconnected';
      el.error = new Error('Connection lost');
      await el.updateComplete;
    });

    it('should display the error banner', () => {
      const banner = el.shadowRoot!.querySelector('.status-banner.disconnected');
      expect(banner).to.exist;
    });

    it('should show the error message', () => {
      const banner = el.shadowRoot!.querySelector('.status-banner.disconnected');
      expect(banner!.textContent).to.contain('Connection lost');
    });
  });

  describe('thinking indicator', () => {
    describe('when a turn is active and awaiting the first token', () => {
      let el: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns('true');
        el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
        el.turnActive = true;
        el.waitingForAssistant = true;
        await el.updateComplete;
      });

      it('should show the thinking indicator', () => {
        const indicator = el.shadowRoot!.querySelector('.thinking-indicator');
        expect(indicator).to.exist;
      });

      it('should contain thinking text', () => {
        const indicator = el.shadowRoot!.querySelector('.thinking-indicator');
        expect(indicator!.textContent).to.contain('TestPersona is thinking');
      });

      it('should show the Stop button', () => {
        const stop = el.shadowRoot!.querySelector('.stop-button');
        expect(stop).to.exist;
      });
    });

    describe('when a turn is active after the first token (tool use / streaming)', () => {
      let el: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns('true');
        el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
        el.turnActive = true;
        el.waitingForAssistant = false;
        await el.updateComplete;
      });

      it('should still show the indicator (turn is active)', () => {
        const indicator = el.shadowRoot!.querySelector('.thinking-indicator');
        expect(indicator).to.exist;
      });

      it('should still show the Stop button so the user can stop tool use', () => {
        const stop = el.shadowRoot!.querySelector('.stop-button');
        expect(stop).to.exist;
      });

      it('should not show the thinking text once the first token arrived', () => {
        const indicator = el.shadowRoot!.querySelector('.thinking-indicator');
        expect(indicator!.textContent).to.not.contain('is thinking');
      });
    });

    describe('when no turn is active', () => {
      let el: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns('true');
        el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
        el.turnActive = false;
        await el.updateComplete;
      });

      it('should not show the thinking indicator', () => {
        const indicator = el.shadowRoot!.querySelector('.thinking-indicator');
        expect(indicator).to.not.exist;
      });

      it('should not show the Stop button', () => {
        const stop = el.shadowRoot!.querySelector('.stop-button');
        expect(stop).to.not.exist;
      });
    });
  });

  describe('when agent is connected', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
    });

    it('should enable the composer input', () => {
      const composerInput = el.shadowRoot!.querySelector('.composer-input');
      expect(composerInput!.getAttribute('contenteditable')).to.equal('true');
      expect(composerInput!.getAttribute('aria-disabled')).to.equal('false');
    });

    it('should enable the send button once a draft exists', async () => {
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'draft';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
      const btn = el.shadowRoot!.querySelector('.send-button') as HTMLButtonElement;
      expect(btn.disabled).to.equal(false);
    });
  });

  describe('inert attribute on panel', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    describe('when panel is closed', () => {
      it('should have inert attribute', () => {
        const panel = el.shadowRoot!.querySelector('.panel');
        expect(panel!.hasAttribute('inert')).to.equal(true);
      });
    });

    describe('when panel is open', () => {
      beforeEach(async () => {
        el.drawerOpen = true;
        await el.updateComplete;
      });

      it('should not have inert attribute', () => {
        const panel = el.shadowRoot!.querySelector('.panel');
        expect(panel!.hasAttribute('inert')).to.equal(false);
      });
    });
  });

  describe('reconnecting state', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.streamState = 'reconnecting';
      await el.updateComplete;
    });

    it('should show the reconnecting banner', () => {
      const banner = el.shadowRoot!.querySelector('.status-banner.reconnecting');
      expect(banner).to.exist;
      expect(banner!.textContent).to.contain('Reconnecting');
    });
  });

  describe('close button', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      const closeBtn = el.shadowRoot!.querySelector('.close-button') as HTMLElement;
      closeBtn.click();
      await el.updateComplete;
    });

    it('should close the panel', () => {
      expect(el.drawerOpen).to.equal(false);
    });
  });

  describe('addReaction()', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);

      // Seed a message with one reaction group directly into state
      const msgState: ChatMessageState = {
        id: 'msg-1',
        sender: Sender.USER,
        content: 'Hello',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'User',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [{ emoji: '👍', reactors: ['alice'], count: 1 }],
        edited: false,
        toolCalls: [],
        plan: [],
        memories: [],
        sequence: 0n,
      };
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('msg-1', msgState);
      el.messages = [msgState];
      await el.updateComplete;
    });

    describe('when adding a reaction with a new emoji', () => {
      beforeEach(async () => {
        (el as unknown as { addReaction(id: string, emoji: string, reactor: string): void }).addReaction('msg-1', '❤️', 'bob');
        await el.updateComplete;
      });

      it('should add a new reaction group', () => {
        const msg = el.messages[0]!;
        const group = msg.reactions.find((r) => r.emoji === '❤️');
        expect(group).to.not.be.undefined;
        expect(group!.count).to.equal(1);
        expect(group!.reactors).to.include('bob');
      });

      it('should preserve the existing reaction group', () => {
        const msg = el.messages[0]!;
        const group = msg.reactions.find((r) => r.emoji === '👍');
        expect(group).to.not.be.undefined;
      });
    });

    describe('when adding a reaction with an existing emoji', () => {
      let reactionsBefore: typeof el.messages[0]['reactions'];

      beforeEach(async () => {
        reactionsBefore = el.messages[0]!.reactions;
        (el as unknown as { addReaction(id: string, emoji: string, reactor: string): void }).addReaction('msg-1', '👍', 'bob');
        await el.updateComplete;
      });

      it('should update the reactor count', () => {
        const group = el.messages[0]!.reactions.find((r) => r.emoji === '👍');
        expect(group!.count).to.equal(2);
        expect(group!.reactors).to.include('bob');
      });

      it('should create a new reactions array reference for Lit reactivity', () => {
        expect(el.messages[0]!.reactions).to.not.equal(reactionsBefore);
      });
    });

    describe('when adding a reaction to a non-existent message', () => {
      it('should not throw', () => {
        expect(() => {
          (el as unknown as { addReaction(id: string, emoji: string, reactor: string): void }).addReaction('no-such-id', '👍', 'bob');
        }).to.not.throw();
      });
    });
  });

  describe('addMessage()', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    describe('when adding a new user message', () => {
      beforeEach(async () => {
        await (el as unknown as { addMessage(msg: object): Promise<void> }).addMessage({
          id: 'msg-1',
          sender: Sender.USER,
          content: 'Hello',
          senderName: 'User',
          replyToId: '',
          reactions: [],
          sequence: 0n,
          timestamp: null,
        });
        await el.updateComplete;
      });

      it('should add the message to messages array', () => {
        expect(el.messages).to.have.length(1);
        expect(el.messages[0]!.id).to.equal('msg-1');
      });

      it('should store the message in messagesById', () => {
        const stored = (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.get('msg-1');
        expect(stored).to.not.be.undefined;
      });
    });

    describe('when adding an assistant message with no senderName', () => {
      beforeEach(async () => {
        await (el as unknown as { addMessage(msg: object): Promise<void> }).addMessage({
          id: 'msg-assistant-1',
          sender: Sender.ASSISTANT,
          content: 'Hello from the assistant',
          senderName: '',
          replyToId: '',
          reactions: [],
          sequence: 0n,
          timestamp: null,
        });
        await el.updateComplete;
      });

      it('should substitute the persona name as senderName', () => {
        expect(el.messages[0]!.senderName).to.equal('TestPersona');
      });

      it('should render the persona name in the chat bubble', () => {
        const bubble = el.shadowRoot!.querySelector('chat-message-bubble');
        expect(bubble).to.exist;
        const senderDiv = bubble!.shadowRoot!.querySelector('.sender-name');
        expect(senderDiv).to.exist;
        expect(senderDiv!.textContent).to.equal('TestPersona');
      });
    });

    describe('when adding an assistant message with an explicit senderName', () => {
      beforeEach(async () => {
        await (el as unknown as { addMessage(msg: object): Promise<void> }).addMessage({
          id: 'msg-assistant-2',
          sender: Sender.ASSISTANT,
          content: 'Hello from a named assistant',
          senderName: 'CustomBot',
          replyToId: '',
          reactions: [],
          sequence: 0n,
          timestamp: null,
        });
        await el.updateComplete;
      });

      it('should keep the explicit senderName', () => {
        expect(el.messages[0]!.senderName).to.equal('CustomBot');
      });
    });

    describe('when the same message is added twice (replay deduplication)', () => {
      const msg = {
        id: 'msg-dup',
        sender: Sender.USER,
        content: 'Original',
        senderName: 'User',
        replyToId: '',
        reactions: [],
        sequence: 0n,
        timestamp: null,
      };

      beforeEach(async () => {
        await (el as unknown as { addMessage(msg: object): Promise<void> }).addMessage(msg);
        await (el as unknown as { addMessage(msg: object): Promise<void> }).addMessage({ ...msg, content: 'Replayed' });
        await el.updateComplete;
      });

      it('should not add a duplicate entry', () => {
        expect(el.messages).to.have.length(1);
      });

      it('should update content in place', () => {
        expect(el.messages[0]!.content).to.equal('Replayed');
      });
    });
  });

  describe('editMessage()', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);

      const msgState: ChatMessageState = {
        id: 'edit-msg',
        sender: Sender.USER,
        content: 'Original content',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'User',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [],
        edited: false,
        toolCalls: [],
        plan: [],
        memories: [],
        sequence: 0n,
      };
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('edit-msg', msgState);
      el.messages = [msgState];
      await el.updateComplete;
    });

    describe('when editing an existing message', () => {
      beforeEach(async () => {
        await (el as unknown as { editMessage(id: string, newContent: string): Promise<void> }).editMessage('edit-msg', 'Updated content');
        await el.updateComplete;
      });

      it('should update the message content', () => {
        expect(el.messages[0]!.content).to.equal('Updated content');
      });

      it('should mark the message as edited', () => {
        expect(el.messages[0]!.edited).to.equal(true);
      });
    });

    describe('when editing a non-existent message', () => {
      it('should not throw', async () => {
        let threw = false;
        try {
          await (el as unknown as { editMessage(id: string, newContent: string): Promise<void> }).editMessage('no-such-id', 'New content');
        } catch {
          threw = true;
        }
        expect(threw).to.equal(false);
      });
    });
  });

  describe('error clearing after reconnect', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      el.streamState = 'disconnected';
      el.error = new Error('Connection lost');
      await el.updateComplete;
    });

    describe('when the stream reconnects and error is cleared', () => {
      beforeEach(async () => {
        el.streamState = 'connected';
        el.error = null;
        await el.updateComplete;
      });

      it('should not show the error banner', () => {
        const banner = el.shadowRoot!.querySelector('.status-banner.disconnected');
        expect(banner).to.not.exist;
      });

      it('should have null error state', () => {
        expect(el.error).to.be.null;
      });
    });
  });

  describe('stream deferral', () => {

    describe('when connected to DOM with panel closed and page set', () => {
      let startStreamCallCount: number;

      beforeEach(async () => {
        startStreamCallCount = startStreamStub.callCount;
        localStorageStub.getItem.returns(null);
        await fixture(html`<page-chat-panel page="test-page"></page-chat-panel>`);
      });

      it('should NOT call startStream', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCount);
      });
    });

    describe('when panel is opened for the first time with page set', () => {
      let el: PageChatPanel;
      let startStreamCallCountBeforeOpen: number;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page"></page-chat-panel>`);
        startStreamCallCountBeforeOpen = startStreamStub.callCount;
        el.openDrawer();
        await el.updateComplete;
      });

      it('should call startStream', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCountBeforeOpen + 1);
      });
    });

    describe('when page changes and panel has never been opened', () => {
      let el: PageChatPanel;
      let startStreamCallCountBeforeChange: number;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page"></page-chat-panel>`);
        startStreamCallCountBeforeChange = startStreamStub.callCount;
        el.page = 'new-page';
        await el.updateComplete;
      });

      it('should NOT call startStream', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCountBeforeChange);
      });
    });

    describe('when page changes after panel has been opened', () => {
      let el: PageChatPanel;
      let startStreamCallCountBeforeChange: number;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page"></page-chat-panel>`);
        el.openDrawer();
        await el.updateComplete;
        startStreamCallCountBeforeChange = startStreamStub.callCount;
        el.page = 'new-page';
        await el.updateComplete;
      });

      it('should call startStream', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCountBeforeChange + 1);
      });
    });

    describe('when page transitions from empty string to a real value and panel is already open', () => {
      let el: PageChatPanel;
      let startStreamCallCountBeforeChange: number;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page=""></page-chat-panel>`);
        el.openDrawer();
        await el.updateComplete;
        startStreamCallCountBeforeChange = startStreamStub.callCount;
        el.page = 'new-page';
        await el.updateComplete;
      });

      it('should call startStream', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCountBeforeChange + 1);
      });
    });

    describe('when localStorage restores panel as open', () => {
      let startStreamCallCount: number;

      beforeEach(async () => {
        startStreamCallCount = startStreamStub.callCount;
        localStorageStub.getItem.returns('true');
        await fixture(html`<page-chat-panel page="test-page"></page-chat-panel>`);
      });

      it('should call startStream because panel is restored as open', () => {
        expect(startStreamStub.callCount).to.equal(startStreamCallCount + 1);
      });
    });
  });

  describe('permission prompt rendering', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
    });

    describe('when pendingPermission is null', () => {

      it('should not render the permission prompt', () => {
        const prompt = el.shadowRoot!.querySelector('.permission-prompt');
        expect(prompt).to.not.exist;
      });
    });

    describe('when pendingPermission is set', () => {

      beforeEach(async () => {
        el.pendingPermission = {
          requestId: 'req-1',
          title: 'File Access',
          description: 'Read /etc/passwd',
          options: [
            { optionId: 'allow', label: 'Allow', description: 'Allow this access' },
            { optionId: 'allow-all', label: 'Allow All', description: 'Allow all file access' },
          ],
        };
        await el.updateComplete;
      });

      it('should render the permission prompt', () => {
        const prompt = el.shadowRoot!.querySelector('.permission-prompt');
        expect(prompt).to.exist;
      });

      it('should render the permission title', () => {
        const title = el.shadowRoot!.querySelector('.permission-title');
        expect(title).to.exist;
        expect(title!.textContent).to.contain('Permission requested');
      });

      it('should render the description with title', () => {
        const desc = el.shadowRoot!.querySelector('.permission-description');
        expect(desc).to.exist;
        expect(desc!.textContent).to.contain('File Access');
        expect(desc!.textContent).to.contain('Read /etc/passwd');
      });

      it('should render option buttons', () => {
        const buttons = el.shadowRoot!.querySelectorAll('.permission-btn:not(.cancel)');
        expect(buttons).to.have.lengthOf(2);
        expect(buttons[0]!.textContent).to.contain('Allow');
        expect(buttons[1]!.textContent).to.contain('Allow All');
      });

      it('should render the deny button', () => {
        const cancelBtn = el.shadowRoot!.querySelector('.permission-btn.cancel');
        expect(cancelBtn).to.exist;
        expect(cancelBtn!.textContent).to.contain('Deny');
      });
    });

    describe('when an option button is clicked', () => {
      let respondToPermissionStub: SinonStub;

      beforeEach(async () => {
        respondToPermissionStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { respondToPermission: respondToPermissionStub };
        el.pendingPermission = {
          requestId: 'req-1',
          title: 'File Access',
          description: 'Read file',
          options: [
            { optionId: 'allow', label: 'Allow', description: 'Allow this access' },
          ],
        };
        await el.updateComplete;

        const optionBtn = el.shadowRoot!.querySelector('.permission-btn:not(.cancel)') as HTMLButtonElement;
        optionBtn.click();
        await el.updateComplete;
      });

      it('should call respondToPermission on the client', () => {
        expect(respondToPermissionStub.callCount).to.equal(1);
      });

      it('should pass the correct optionId to respondToPermission', () => {
        const callArg = respondToPermissionStub.firstCall.args[0];
        expect(callArg.selectedOptionId).to.equal('allow');
      });

      it('should pass the correct requestId to respondToPermission', () => {
        const callArg = respondToPermissionStub.firstCall.args[0];
        expect(callArg.requestId).to.equal('req-1');
      });

      it('should clear pendingPermission', () => {
        expect(el.pendingPermission).to.be.null;
      });

      it('should remove the permission prompt from the DOM', () => {
        const prompt = el.shadowRoot!.querySelector('.permission-prompt');
        expect(prompt).to.not.exist;
      });
    });

    describe('when multiple option buttons exist and second is clicked', () => {
      let respondToPermissionStub: SinonStub;

      beforeEach(async () => {
        respondToPermissionStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { respondToPermission: respondToPermissionStub };
        el.pendingPermission = {
          requestId: 'req-multi',
          title: 'Shell Access',
          description: 'Run command',
          options: [
            { optionId: 'allow-once', label: 'Allow Once', description: 'Allow this once' },
            { optionId: 'allow-always', label: 'Allow Always', description: 'Allow forever' },
          ],
        };
        await el.updateComplete;

        const optionBtns = el.shadowRoot!.querySelectorAll('.permission-btn:not(.cancel)');
        (optionBtns[1] as HTMLButtonElement).click();
        await el.updateComplete;
      });

      it('should pass the second option optionId', () => {
        const callArg = respondToPermissionStub.firstCall.args[0];
        expect(callArg.selectedOptionId).to.equal('allow-always');
      });
    });

    describe('when multiple permission requests arrive in sequence', () => {
      let respondToPermissionStub: SinonStub;

      beforeEach(async () => {
        respondToPermissionStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { respondToPermission: respondToPermissionStub };

        // First permission
        el.pendingPermission = {
          requestId: 'seq-1',
          title: 'First Request',
          description: 'First description',
          options: [{ optionId: 'opt-1', label: 'Accept', description: 'Accept first' }],
        };
        await el.updateComplete;

        const firstBtn = el.shadowRoot!.querySelector('.permission-btn:not(.cancel)') as HTMLButtonElement;
        firstBtn.click();
        await el.updateComplete;

        // Second permission
        el.pendingPermission = {
          requestId: 'seq-2',
          title: 'Second Request',
          description: 'Second description',
          options: [{ optionId: 'opt-2', label: 'Accept', description: 'Accept second' }],
        };
        await el.updateComplete;

        const secondBtn = el.shadowRoot!.querySelector('.permission-btn:not(.cancel)') as HTMLButtonElement;
        secondBtn.click();
        await el.updateComplete;
      });

      it('should have called respondToPermission twice', () => {
        expect(respondToPermissionStub.callCount).to.equal(2);
      });

      it('should have sent the first requestId on the first call', () => {
        expect(respondToPermissionStub.firstCall.args[0].requestId).to.equal('seq-1');
      });

      it('should have sent the second requestId on the second call', () => {
        expect(respondToPermissionStub.secondCall.args[0].requestId).to.equal('seq-2');
      });

      it('should have cleared pendingPermission after the second response', () => {
        expect(el.pendingPermission).to.be.null;
      });
    });

    describe('when the deny button is clicked', () => {
      let respondToPermissionStub: SinonStub;

      beforeEach(async () => {
        respondToPermissionStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { respondToPermission: respondToPermissionStub };
        el.pendingPermission = {
          requestId: 'req-deny',
          title: 'File Access',
          description: 'Read file',
          options: [
            { optionId: 'allow', label: 'Allow', description: 'Allow this access' },
          ],
        };
        await el.updateComplete;

        const cancelBtn = el.shadowRoot!.querySelector('.permission-btn.cancel') as HTMLButtonElement;
        cancelBtn.click();
        await el.updateComplete;
      });

      it('should call respondToPermission with empty optionId', () => {
        expect(respondToPermissionStub.callCount).to.equal(1);
        const callArg = respondToPermissionStub.firstCall.args[0];
        expect(callArg.selectedOptionId).to.equal('');
      });

      it('should clear pendingPermission', () => {
        expect(el.pendingPermission).to.be.null;
      });
    });
  });

  describe('updateToolCall()', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);

      const msgState: ChatMessageState = {
        id: 'tc-msg',
        sender: Sender.ASSISTANT,
        content: 'Using tools',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'TestPersona',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [],
        edited: false,
        toolCalls: [],
        plan: [],
        memories: [],
        sequence: 0n,
      };
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('tc-msg', msgState);
      el.messages = [msgState];
      await el.updateComplete;
    });

    describe('when adding a new tool call to a message', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'running');
        await el.updateComplete;
      });

      it('should create a new tool call entry', () => {
        expect(el.messages[0]!.toolCalls).to.have.length(1);
      });

      it('should set the correct toolCallId', () => {
        expect(el.messages[0]!.toolCalls[0]!.toolCallId).to.equal('tc-1');
      });

      it('should set the correct title', () => {
        expect(el.messages[0]!.toolCalls[0]!.title).to.equal('Read File');
      });

      it('should set the correct status', () => {
        expect(el.messages[0]!.toolCalls[0]!.status).to.equal('running');
      });
    });

    describe('when updating an existing tool call', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'running');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'complete');
        await el.updateComplete;
      });

      it('should not duplicate the tool call entry', () => {
        expect(el.messages[0]!.toolCalls).to.have.length(1);
      });

      it('should update the status', () => {
        expect(el.messages[0]!.toolCalls[0]!.status).to.equal('complete');
      });
    });

    describe('when a partial update carries empty detail/kind (status-only update)', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', 'Run command', 'in_progress', 'execute', 'journalctl --since today');
        // Subsequent status-only update with empty kind/detail.
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', '', 'completed', '', '');
        await el.updateComplete;
      });

      it('should apply the new status', () => {
        expect(el.messages[0]!.toolCalls[0]!.status).to.equal('completed');
      });

      it('should preserve the detail from the initial notification', () => {
        expect(el.messages[0]!.toolCalls[0]!.detail).to.equal('journalctl --since today');
      });

      it('should preserve the kind from the initial notification', () => {
        expect(el.messages[0]!.toolCalls[0]!.kind).to.equal('execute');
      });

      it('should preserve the title from the initial notification', () => {
        expect(el.messages[0]!.toolCalls[0]!.title).to.equal('Run command');
      });
    });

    describe('when adding multiple different tool calls', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'complete');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).updateToolCall('tc-msg', 'tc-2', 'Write File', 'running');
        await el.updateComplete;
      });

      it('should have two tool call entries', () => {
        expect(el.messages[0]!.toolCalls).to.have.length(2);
      });

      it('should preserve the first tool call', () => {
        expect(el.messages[0]!.toolCalls[0]!.toolCallId).to.equal('tc-1');
      });

      it('should add the second tool call', () => {
        expect(el.messages[0]!.toolCalls[1]!.toolCallId).to.equal('tc-2');
      });
    });

    describe('when the message id does not exist', () => {

      it('should not throw', () => {
        expect(() => {
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          (el as any).updateToolCall('no-such-msg', 'tc-1', 'Read File', 'running');
        }).to.not.throw();
      });
    });

    describe('when adding a new tool call and user has not scrolled', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = false;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'running');
        await el.updateComplete;
      });

      it('should auto-scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.be.greaterThan(0);
      });
    });

    describe('when adding a new tool call and user has scrolled up', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).updateToolCall('tc-msg', 'tc-1', 'Read File', 'running');
        await el.updateComplete;
      });

      it('should not auto-scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.equal(0);
      });
    });

    describe('when adding a new tool call with kind and detail', () => {
      let startedAtMsBefore: number;

      beforeEach(async () => {
        startedAtMsBefore = Date.now();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).updateToolCall('tc-msg', 'tc-kind', 'Read File', 'in_progress', 'read', '/path/to/file.ts');
        await el.updateComplete;
      });

      it('should set the kind field', () => {
        expect(el.messages[0]!.toolCalls[0]!.kind).to.equal('read');
      });

      it('should set the detail field', () => {
        expect(el.messages[0]!.toolCalls[0]!.detail).to.equal('/path/to/file.ts');
      });

      it('should set startedAtMs to approximately now', () => {
        const startedAtMs = el.messages[0]!.toolCalls[0]!.startedAtMs;
        expect(startedAtMs).to.be.greaterThanOrEqual(startedAtMsBefore);
        expect(startedAtMs).to.be.lessThanOrEqual(Date.now());
      });
    });

    describe('when updating an existing tool call', () => {
      let originalStartedAtMs: number;

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).updateToolCall('tc-msg', 'tc-preserve', 'Read File', 'in_progress', 'read', 'old detail');
        originalStartedAtMs = el.messages[0]!.toolCalls[0]!.startedAtMs;
        // Update the same tool call
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).updateToolCall('tc-msg', 'tc-preserve', 'Read File', 'completed', 'read', 'new detail');
        await el.updateComplete;
      });

      it('should preserve the original startedAtMs', () => {
        expect(el.messages[0]!.toolCalls[0]!.startedAtMs).to.equal(originalStartedAtMs);
      });

      it('should update the kind and detail', () => {
        expect(el.messages[0]!.toolCalls[0]!.detail).to.equal('new detail');
      });
    });
  });

  describe('toolCalls passed to chat-message-bubble', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);

      const msgState: ChatMessageState = {
        id: 'tc-render-msg',
        sender: Sender.ASSISTANT,
        content: 'Tool result',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'TestPersona',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [],
        edited: false,
        toolCalls: [
          { toolCallId: 'tc-a', title: 'Search', status: 'completed', kind: 'search', detail: '', completedAtMs: null, startedAtMs: 0 },
          { toolCallId: 'tc-b', title: 'Execute', status: 'in_progress', kind: 'execute', detail: '', completedAtMs: null, startedAtMs: 0 },
        ],
        plan: [],
        memories: [],
        backgroundTask: null,
        sequence: 0n,
      };
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('tc-render-msg', msgState);
      el.messages = [msgState];
      await el.updateComplete;
    });

    it('should pass toolCalls to the chat-message-bubble component', () => {
      const bubble = el.shadowRoot!.querySelector('chat-message-bubble');
      expect(bubble).to.exist;
      expect((bubble as unknown as { toolCalls: unknown[] }).toolCalls).to.have.length(2);
    });
  });

  describe('editMessage() streaming behavior', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);

      const msgState: ChatMessageState = {
        id: 'stream-msg',
        sender: Sender.ASSISTANT,
        content: 'Original',
        renderedHtml: '',
        timestamp: new Date(),
        senderName: 'TestPersona',
        agentDisplayName: '',
        systemEvent: false,
        replyToId: '',
        reactions: [],
        edited: false,
        toolCalls: [],
        plan: [],
        memories: [],
        sequence: 0n,
      };
      (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById.set('stream-msg', msgState);
      el.messages = [msgState];
      await el.updateComplete;
    });

    describe('when editing with streaming=true', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).editMessage('stream-msg', 'Streaming content', true);
        await el.updateComplete;
      });

      it('should update the content', () => {
        expect(el.messages[0]!.content).to.equal('Streaming content');
      });

      it('should NOT mark the message as edited', () => {
        expect(el.messages[0]!.edited).to.equal(false);
      });
    });

    describe('when editing with streaming=false', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).editMessage('stream-msg', 'Final content', false);
        await el.updateComplete;
      });

      it('should update the content', () => {
        expect(el.messages[0]!.content).to.equal('Final content');
      });

      it('should mark the message as edited', () => {
        expect(el.messages[0]!.edited).to.equal(true);
      });
    });

    describe('when editing with streaming=true and user has not scrolled', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = false;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).editMessage('stream-msg', 'Streaming update', true);
        await el.updateComplete;
      });

      it('should auto-scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.be.greaterThan(0);
      });
    });

    describe('when editing with streaming=true and user has scrolled up', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).editMessage('stream-msg', 'Streaming update', true);
        await el.updateComplete;
      });

      it('should not auto-scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.equal(0);
      });
    });
  });

  describe('_chatAvailable and agent state', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns('true');
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    });

    describe('when only poolConnected is true', () => {

      beforeEach(async () => {
        el.poolConnected = true;
        el.agentConnected = false;
        await el.updateComplete;
      });

      it('should consider chat available', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private getter for testing
        expect((el as any)._chatAvailable).to.equal(true);
      });

      it('should enable the composer input', () => {
        const composerInput = el.shadowRoot!.querySelector('.composer-input');
        expect(composerInput!.getAttribute('contenteditable')).to.equal('true');
      });

      it('should enable the send button once a draft exists', async () => {
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'draft';
        composerInput.dispatchEvent(new Event('input'));
        await el.updateComplete;
        const btn = el.shadowRoot!.querySelector('.send-button') as HTMLButtonElement;
        expect(btn.disabled).to.equal(false);
      });
    });

    describe('when only agentConnected is true', () => {

      beforeEach(async () => {
        el.poolConnected = false;
        el.agentConnected = true;
        await el.updateComplete;
      });

      it('should consider chat available', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private getter for testing
        expect((el as any)._chatAvailable).to.equal(true);
      });

      it('should enable the send button once a draft exists', async () => {
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'draft';
        composerInput.dispatchEvent(new Event('input'));
        await el.updateComplete;
        const btn = el.shadowRoot!.querySelector('.send-button') as HTMLButtonElement;
        expect(btn.disabled).to.equal(false);
      });
    });

    describe('when neither poolConnected nor agentConnected', () => {

      beforeEach(async () => {
        el.poolConnected = false;
        el.agentConnected = false;
        await el.updateComplete;
      });

      it('should not consider chat available', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private getter for testing
        expect((el as any)._chatAvailable).to.equal(false);
      });

      it('should disable the composer input', () => {
        const composerInput = el.shadowRoot!.querySelector('.composer-input');
        expect(composerInput!.getAttribute('contenteditable')).to.equal('false');
      });

      it('should disable the send button when a draft exists', async () => {
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'draft';
        composerInput.dispatchEvent(new Event('input'));
        await el.updateComplete;
        const btn = el.shadowRoot!.querySelector('.send-button') as HTMLButtonElement;
        expect(btn.disabled).to.equal(true);
      });

      it('should show disconnected banner', () => {
        const banner = el.shadowRoot!.querySelector('.status-banner.disconnected');
        expect(banner).to.exist;
      });
    });

    describe('FAB disabled state when neither connected (panel closed)', () => {
      let closedEl: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        closedEl = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
        closedEl.poolConnected = false;
        closedEl.agentConnected = false;
        await closedEl.updateComplete;
      });

      it('should render the FAB with disabled class', () => {
        const fab = closedEl.shadowRoot!.querySelector('.fab');
        expect(fab).to.exist;
        expect(fab!.classList.contains('disabled')).to.equal(true);
      });
    });

    describe('FAB enabled state when poolConnected (panel closed)', () => {
      let closedEl: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        closedEl = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
        closedEl.poolConnected = true;
        closedEl.agentConnected = false;
        await closedEl.updateComplete;
      });

      it('should render the FAB without disabled class', () => {
        const fab = closedEl.shadowRoot!.querySelector('.fab');
        expect(fab).to.exist;
        expect(fab!.classList.contains('disabled')).to.equal(false);
      });
    });

    describe('when agentStarting is true', () => {

      beforeEach(async () => {
        el.agentStarting = true;
        el.agentConnected = false;
        el.poolConnected = false;
        await el.updateComplete;
      });

      it('should show the starting assistant banner', () => {
        const banner = el.shadowRoot!.querySelector('.status-banner.reconnecting');
        expect(banner).to.exist;
        expect(banner!.textContent).to.contain('Starting assistant...');
      });
    });

    describe('when poolConnected but not agentConnected and not starting', () => {

      beforeEach(async () => {
        el.poolConnected = true;
        el.agentConnected = false;
        el.agentStarting = false;
        await el.updateComplete;
      });

      it('should show the send a message to start banner', () => {
        const banners = el.shadowRoot!.querySelectorAll('.status-banner');
        const startBanner = Array.from(banners).find((b) => b.textContent!.includes('Send a message to start'));
        expect(startBanner).to.exist;
      });
    });
  });

  describe('Ctrl+Space global keyboard shortcut', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
      el.agentConnected = true;
      await el.updateComplete;
    });

    describe('when Ctrl+Space is pressed', () => {
      let initialState: boolean;

      beforeEach(async () => {
        initialState = el.drawerOpen;
        const event = new KeyboardEvent('keydown', {
          key: ' ',
          code: 'Space',
          ctrlKey: true,
          cancelable: true,
          bubbles: true,
        });
        document.dispatchEvent(event);
        await el.updateComplete;
      });

      it('should toggle the panel open state', () => {
        expect(el.drawerOpen).to.not.equal(initialState);
      });
    });
  });
});

// Separate describe block for testing stream iteration methods directly.
// Does NOT stub startStream on the prototype — creates fixtures without a `page`
// attribute so connectedCallback doesn't auto-invoke startStream.
describe('PageChatPanel stream methods', () => {
  let el: PageChatPanel;
  let localStorageGetItemStub: SinonStub;
  let localStorageSetItemStub: SinonStub;
  let localStorageRemoveItemStub: SinonStub;
  let fetchStubInner: SinonStub;
  let pollChatStatusInnerStub: SinonStub;

  beforeEach(async () => {
    localStorageGetItemStub = stub(localStorage, 'getItem').returns(null);
    localStorageSetItemStub = stub(localStorage, 'setItem');
    localStorageRemoveItemStub = stub(localStorage, 'removeItem');
    fetchStubInner = stub(window, 'fetch').resolves(new Response(new Uint8Array(0), { status: 200 }));
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
    pollChatStatusInnerStub = stub(PageChatPanel.prototype as any, 'pollChatStatus').resolves();
    // No page attribute → connectedCallback skips startStream
    el = await fixture(html`<page-chat-panel persona="TestPersona"></page-chat-panel>`);
  });

  afterEach(() => {
    localStorageGetItemStub.restore();
    localStorageSetItemStub.restore();
    localStorageRemoveItemStub.restore();
    fetchStubInner.restore();
    pollChatStatusInnerStub.restore();
    resetForTesting();
  });

  describe('runStreamIteration()', () => {

    describe('when subscribeChat yields events and completes', () => {
      let onResetDelayCallCount: number;

      beforeEach(async () => {
        onResetDelayCallCount = 0;
        const controller = new AbortController();
        // Do NOT set el.page via the property — that would trigger updated() → startStream()
        el.error = new Error('old error');
        el.streamState = 'reconnecting';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          subscribeChat: async function*() {
            yield { event: { case: undefined } };
            yield { event: { case: undefined } };
          },
        };

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).runStreamIteration(controller.signal, () => { onResetDelayCallCount++; });
        await el.updateComplete;
      });

      it('should set streamState to connected', () => {
        expect(el.streamState).to.equal('connected');
      });

      it('should clear the error', () => {
        expect(el.error).to.be.null;
      });

      it('should call onResetDelay for each event', () => {
        expect(onResetDelayCallCount).to.equal(2);
      });
    });

    describe('when subscribeChat completes immediately with no events', () => {

      beforeEach(async () => {
        const controller = new AbortController();
        // Do NOT set el.page via the property — that would trigger updated() → startStream()
        el.error = new Error('stale error');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          subscribeChat: async function*() { /* empty */ },
        };

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).runStreamIteration(controller.signal, () => { /* noop */ });
        await el.updateComplete;
      });

      it('should set streamState to connected', () => {
        expect(el.streamState).to.equal('connected');
      });

      it('should clear the error', () => {
        expect(el.error).to.be.null;
      });
    });
  });

  describe('prepareStreamReconnect()', () => {

    describe('when called with an already-aborted signal', () => {
      let returnedDelay: number;
      const testError = new Error('stream error');

      beforeEach(async () => {
        const controller = new AbortController();
        controller.abort(); // Pre-abort so waitForReconnectDelay resolves immediately
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        returnedDelay = await (el as any).prepareStreamReconnect(testError, controller.signal, 1000);
        await el.updateComplete;
      });

      it('should set streamState to reconnecting', () => {
        expect(el.streamState).to.equal('reconnecting');
      });

      it('should set the error from the caught error', () => {
        expect(el.error).to.equal(testError);
      });

      it('should return the doubled delay', () => {
        expect(returnedDelay).to.equal(2000);
      });
    });

    describe('when delay would exceed the maximum', () => {
      let returnedDelay: number;

      beforeEach(async () => {
        const controller = new AbortController();
        controller.abort();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        returnedDelay = await (el as any).prepareStreamReconnect(new Error('err'), controller.signal, 20000);
      });

      it('should cap the delay at 30000ms', () => {
        expect(returnedDelay).to.equal(30000);
      });
    });

    describe('when the error is not an Error instance', () => {

      beforeEach(async () => {
        const controller = new AbortController();
        controller.abort();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).prepareStreamReconnect('string error', controller.signal, 1000);
        await el.updateComplete;
      });

      it('should wrap the value in an Error object', () => {
        expect(el.error).to.be.instanceof(Error);
        expect(el.error!.message).to.equal('string error');
      });
    });
  });

  describe('waitForReconnectDelay()', () => {
    let clock: SinonFakeTimers;

    beforeEach(() => {
      clock = useFakeTimers();
    });

    afterEach(() => {
      clock.restore();
    });

    describe('when signal is already aborted', () => {
      let resolved: boolean;

      beforeEach(async () => {
        resolved = false;
        const controller = new AbortController();
        controller.abort();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).waitForReconnectDelay(controller.signal, 5000).then(() => {
          resolved = true;
        });
        await clock.tickAsync(0);
      });

      it('should resolve immediately without waiting', () => {
        expect(resolved).to.equal(true);
      });
    });

    describe('when the delay has not yet elapsed', () => {
      let resolved: boolean;

      beforeEach(async () => {
        resolved = false;
        const controller = new AbortController();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).waitForReconnectDelay(controller.signal, 2000).then(() => {
          resolved = true;
        });
        await clock.tickAsync(1999);
      });

      it('should not resolve before the delay elapses', () => {
        expect(resolved).to.equal(false);
      });

      describe('after the delay elapses', () => {

        beforeEach(async () => {
          await clock.tickAsync(1);
        });

        it('should resolve', () => {
          expect(resolved).to.equal(true);
        });
      });
    });

    describe('when signal is aborted mid-delay', () => {
      let resolved: boolean;

      beforeEach(async () => {
        resolved = false;
        const controller = new AbortController();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).waitForReconnectDelay(controller.signal, 5000).then(() => {
          resolved = true;
        });
        await clock.tickAsync(1000);
        controller.abort();
        await clock.tickAsync(0);
      });

      it('should resolve early when signal is aborted', () => {
        expect(resolved).to.equal(true);
      });
    });
  });

  describe('startStream()', () => {
    // Note: We do NOT set el.page via the property in these tests — doing so would trigger
    // Lit's updated() lifecycle which auto-calls startStream() and interferes with our test.
    // The mock subscribeChat ignores the page value in the request, so el.page can be empty.

    describe('when subscribeChat completes cleanly with no events', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          subscribeChat: async function*() { /* empty — clean end */ },
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).startStream();
        await el.updateComplete;
      });

      it('should end in disconnected state', () => {
        expect(el.streamState).to.equal('disconnected');
      });
    });

    describe('when subscribeChat throws an AbortError', () => {

      beforeEach(async () => {
        const abortError = new Error('The operation was aborted');
        abortError.name = 'AbortError';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          subscribeChat: async function*() {
            yield* [];
            throw abortError;
          },
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).startStream();
        await el.updateComplete;
      });

      it('should exit without reconnecting and end in disconnected state', () => {
        expect(el.streamState).to.equal('disconnected');
      });
    });

    describe('when subscribeChat throws a non-abort error', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          subscribeChat: async function*() {
            yield* [];
            throw new Error('network error');
          },
        };
        // Stub prepareStreamReconnect to abort the stream immediately and prevent real delays
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
        stub(el as any, 'prepareStreamReconnect').callsFake(async () => {
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
          (el as any).streamSubscription?.abort();
          return 2000;
        });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).startStream();
        await el.updateComplete;
      });

      it('should attempt reconnect and end in disconnected state', () => {
        expect(el.streamState).to.equal('disconnected');
      });
    });
  });

  describe('stopStream()', () => {

    describe('when there is an active stream subscription', () => {
      let abortSpy: SinonSpy;

      beforeEach(() => {
        const controller = new AbortController();
        abortSpy = spy(controller, 'abort');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).streamSubscription = controller;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).stopStream();
      });

      it('should abort the subscription', () => {
        expect(abortSpy.callCount).to.equal(1);
      });

      it('should set streamState to disconnected', () => {
        expect(el.streamState).to.equal('disconnected');
      });

      it('should clear streamSubscription', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        expect((el as any).streamSubscription).to.be.undefined;
      });
    });

    describe('when there is no active stream subscription', () => {

      it('should not throw', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        expect(() => (el as any).stopStream()).to.not.throw();
      });
    });
  });

  describe('handleChatEvent()', () => {

    describe('when event is newMessage', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'newMessage',
            value: {
              id: 'evt-msg-1',
              sender: Sender.USER,
              content: 'Hello from event',
              senderName: 'User',
              replyToId: '',
              reactions: [],
              sequence: 0n,
              timestamp: null,
            },
          },
        });
        await el.updateComplete;
      });

      it('should add the message', () => {
        expect(el.messages).to.have.length(1);
        expect(el.messages[0]!.id).to.equal('evt-msg-1');
      });
    });

    describe('when event is edit', () => {

      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'edit-evt-msg',
          sender: Sender.USER,
          content: 'Original',
          renderedHtml: '',
          timestamp: new Date(),
          senderName: 'User',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('edit-evt-msg', msgState);
        el.messages = [msgState];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'edit',
            value: { messageId: 'edit-evt-msg', newContent: 'Edited content' },
          },
        });
        await el.updateComplete;
      });

      it('should update the message content', () => {
        expect(el.messages[0]!.content).to.equal('Edited content');
      });

      it('should mark the message as edited', () => {
        expect(el.messages[0]!.edited).to.equal(true);
      });
    });

    describe('when event is reaction', () => {

      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'reaction-evt-msg',
          sender: Sender.USER,
          content: 'React to me',
          renderedHtml: '',
          timestamp: new Date(),
          senderName: 'User',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('reaction-evt-msg', msgState);
        el.messages = [msgState];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'reaction',
            value: { messageId: 'reaction-evt-msg', emoji: '👍', reactor: 'alice' },
          },
        });
        await el.updateComplete;
      });

      it('should add the reaction', () => {
        const reactions = el.messages[0]!.reactions;
        expect(reactions).to.have.length(1);
        expect(reactions[0]!.emoji).to.equal('👍');
      });
    });

    describe('when event is permissionRequest', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'permissionRequest',
            value: {
              requestId: 'perm-1',
              title: 'Tool Use',
              description: 'Run shell command',
              options: [
                { optionId: 'allow', label: 'Allow', description: 'Allow once' },
              ],
            },
          },
        });
        await el.updateComplete;
      });

      it('should set pendingPermission', () => {
        expect(el.pendingPermission).to.not.be.null;
        expect(el.pendingPermission!.requestId).to.equal('perm-1');
      });

      it('should map the title from the event', () => {
        expect(el.pendingPermission!.title).to.equal('Tool Use');
      });

      it('should map options from the event', () => {
        expect(el.pendingPermission!.options).to.have.length(1);
        expect(el.pendingPermission!.options[0]!.optionId).to.equal('allow');
      });
    });

    describe('when event is chatCleared', () => {

      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'cleared-evt-msg',
          sender: Sender.USER,
          content: 'Existing message',
          renderedHtml: '',
          timestamp: new Date(),
          senderName: 'User',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        el.messages = [msgState];
        el.waitingForAssistant = true;
        el.pendingPermission = {
          requestId: 'perm-clear',
          title: 'Permission',
          description: 'Existing request',
          options: [],
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('cleared-evt-msg', msgState);

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'chatCleared',
            value: { page: 'test-page' },
          },
        });
        await el.updateComplete;
      });

      it('should clear messages', () => {
        expect(el.messages).to.have.length(0);
      });

      it('should clear message lookup state', () => {
        const messagesById = (el as unknown as { messagesById: Map<string, ChatMessageState> }).messagesById;
        expect(messagesById.size).to.equal(0);
      });

      it('should clear waiting state', () => {
        expect(el.waitingForAssistant).to.equal(false);
      });

      it('should clear pending permission', () => {
        expect(el.pendingPermission).to.be.null;
      });
    });

    describe('when event is toolCall with kind and detail', () => {

      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'tc-evt-msg',
          sender: Sender.ASSISTANT,
          content: 'Using tools',
          renderedHtml: '',
          timestamp: new Date(),
          senderName: 'TestPersona',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('tc-evt-msg', msgState);
        el.messages = [msgState];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'toolCall',
            value: {
              messageId: 'tc-evt-msg',
              toolCallId: 'tc-evt-1',
              title: 'Reading page',
              status: 'in_progress',
              kind: 'read',
              detail: '/wiki/SomePage',
            },
          },
        });
        await el.updateComplete;
      });

      it('should add the tool call to the message', () => {
        expect(el.messages[0]!.toolCalls).to.have.length(1);
      });

      it('should carry the kind field', () => {
        expect(el.messages[0]!.toolCalls[0]!.kind).to.equal('read');
      });

      it('should carry the detail field', () => {
        expect(el.messages[0]!.toolCalls[0]!.detail).to.equal('/wiki/SomePage');
      });

      it('should set the status from the event', () => {
        expect(el.messages[0]!.toolCalls[0]!.status).to.equal('in_progress');
      });
    });

    describe('when event is plan', () => {

      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'plan-evt-msg',
          sender: Sender.ASSISTANT,
          content: 'Planning',
          renderedHtml: '',
          timestamp: new Date(),
          senderName: 'TestPersona',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('plan-evt-msg', msgState);
        el.messages = [msgState];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'plan',
            value: {
              messageId: 'plan-evt-msg',
              entries: [
                { content: 'Search wiki', status: 'completed', priority: 'high' },
                { content: 'Read page', status: 'in_progress', priority: 'high' },
                { content: 'Update content', status: 'pending', priority: 'medium' },
              ],
            },
          },
        });
        await el.updateComplete;
      });

      it('should populate the message plan', () => {
        expect(el.messages[0]!.plan).to.have.length(3);
      });

      it('should map content from the plan entries', () => {
        expect(el.messages[0]!.plan[0]!.content).to.equal('Search wiki');
      });

      it('should map status from the plan entries', () => {
        expect(el.messages[0]!.plan[0]!.status).to.equal('completed');
        expect(el.messages[0]!.plan[1]!.status).to.equal('in_progress');
        expect(el.messages[0]!.plan[2]!.status).to.equal('pending');
      });

      it('should map priority from the plan entries', () => {
        expect(el.messages[0]!.plan[0]!.priority).to.equal('high');
        expect(el.messages[0]!.plan[2]!.priority).to.equal('medium');
      });
    });

    describe('when event is memories', () => {
      beforeEach(async () => {
        const msgState: ChatMessageState = {
          id: 'mem-evt-msg',
          sender: Sender.ASSISTANT,
          content: 'Found it',
          renderedHtml: '<p>Found it</p>',
          timestamp: new Date(),
          senderName: 'TestPersona',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('mem-evt-msg', msgState);
        el.messages = [msgState];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'memories',
            value: {
              messageId: 'mem-evt-msg',
              calls: [
                {
                  toolCallId: 'tc-sem-1',
                  toolName: 'api_v1_SearchService_SemanticSearch',
                  query: 'where are batteries',
                  indexReady: true,
                  isError: false,
                  error: '',
                  results: [
                    {
                      rank: 1,
                      identifier: 'household_batteries',
                      title: 'Household Batteries',
                      score: 0.89,
                      chunkText: 'Kitchen junk drawer.',
                      headingPath: ['Storage'],
                      headingSlug: 'storage',
                      chunkOrdinal: 0,
                      chunkCount: 1,
                    },
                  ],
                },
              ],
            },
          },
        });
        await el.updateComplete;
      });

      it('should attach the memories calls to the message', () => {
        expect(el.messages[0]!.memories).to.have.length(1);
        expect(el.messages[0]!.memories[0]!.query).to.equal('where are batteries');
        expect(el.messages[0]!.memories[0]!.indexReady).to.equal(true);
        expect(el.messages[0]!.memories[0]!.results[0]!.chunkText).to.equal('Kitchen junk drawer.');
      });
    });

    describe('when event is memories with zero hits or error', () => {
      beforeEach(async () => {
        const msgZero: ChatMessageState = {
          id: 'mem-zero-msg',
          sender: Sender.ASSISTANT,
          content: 'No hits reply',
          renderedHtml: '<p>No hits reply</p>',
          timestamp: new Date(),
          senderName: 'TestPersona',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 0n,
        };
        const msgErr: ChatMessageState = {
          id: 'mem-err-msg',
          sender: Sender.ASSISTANT,
          content: 'Error fallback reply',
          renderedHtml: '<p>Error fallback reply</p>',
          timestamp: new Date(),
          senderName: 'TestPersona',
          agentDisplayName: '',
          systemEvent: false,
          replyToId: '',
          reactions: [],
          edited: false,
          toolCalls: [],
          plan: [],
          memories: [],
          sequence: 1n,
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('mem-zero-msg', msgZero);
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).messagesById.set('mem-err-msg', msgErr);
        el.messages = [msgZero, msgErr];

        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'memories',
            value: {
              messageId: 'mem-zero-msg',
              calls: [
                {
                  toolCallId: 'harness-memory-zero',
                  toolName: 'harness_semantic_search',
                  query: 'obscure query',
                  indexReady: true,
                  isError: false,
                  error: '',
                  results: [],
                },
              ],
            },
          },
        });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'memories',
            value: {
              messageId: 'mem-err-msg',
              calls: [
                {
                  toolCallId: 'harness-memory-err',
                  toolName: 'harness_semantic_search',
                  query: 'timeout query',
                  isError: true,
                  error: 'deadline_exceeded: semantic search timed out',
                  results: [],
                },
              ],
            },
          },
        });
        await el.updateComplete;
      });

      it('should preserve the zero-hit search call on the message', () => {
        expect(el.messages[0]!.memories).to.have.length(1);
        expect(el.messages[0]!.memories[0]!.query).to.equal('obscure query');
        expect(el.messages[0]!.memories[0]!.results).to.have.length(0);
        expect(el.messages[0]!.memories[0]!.isError).to.equal(false);
      });

      it('should preserve the errored search call on the message', () => {
        expect(el.messages[1]!.memories).to.have.length(1);
        expect(el.messages[1]!.memories[0]!.isError).to.equal(true);
        expect(el.messages[1]!.memories[0]!.error).to.equal('deadline_exceeded: semantic search timed out');
      });
    });

    describe('when event case is undefined', () => {

      it('should not throw', async () => {
        let threw = false;
        try {
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          await (el as any).handleChatEvent({ event: { case: undefined } });
        } catch {
          threw = true;
        }
        expect(threw).to.equal(false);
      });
    });

    describe('when event is agentChanged with a switcher', () => {
      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'agentChanged',
            value: create(ChatAgentChangedSchema, {
              page: 'test-page',
              agentId: 'helper-agent',
              agentDisplayName: 'Helper Agent',
              switchedBy: 'Brendan',
            }),
          },
        });
        await el.updateComplete;
      });

      it('should append a system event message', () => {
        expect(el.messages).to.have.length(1);
      });

      it('should include switcher and agent display name in the message', () => {
        expect(el.messages[0]!.content).to.equal('Brendan switched the agent to Helper Agent');
      });

      it('should mark the message as a system event', () => {
        expect(el.messages[0]!.systemEvent).to.equal(true);
      });

      it('should record the effective agent from the event', () => {
        expect(el.effectiveAgentId).to.equal('helper-agent');
        expect(el.effectiveAgentDisplayName).to.equal('Helper Agent');
      });
    });

    describe('when event is agentChanged without a switcher', () => {
      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).handleChatEvent({
          event: {
            case: 'agentChanged',
            value: create(ChatAgentChangedSchema, {
              page: 'test-page',
              agentId: 'helper-agent',
              agentDisplayName: 'Helper Agent',
              switchedBy: '',
            }),
          },
        });
        await el.updateComplete;
      });

      it('should append a system event message without switcher attribution', () => {
        expect(el.messages).to.have.length(1);
        expect(el.messages[0]!.content).to.equal('Agent switched to Helper Agent');
      });
    });
  });

  describe('handleVisibilityChange()', () => {
    let startStreamSpy: SinonStub;

    beforeEach(() => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
      startStreamSpy = stub(el as any, 'startStream').resolves();
    });

    describe('when document becomes visible and stream is not connected and page is set and panel has been opened', () => {

      beforeEach(() => {
        el.page = 'test-page';
        el.streamState = 'disconnected';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- setting private field for testing
        (el as any)._panelEverOpened = true;
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should call startStream', () => {
        expect(startStreamSpy.callCount).to.equal(1);
      });
    });

    describe('when document becomes visible but panel has never been opened', () => {

      beforeEach(() => {
        el.page = 'test-page';
        el.streamState = 'disconnected';
        // _panelEverOpened is false by default
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should not call startStream', () => {
        expect(startStreamSpy.callCount).to.equal(0);
      });
    });

    describe('when document becomes visible but stream is already connected', () => {

      beforeEach(() => {
        el.page = 'test-page';
        el.streamState = 'connected';
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
      });

      it('should not call startStream', () => {
        expect(startStreamSpy.callCount).to.equal(0);
      });
    });

    describe('when document is hidden', () => {

      beforeEach(() => {
        el.page = 'test-page';
        el.streamState = 'disconnected';
        Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should not call startStream', () => {
        expect(startStreamSpy.callCount).to.equal(0);
      });
    });

    describe('when page is not set', () => {

      beforeEach(() => {
        el.page = '';
        el.streamState = 'disconnected';
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
      });

      it('should not call startStream', () => {
        expect(startStreamSpy.callCount).to.equal(0);
      });
    });

    describe('when document becomes visible, drawer is open, and user has not scrolled', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        el.drawerOpen = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = false;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
        await el.updateComplete;
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.be.greaterThan(0);
      });
    });

    describe('when document becomes visible, drawer is open, and user has scrolled up', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        el.drawerOpen = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
        await el.updateComplete;
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should not scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.equal(0);
      });
    });

    describe('when document becomes visible but drawer is closed', () => {
      let scrollToBottomSpy: SinonSpy;

      beforeEach(async () => {
        el.drawerOpen = false;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private field for testing
        (el as any).userHasScrolled = false;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- spying on private method for testing
        scrollToBottomSpy = spy(el as any, 'scrollToBottom');
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        (el as any).handleVisibilityChange();
        await el.updateComplete;
      });

      afterEach(() => {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
      });

      it('should not scroll to bottom', () => {
        expect(scrollToBottomSpy.callCount).to.equal(0);
      });
    });
  });
});

// Separate describe block for pollChatStatus and sendMessage.
// Does NOT stub pollChatStatus on the prototype so we can test the real implementation.
describe('PageChatPanel pollChatStatus and sendMessage', () => {
  let el: PageChatPanel;
  let localStorageGetItemStub: SinonStub;
  let localStorageSetItemStub: SinonStub;
  let localStorageRemoveItemStub: SinonStub;
  let fetchStubInner: SinonStub;
  let startStreamInnerStub: SinonStub;

  beforeEach(async () => {
    localStorageGetItemStub = stub(localStorage, 'getItem').returns(null);
    localStorageSetItemStub = stub(localStorage, 'setItem');
    localStorageRemoveItemStub = stub(localStorage, 'removeItem');
    fetchStubInner = stub(window, 'fetch').resolves(new Response(new Uint8Array(0), { status: 200 }));
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
    startStreamInnerStub = stub(PageChatPanel.prototype as any, 'startStream').resolves();
    // No page attribute → connectedCallback skips startStream
    el = await fixture(html`<page-chat-panel persona="TestPersona"></page-chat-panel>`);
    // Replace chatClient with a safe mock to prevent real network calls
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
    (el as any).chatClient = {
      getChatStatus: stub().resolves({ connected: false }),
      sendMessage: stub().resolves(),
      subscribeChat: async function*() { /* empty */ },
    };
  });

  afterEach(() => {
    localStorageGetItemStub.restore();
    localStorageSetItemStub.restore();
    localStorageRemoveItemStub.restore();
    fetchStubInner.restore();
    startStreamInnerStub.restore();
    resetForTesting();
  });

  describe('pollChatStatus()', () => {

    describe('when getChatStatus returns connected=true', () => {

      beforeEach(async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          getChatStatus: stub().resolves({
            connected: true,
            effectiveAgentId: 'helper-agent',
            effectiveAgentDisplayName: 'Helper Agent',
          }),
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).pollChatStatus();
        await el.updateComplete;
      });

      it('should set agentConnected to true', () => {
        expect(el.agentConnected).to.equal(true);
      });

      it('should store the effective agent id', () => {
        expect(el.effectiveAgentId).to.equal('helper-agent');
      });

      it('should store the effective agent display name', () => {
        expect(el.effectiveAgentDisplayName).to.equal('Helper Agent');
      });
    });

    describe('when getChatStatus returns connected=false', () => {

      beforeEach(async () => {
        el.agentConnected = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          getChatStatus: stub().resolves({ connected: false }),
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).pollChatStatus();
        await el.updateComplete;
      });

      it('should set agentConnected to false', () => {
        expect(el.agentConnected).to.equal(false);
      });
    });

    describe('when getChatStatus throws', () => {

      beforeEach(async () => {
        el.agentConnected = true;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          getChatStatus: stub().rejects(new Error('network error')),
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).pollChatStatus();
        await el.updateComplete;
      });

      it('should set agentConnected to false', () => {
        expect(el.agentConnected).to.equal(false);
      });
    });

    describe('when agent just connected while panel is open', () => {
      let focusInputSpy: SinonSpy;

      beforeEach(async () => {
        el.agentConnected = false;
        el.drawerOpen = true;
        await el.updateComplete;
        focusInputSpy = spy(el as unknown as { focusInput: () => void }, 'focusInput');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = {
          getChatStatus: stub().resolves({ connected: true }),
        };
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).pollChatStatus();
        await el.updateComplete;
      });

      it('should call focusInput', () => {
        expect(focusInputSpy.called).to.equal(true);
      });
    });
  });

  describe('sendMessage()', () => {

    describe('when composer input is empty', () => {
      let sendMessageStub: SinonStub;

      beforeEach(async () => {
        el.page = 'test-page';
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        sendMessageStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { sendMessage: sendMessageStub };
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = '';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).sendMessage();
      });

      it('should not call chatClient.sendMessage', () => {
        expect(sendMessageStub.callCount).to.equal(0);
      });
    });

    describe('when message is sent successfully', () => {
      let sendMessageStub: SinonStub;

      beforeEach(async () => {
        el.page = 'test-page';
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        sendMessageStub = stub().resolves();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { sendMessage: sendMessageStub };
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'Hello!';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).sendMessage();
        await el.updateComplete;
      });

      it('should call chatClient.sendMessage', () => {
        expect(sendMessageStub.callCount).to.equal(1);
      });

      it('should clear the composer input', () => {
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        expect(composerInput.textContent).to.equal('');
      });
    });

    describe('when sendMessage throws a ConnectError Unavailable', () => {

      beforeEach(async () => {
        el.page = 'test-page';
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        const connectError = new ConnectError('service unavailable', Code.Unavailable);
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { sendMessage: stub().rejects(connectError) };
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'Hello!';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).sendMessage();
        await el.updateComplete;
      });

      it('should not set the error (queues for retry instead)', () => {
        expect(el.error).to.not.exist;
      });

      it('should queue the message as pendingMessage', () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private property for testing
        expect((el as any).pendingMessage).to.equal('Hello!');
      });

      it('should reset waitingForAssistant', () => {
        expect(el.waitingForAssistant).to.equal(false);
      });
    });

    describe('when sendMessage throws a generic Error', () => {

      beforeEach(async () => {
        el.page = 'test-page';
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
        (el as any).chatClient = { sendMessage: stub().rejects(new Error('generic network error')) };
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.textContent = 'Hello!';
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).sendMessage();
        await el.updateComplete;
      });

      it('should set error with the original message', () => {
        expect(el.error).to.not.be.null;
        expect(el.error!.message).to.equal('generic network error');
      });

      it('should reset waitingForAssistant', () => {
        expect(el.waitingForAssistant).to.equal(false);
      });
    });
  });
});

// "Make an app out of this page" suggestion chip (issue #1272 criterion 7's UI
// nudge): clicking the chip sends an unambiguous artifact-app ask — naming THIS
// page — through the same send path the textarea uses.
describe('PageChatPanel make-app suggestion chip', () => {
  let el: PageChatPanel;

  beforeEach(async () => {
    el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
    (el as any).chatClient = {
      sendMessage: stub().resolves(),
      getChatStatus: stub().resolves({ connected: true }),
      subscribeChat: async function*() { /* empty */ },
    };
    await el.updateComplete;
  });

  describe('when the chip is clicked', () => {
    beforeEach(async () => {
      const chip = el.shadowRoot!.querySelector('.suggestion-chip') as HTMLElement;
      chip.click();
      await el.updateComplete;
      await new Promise((resolve) => setTimeout(resolve, 10));
    });

    it('should render the clarified label', () => {
      const chip = el.shadowRoot!.querySelector('.suggestion-chip') as HTMLElement;
      expect(chip.textContent!.trim()).to.equal('Make an app out of this page');
    });

    it('should send the attached-app ask naming this page via the normal send path', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- reading private chatClient for assertion
      const client = (el as any).chatClient;
      expect(client.sendMessage.callCount).to.equal(1);
      const request = client.sendMessage.firstCall.args[0];
      expect(request.page).to.equal('test-page');
      expect(request.content).to.contain('Make an app for this page');
      expect(request.content).to.contain('test-page');
      expect(request.content).to.contain('attach');
    });
  });
});

describe('PageChatPanel attachment handling', () => {
  let el: PageChatPanel;
  let fetchStubAttach: SinonStub;
  let startStreamStubAttach: SinonStub;
  let pollChatStatusStubAttach: SinonStub;
  let createObjectURLStub: SinonStub;
  let revokeObjectURLStub: SinonStub;

  beforeEach(async () => {
    fetchStubAttach = stub(window, 'fetch');
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    startStreamStubAttach = stub(PageChatPanel.prototype as any, 'startStream').resolves();
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    pollChatStatusStubAttach = stub(PageChatPanel.prototype as any, 'pollChatStatus').resolves();
    createObjectURLStub = stub(URL, 'createObjectURL').returns('blob:fake-preview');
    revokeObjectURLStub = stub(URL, 'revokeObjectURL');

    el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    el.agentConnected = true;
    el.drawerOpen = true;
    await el.updateComplete;
  });

  afterEach(() => {
    fetchStubAttach.restore();
    startStreamStubAttach.restore();
    pollChatStatusStubAttach.restore();
    createObjectURLStub.restore();
    revokeObjectURLStub.restore();
    resetForTesting();
  });

  describe('when the attach (+) button is clicked', () => {
    beforeEach(async () => {
      const attachButton = el.shadowRoot!.querySelector('.attach-button') as HTMLElement;
      attachButton.click();
      await el.updateComplete;
    });

    it('should open the attach menu', () => {
      const menu = el.shadowRoot!.querySelector('.attach-menu');
      expect(menu).to.exist;
    });

    describe('when clicked again', () => {
      beforeEach(async () => {
        const attachButton = el.shadowRoot!.querySelector('.attach-button') as HTMLElement;
        attachButton.click();
        await el.updateComplete;
      });

      it('should close the attach menu', () => {
        const menu = el.shadowRoot!.querySelector('.attach-menu');
        expect(menu).to.not.exist;
      });
    });
  });

  describe('when _closeAttachMenu is called while menu is open', () => {
    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for test setup
      (el as any)._attachMenuOpen = true;
      await el.updateComplete;
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      (el as any)._closeAttachMenu();
      await el.updateComplete;
    });

    it('should close the menu', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._attachMenuOpen).to.equal(false);
    });

    it('should remove the attach-menu element from DOM', () => {
      const menu = el.shadowRoot!.querySelector('.attach-menu');
      expect(menu).to.not.exist;
    });
  });

  describe('when a file is dragged over the input area', () => {
    beforeEach(async () => {
      const inputArea = el.shadowRoot!.querySelector('.composer')!;
      const event = new DragEvent('dragover', { bubbles: true, cancelable: true });
      inputArea.dispatchEvent(event);
      await el.updateComplete;
    });

    it('should apply drag-over class to input area', () => {
      const inputArea = el.shadowRoot!.querySelector('.composer')!;
      expect(inputArea.classList.contains('drag-over')).to.equal(true);
    });
  });

  describe('when dragleave fires from outside the input area', () => {
    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for test setup
      (el as any)._dragOver = true;
      await el.updateComplete;
      const inputArea = el.shadowRoot!.querySelector('.composer')!;
      // relatedTarget=null means leaving the component entirely
      const event = new DragEvent('dragleave', { bubbles: true, cancelable: true });
      inputArea.dispatchEvent(event);
      await el.updateComplete;
    });

    it('should remove drag-over class', () => {
      const inputArea = el.shadowRoot!.querySelector('.composer')!;
      expect(inputArea.classList.contains('drag-over')).to.equal(false);
    });
  });

  describe('when _uploadFiles succeeds', () => {
    beforeEach(async () => {
      fetchStubAttach.resolves(
        new Response(
          JSON.stringify({
            id: 'attach-1',
            url: '/api/chat-attachments/attach-1',
            filename: 'photo.png',
            mimeType: 'image/png',
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        ),
      );
      const file = new File(['data'], 'photo.png', { type: 'image/png' });
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      await (el as any)._uploadFiles([file]);
      await el.updateComplete;
    });

    it('should add the attachment to _pendingAttachments', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._pendingAttachments).to.have.length(1);
    });

    it('should store the correct filename', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._pendingAttachments[0].filename).to.equal('photo.png');
    });

    it('should clear _attachUploadError', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._attachUploadError).to.be.null;
    });

    it('should render an attachment chip', async () => {
      const chip = el.shadowRoot!.querySelector('.attachment-chip');
      expect(chip).to.exist;
    });
  });

  describe('when _uploadFiles encounters an error', () => {
    beforeEach(async () => {
      fetchStubAttach.resolves(new Response('', { status: 500, statusText: 'Internal Server Error' }));
      const file = new File(['data'], 'bad.png', { type: 'image/png' });
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      await (el as any)._uploadFiles([file]);
      await el.updateComplete;
    });

    it('should set _attachUploadError', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._attachUploadError).to.not.be.null;
    });

    it('should not add any attachments', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._pendingAttachments).to.have.length(0);
    });
  });

  describe('when _removeAttachment is called', () => {
    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for test setup
      (el as any)._pendingAttachments = [
        { id: '1', url: '/api/chat-attachments/1', filename: 'a.png', mimeType: 'image/png', previewUrl: 'blob:1' },
        { id: '2', url: '/api/chat-attachments/2', filename: 'b.png', mimeType: 'image/png', previewUrl: 'blob:2' },
      ];
      await el.updateComplete;
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      (el as any)._removeAttachment(0);
      await el.updateComplete;
    });

    it('should remove the attachment at the given index', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      const remaining = (el as any)._pendingAttachments as Array<{ id: string }>;
      expect(remaining).to.have.length(1);
      expect(remaining[0]!.id).to.equal('2');
    });

    it('should revoke the preview URL of the removed attachment', () => {
      expect(revokeObjectURLStub.calledWith('blob:1')).to.equal(true);
    });
  });

  describe('when a paste event with a file is dispatched on the textarea', () => {
    let uploadFilesStub: SinonStub;

    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
      uploadFilesStub = stub(el as any, '_uploadFiles').resolves();
      const mockEvent = {
        clipboardData: {
          items: [
            { kind: 'file', getAsFile: () => new File(['data'], 'pasted.png', { type: 'image/png' }) },
          ],
        },
        preventDefault: stub(),
      };
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      (el as any)._handlePaste(mockEvent);
      await el.updateComplete;
    });

    afterEach(() => {
      uploadFilesStub.restore();
    });

    it('should call _uploadFiles with the pasted file', () => {
      expect(uploadFilesStub.calledOnce).to.equal(true);
    });
  });

  describe('when a paste event without files is dispatched', () => {
    let uploadFilesStub: SinonStub;

    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
      uploadFilesStub = stub(el as any, '_uploadFiles').resolves();
      const mockEvent = {
        clipboardData: {
          items: [{ kind: 'string', getAsFile: () => null }],
        },
        preventDefault: stub(),
      };
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      (el as any)._handlePaste(mockEvent);
      await el.updateComplete;
    });

    afterEach(() => {
      uploadFilesStub.restore();
    });

    it('should not call _uploadFiles', () => {
      expect(uploadFilesStub.called).to.equal(false);
    });
  });

  describe('when a drop event with files is dispatched', () => {
    let uploadFilesStub: SinonStub;

    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
      uploadFilesStub = stub(el as any, '_uploadFiles').resolves();
      const file = new File(['data'], 'dropped.png', { type: 'image/png' });
      const dt = new DataTransfer();
      dt.items.add(file);
      const inputArea = el.shadowRoot!.querySelector('.composer')!;
      const event = new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt });
      inputArea.dispatchEvent(event);
      await el.updateComplete;
    });

    afterEach(() => {
      uploadFilesStub.restore();
    });

    it('should call _uploadFiles', () => {
      expect(uploadFilesStub.calledOnce).to.equal(true);
    });

    it('should clear _dragOver state', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._dragOver).to.equal(false);
    });
  });

  describe('when sendMessage is called with pending attachments', () => {
    let sendMessageStub: SinonStub;

    beforeEach(async () => {
      sendMessageStub = stub().resolves();
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
      (el as any).chatClient = { sendMessage: sendMessageStub };
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for test setup
      (el as any)._pendingAttachments = [
        { id: '1', url: '/api/chat-attachments/1', filename: 'photo.png', mimeType: 'image/png', previewUrl: 'blob:1' },
      ];
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'Here is a file';
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      await (el as any).sendMessage();
      await el.updateComplete;
    });

    it('should include the attachment markdown in the message content', () => {
      expect(sendMessageStub.calledOnce).to.equal(true);
      const request = sendMessageStub.firstCall.args[0] as { content: string };
      expect(request.content).to.contain('![photo.png](/api/chat-attachments/1)');
    });

    it('should clear _pendingAttachments after send', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._pendingAttachments).to.have.length(0);
    });
  });
});
// ISSUE #1349: Claude-style composer — send button visible only when the
// draft has text or attachments; chips render inside the composer; plus
// button has no boxed border.
describe('PageChatPanel composer (issue #1349)', () => {
  let el: PageChatPanel;

  beforeEach(async () => {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    startStreamStub = stub(PageChatPanel.prototype as any, 'startStream').resolves();
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    pollChatStatusStub = stub(PageChatPanel.prototype as any, 'pollChatStatus').resolves();
    fetchStub = stub(window, 'fetch').resolves(new Response('{}', { status: 200 }));

    el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    el.agentConnected = true;
    el.agentStarting = false;
    el.drawerOpen = true;
    await el.updateComplete;
  });

  afterEach(() => {
    fetchStub.restore();
    startStreamStub.restore();
    pollChatStatusStub.restore();
    resetForTesting();
  });

  describe('when the composer is empty', () => {
    beforeEach(async () => {
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = '';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
    });

    it('should track private _hasDraftText as false', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._hasDraftText).to.equal(false);
    });

    it('should NOT render the send button (absent from DOM)', () => {
      expect(el.shadowRoot!.querySelector('.send-button')).to.not.exist;
    });
  });

  describe('when the draft has text only (via @input)', () => {
    beforeEach(async () => {
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'Hello!';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
    });

    it('should track private _hasDraftText as true', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._hasDraftText).to.equal(true);
    });

    it('should render the send button', () => {
      const btn = el.shadowRoot!.querySelector('.send-button');
      expect(btn).to.exist;
    });
  });

  describe('when draft has attachments only and chips inside composer (issue #1349)', () => {
    beforeEach(async () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for test setup
      (el as any)._pendingAttachments = [
        { id: '1', url: '/api/chat-attachments/1', filename: 'photo.png', mimeType: 'image/png', previewUrl: 'blob:1' },
      ];
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = '';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
    });

    it('should render the send button (attachments drive draft presence)', () => {
      const btn = el.shadowRoot!.querySelector('.send-button');
      expect(btn).to.exist;
    });

    it('should render the attachment chips inside .composer', () => {
      const composer = el.shadowRoot!.querySelector('.composer')!;
      expect(composer.querySelector('.attachment-chips')).to.exist;
    });

    it('should render chips with 20px thumbnails', () => {
      const composer = el.shadowRoot!.querySelector('.composer')!;
      const img = composer.querySelector('.attachment-chip img') as HTMLImageElement;
      expect(img).to.exist;
      expect(getComputedStyle(img).width).to.equal('20px');
      expect(getComputedStyle(img).height).to.equal('20px');
    });
  });

  describe('when attach button renders with no boxed border (issue #1349 subtle plus styling)', () => {
    it('should have border:none on .attach-button', () => {
      const attachBtn = el.shadowRoot!.querySelector('.attach-button') as HTMLElement;
      expect(attachBtn).to.exist;
      expect(getComputedStyle(attachBtn).borderStyle).to.equal('none');
    });
  });

  describe('when the plus opens the attach menu from the composer (issue #1349)', () => {
    beforeEach(async () => {
      const attachBtn = el.shadowRoot!.querySelector('.attach-button') as HTMLElement;
      attachBtn.click();
      await el.updateComplete;
    });

    it('should open the attach menu inside .composer', () => {
      const composer = el.shadowRoot!.querySelector('.composer')!;
      expect(composer.querySelector('.attach-menu')).to.exist;
    });
  });

  describe('when sendMessage clears draft text (issue #1349: _hasDraftText reset)', () => {
    let sendMessageStub: SinonStub;

    beforeEach(async () => {
      el.page = 'test-page';
      sendMessageStub = stub().resolves();
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- replacing private chatClient for testing
      (el as any).chatClient = { sendMessage: sendMessageStub };
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'Hello!';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
      await (el as any).sendMessage();
      await el.updateComplete;
    });

    it('should reset _hasDraftText to false after send', () => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for assertion
      expect((el as any)._hasDraftText).to.equal(false);
    });

    it('should clear the send button from DOM after send', () => {
      expect(el.shadowRoot!.querySelector('.send-button')).to.not.exist;
    });
  });

  describe('when the draft has text (issue #1349 arrow-up path)', () => {
    beforeEach(async () => {
      const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
      composerInput.textContent = 'Hello!';
      composerInput.dispatchEvent(new Event('input'));
      await el.updateComplete;
    });

    it('should render a send button with aria-label "Send message" and an arrow-up icon', () => {
      const btn = el.shadowRoot!.querySelector('.send-button') as HTMLElement;
      expect(btn.getAttribute('aria-label')).to.equal('Send message');
      const icon = btn.querySelector('i');
      expect(icon).to.exist;
      expect(icon!.className).to.include('fa-arrow-up');
    });

    it('should render round send button (border-radius 50%)', () => {
      const btn = el.shadowRoot!.querySelector('.send-button') as HTMLElement;
      expect(getComputedStyle(btn).borderRadius).to.equal('50%');
    });

    it('should render composer with 12px rounded border', () => {
      const composer = el.shadowRoot!.querySelector('.composer') as HTMLElement;
      expect(getComputedStyle(composer).borderRadius).to.equal('12px');
    });
  });
});

interface FakeVisualViewport extends EventTarget {
  height: number;
  offsetTop: number;
}

function createFakeVisualViewport(height: number, offsetTop: number): FakeVisualViewport {
  const viewport = new EventTarget() as FakeVisualViewport;
  viewport.height = height;
  viewport.offsetTop = offsetTop;
  return viewport;
}

// Resolves on the next painted frame — the frame the component's coalescing
// handler runs in after a burst of visual-viewport events.
async function nextFrame(): Promise<void> {
  await new Promise(requestAnimationFrame);
}

function restoreWindowProperty(
  name: 'visualViewport' | 'innerHeight',
  descriptor: PropertyDescriptor | undefined,
): void {
  if (descriptor) {
    Object.defineProperty(window, name, descriptor);
    return;
  }
  Reflect.deleteProperty(window, name);
}

describe('PageChatPanel visual viewport sizing (issue #1445)', () => {
  let el: PageChatPanel;
  let panel: HTMLElement;
  let viewport: FakeVisualViewport;
  let addViewportListenerSpy: SinonSpy;
  let removeViewportListenerSpy: SinonSpy;
  let visualViewportDescriptor: PropertyDescriptor | undefined;
  let innerHeightDescriptor: PropertyDescriptor | undefined;

  beforeEach(async () => {
    localStorageStub = {
      getItem: stub(localStorage, 'getItem').returns(null),
      setItem: stub(localStorage, 'setItem'),
      removeItem: stub(localStorage, 'removeItem'),
    };
    fetchStub = stub(window, 'fetch').resolves(new Response(new Uint8Array(0), { status: 200 }));
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    startStreamStub = stub(PageChatPanel.prototype as any, 'startStream').resolves();
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private methods for testing
    pollChatStatusStub = stub(PageChatPanel.prototype as any, 'pollChatStatus').resolves();

    viewport = createFakeVisualViewport(800, 0);
    visualViewportDescriptor = Object.getOwnPropertyDescriptor(window, 'visualViewport');
    innerHeightDescriptor = Object.getOwnPropertyDescriptor(window, 'innerHeight');
    Object.defineProperty(window, 'visualViewport', { configurable: true, get: () => viewport });
    Object.defineProperty(window, 'innerHeight', { configurable: true, get: () => 800 });
    addViewportListenerSpy = spy(viewport, 'addEventListener');
    removeViewportListenerSpy = spy(viewport, 'removeEventListener');

    el = await fixture(html`<page-chat-panel page="test-page" persona="TestPersona"></page-chat-panel>`);
    el.agentConnected = true;
    await el.updateComplete;
    panel = el.shadowRoot!.querySelector<HTMLElement>('.panel')!;
  });

  afterEach(() => {
    el.remove();
    restoreWindowProperty('visualViewport', visualViewportDescriptor);
    restoreWindowProperty('innerHeight', innerHeightDescriptor);
    localStorageStub.getItem.restore();
    localStorageStub.setItem.restore();
    localStorageStub.removeItem.restore();
    fetchStub.restore();
    startStreamStub.restore();
    pollChatStatusStub.restore();
    resetForTesting();
  });

  // Assertions below compare primitives only: a failing chai assertion whose
  // actual/expected values are live functions or elements wedges the WTR run.
  describe('when the component is connected', () => {
    let resizeHandlerCount: number;
    let scrollHandlerCount: number;
    let handlersMatch: boolean;

    beforeEach(() => {
      const calls = addViewportListenerSpy.getCalls();
      const resizeHandlers = calls
        .filter((call) => call.args[0] === 'resize')
        .map((call) => call.args[1] as unknown);
      const scrollHandlers = calls
        .filter((call) => call.args[0] === 'scroll')
        .map((call) => call.args[1] as unknown);
      resizeHandlerCount = resizeHandlers.length;
      scrollHandlerCount = scrollHandlers.length;
      handlersMatch = scrollHandlers.length === 1 && scrollHandlers[0] === resizeHandlers[0];
    });

    it('should listen for visual viewport resize events', () => {
      expect(resizeHandlerCount).to.equal(1);
    });

    it('should listen for visual viewport scroll events (offsetTop changes arrive as scroll)', () => {
      expect(scrollHandlerCount).to.equal(1);
    });

    it('should use a single handler for both events so bursts coalesce', () => {
      expect(handlersMatch).to.equal(true);
    });
  });

  describe('when the component is disconnected', () => {
    let removedEventTypes: string[];

    beforeEach(() => {
      el.remove();
      removedEventTypes = removeViewportListenerSpy.getCalls().map((call) => String(call.args[0]));
    });

    it('should remove the resize listener', () => {
      expect(removedEventTypes).to.include('resize');
    });

    it('should remove the scroll listener', () => {
      expect(removedEventTypes).to.include('scroll');
    });
  });

  describe('when the keyboard opens and the composer is scrolled into view', () => {
    beforeEach(async () => {
      el.openDrawer();
      await el.updateComplete;
      // Keyboard animation: the height shrinks while offsetTop is still 0, then
      // the browser scrolls the focused composer into view. That offset change
      // is delivered as a visual-viewport `scroll`, not `resize`.
      viewport.height = 600;
      viewport.dispatchEvent(new Event('resize'));
      viewport.height = 450;
      viewport.dispatchEvent(new Event('resize'));
      viewport.offsetTop = 350;
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should size the panel to the settled visual viewport height', () => {
      expect(panel.style.height).to.equal('450px');
    });

    it('should offset the panel to the settled visual viewport offsetTop', () => {
      expect(panel.style.top).to.equal('350px');
    });
  });

  describe('when only offsetTop changes while the keyboard is open', () => {
    beforeEach(async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      viewport.height = 450;
      viewport.dispatchEvent(new Event('resize'));
      await nextFrame();
      viewport.offsetTop = 120;
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should apply the new inline top', () => {
      expect(panel.style.top).to.equal('120px');
    });

    it('should keep the inline height', () => {
      expect(panel.style.height).to.equal('450px');
    });
  });

  describe('when offsetTop returns to 0 while the keyboard is still open', () => {
    beforeEach(async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      viewport.height = 450;
      viewport.offsetTop = 200;
      viewport.dispatchEvent(new Event('resize'));
      await nextFrame();
      viewport.offsetTop = 0;
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should clear the stale inline top', () => {
      expect(panel.style.top).to.equal('');
    });

    it('should keep the inline height for the open keyboard', () => {
      expect(panel.style.height).to.equal('450px');
    });
  });

  describe('when the keyboard animation delivers a burst of events in one frame', () => {
    let resizePanelSpy: SinonSpy;

    beforeEach(async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      resizePanelSpy = spy(el as unknown as { resizePanel: () => void }, 'resizePanel');
      viewport.height = 700;
      viewport.dispatchEvent(new Event('resize'));
      viewport.height = 600;
      viewport.offsetTop = 100;
      viewport.dispatchEvent(new Event('resize'));
      viewport.height = 450;
      viewport.offsetTop = 250;
      viewport.dispatchEvent(new Event('resize'));
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should run a single sizing pass for the frame', () => {
      expect(resizePanelSpy.callCount).to.equal(1);
    });

    it('should size the panel from the settled final-frame values', () => {
      expect(panel.style.height).to.equal('450px');
      expect(panel.style.top).to.equal('250px');
    });
  });

  describe('when the keyboard opens on the first open of the drawer', () => {
    beforeEach(async () => {
      el.openDrawer();
      await el.updateComplete;
      viewport.height = 600;
      viewport.dispatchEvent(new Event('resize'));
      viewport.height = 450;
      viewport.dispatchEvent(new Event('resize'));
      viewport.offsetTop = 300;
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should focus the composer', () => {
      expect(el.shadowRoot!.activeElement).to.equal(el.shadowRoot!.querySelector('.composer-input'));
    });

    it('should land on the settled viewport height', () => {
      expect(panel.style.height).to.equal('450px');
    });

    it('should land on the settled viewport offsetTop', () => {
      expect(panel.style.top).to.equal('300px');
    });
  });

  describe('when the keyboard closes after having been open', () => {
    beforeEach(async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      viewport.height = 450;
      viewport.offsetTop = 200;
      viewport.dispatchEvent(new Event('resize'));
      await nextFrame();
      viewport.height = 800;
      viewport.offsetTop = 0;
      viewport.dispatchEvent(new Event('resize'));
      await nextFrame();
    });

    it('should remove the inline height', () => {
      expect(panel.style.height).to.equal('');
    });

    it('should remove the inline top', () => {
      expect(panel.style.top).to.equal('');
    });
  });

  describe('when the viewport matches the window (desktop)', () => {
    beforeEach(async () => {
      el.drawerOpen = true;
      await el.updateComplete;
      viewport.dispatchEvent(new Event('resize'));
      viewport.dispatchEvent(new Event('scroll'));
      await nextFrame();
    });

    it('should leave sizing to CSS (no inline height)', () => {
      expect(panel.style.height).to.equal('');
    });

    it('should leave positioning to CSS (no inline top)', () => {
      expect(panel.style.top).to.equal('');
    });
  });

  describe('AG-UI rich chat panel features', () => {
    let el: PageChatPanel;

    beforeEach(async () => {
      localStorageStub.getItem.returns(null);
      el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
      el.agentConnected = true;
      el.drawerOpen = true;
      await el.updateComplete;
    });

    describe('when agent state is populated', () => {
      beforeEach(async () => {
        el.agentState = {
          lastConversationSummary: 'Discussed deployment plan',
          userGoals: ['Ship v3.170.0'],
          pendingItems: ['Verify E2E'],
          keyContext: 'Production uses Tailscale',
        };
        await el.updateComplete;
      });

      it('should show the State toggle button in the header', () => {
        const btn = el.shadowRoot!.querySelector('.context-toggle-button');
        expect(btn).to.exist;
      });

      it('should hide the state drawer before clicking', () => {
        expect(el.shadowRoot!.querySelector('.agent-state-drawer')).to.not.exist;
      });

      describe('when the State toggle button is clicked', () => {
        beforeEach(async () => {
          const btn = el.shadowRoot!.querySelector<HTMLButtonElement>('.context-toggle-button')!;
          btn.click();
          await el.updateComplete;
        });

        it('should reveal the agent state drawer', () => {
          expect(el.shadowRoot!.querySelector('.agent-state-drawer')).to.exist;
        });

        it('should render user goals in the drawer', () => {
          const drawer = el.shadowRoot!.querySelector('.agent-state-drawer')!;
          expect(drawer.textContent).to.contain('Ship v3.170.0');
        });

        it('should render pending items in the drawer', () => {
          const drawer = el.shadowRoot!.querySelector('.agent-state-drawer')!;
          expect(drawer.textContent).to.contain('Verify E2E');
        });

        it('should render the conversation summary in the drawer', () => {
          const drawer = el.shadowRoot!.querySelector('.agent-state-drawer')!;
          expect(drawer.textContent).to.contain('Discussed deployment plan');
        });
      });
    });

    describe('when a turn ends as cancelled', () => {
      beforeEach(async () => {
        el.turnActive = false;
        el.lastTurnOutcome = 'cancelled';
        await el.updateComplete;
      });

      it('should display the cancelled run outcome banner', () => {
        const banner = el.shadowRoot!.querySelector('.run-outcome-banner.cancelled');
        expect(banner).to.exist;
        expect(banner!.textContent).to.contain('Run cancelled');
      });

      describe('when the dismiss button is clicked', () => {
        beforeEach(async () => {
          const dismiss = el.shadowRoot!.querySelector<HTMLButtonElement>('.run-outcome-dismiss')!;
          dismiss.click();
          await el.updateComplete;
        });

        it('should hide the run outcome banner', () => {
          expect(el.shadowRoot!.querySelector('.run-outcome-banner')).to.not.exist;
        });
      });
    });

    describe('when a turn ends with an error', () => {
      beforeEach(async () => {
        el.turnActive = false;
        el.lastTurnOutcome = 'error';
        await el.updateComplete;
      });

      it('should display the error run outcome banner', () => {
        const banner = el.shadowRoot!.querySelector('.run-outcome-banner.error');
        expect(banner).to.exist;
        expect(banner!.textContent).to.contain('Run ended with an error');
      });
    });
  });

  describe('image paste support (Linux & Android Chrome)', () => {
    describe('extractClipboardFiles', () => {
      describe('when clipboardData only populates files (not items)', () => {
        let extracted: File[];

        beforeEach(() => {
          const img = new File(['png'], 'from-files.png', { type: 'image/png' });
          const fakeDt = {
            items: [] as unknown as DataTransferItemList,
            files: [img] as unknown as FileList,
          } as DataTransfer;
          extracted = extractClipboardFiles(fakeDt);
        });

        it('should fall back to clipboardData.files', () => {
          expect(extracted).to.have.lengthOf(1);
          expect(extracted[0]!.name).to.equal('from-files.png');
        });
      });

      describe('when clipboardData is null', () => {
        let extracted: File[];

        beforeEach(() => {
          extracted = extractClipboardFiles(null);
        });

        it('should return an empty array', () => {
          expect(extracted).to.deep.equal([]);
        });
      });
    });

    describe('dataUrlToFile', () => {
      describe('when given a valid base64 PNG data URL', () => {
        let file: File | null;

        beforeEach(() => {
          file = dataUrlToFile('data:image/png;base64,iVBORw0KGgo=');
        });

        it('should decode into a File with image/png MIME type', () => {
          expect(file).to.be.instanceOf(File);
          expect(file!.type).to.equal('image/png');
          expect(file!.size).to.be.greaterThan(0);
        });
      });

      describe('when given a non-image URL', () => {
        let file: File | null;

        beforeEach(() => {
          file = dataUrlToFile('https://example.com/photo.png');
        });

        it('should return null', () => {
          expect(file).to.equal(null);
        });
      });
    });

    describe('when an Android IME delivers an image via beforeinput', () => {
      let el: PageChatPanel;
      let uploadFilesStub: SinonStub;
      let preventDefaultSpy: SinonSpy;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
        uploadFilesStub = stub(el as any, '_uploadFiles').resolves();

        const dt = new DataTransfer();
        dt.items.add(new File(['img'], '', { type: 'image/png' }));
        const inputEvent = new InputEvent('beforeinput', {
          inputType: 'insertFromPaste',
          dataTransfer: dt,
          cancelable: true,
          bubbles: true,
        });
        preventDefaultSpy = spy(inputEvent, 'preventDefault');
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        composerInput.dispatchEvent(inputEvent);
        await el.updateComplete;
      });

      afterEach(() => {
        uploadFilesStub.restore();
      });

      it('should prevent default insertion', () => {
        expect(preventDefaultSpy.calledOnce).to.equal(true);
      });

      it('should upload the image file', () => {
        expect(uploadFilesStub.calledOnce).to.equal(true);
      });
    });

    describe('when an IME injects a data-URI <img> node directly into the composer', () => {
      let el: PageChatPanel;
      let uploadFilesStub: SinonStub;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
        uploadFilesStub = stub(el as any, '_uploadFiles').resolves();

        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        const img = document.createElement('img');
        img.src = 'data:image/png;base64,iVBORw0KGgo=';
        composerInput.appendChild(img);
        composerInput.dispatchEvent(new Event('input'));
        await el.updateComplete;
      });

      afterEach(() => {
        uploadFilesStub.restore();
      });

      it('should remove the inline <img> element from the composer', () => {
        const composerInput = el.shadowRoot!.querySelector<HTMLElement>('.composer-input')!;
        expect(composerInput.querySelector('img')).to.not.exist;
      });

      it('should upload the extracted image file', () => {
        expect(uploadFilesStub.calledOnce).to.equal(true);
      });
    });

    describe('when pasting an image anywhere in the open chat panel', () => {
      let el: PageChatPanel;
      let uploadFilesStub: SinonStub;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
        uploadFilesStub = stub(el as any, '_uploadFiles').resolves();

        const dt = new DataTransfer();
        dt.items.add(new File(['img'], 'panel-paste.png', { type: 'image/png' }));
        const panel = el.shadowRoot!.querySelector<HTMLElement>('.panel')!;
        panel.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: dt }));
        await el.updateComplete;
      });

      afterEach(() => {
        uploadFilesStub.restore();
      });

      it('should upload the pasted image', () => {
        expect(uploadFilesStub.calledOnce).to.equal(true);
      });
    });

    describe('when pasting clipboard HTML containing a data:image URL', () => {
      let el: PageChatPanel;
      let uploadFilesStub: SinonStub;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
        el.agentConnected = true;
        el.drawerOpen = true;
        await el.updateComplete;
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private method for testing
        uploadFilesStub = stub(el as any, '_uploadFiles').resolves();

        const dt = new DataTransfer();
        dt.setData('text/html', '<p><img src="data:image/png;base64,iVBORw0KGgo=" alt="shot"></p>');
        const panel = el.shadowRoot!.querySelector<HTMLElement>('.panel')!;
        panel.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: dt }));
        await el.updateComplete;
      });

      afterEach(() => {
        uploadFilesStub.restore();
      });

      it('should extract and upload the inline data-URL image without HTML parsing', () => {
        expect(uploadFilesStub.calledOnce).to.equal(true);
        const uploaded = uploadFilesStub.firstCall.args[0] as File[];
        expect(uploaded).to.have.lengthOf(1);
        expect(uploaded[0]?.type).to.equal('image/png');
      });
    });

    describe('tool call buffering and replay preservation', () => {
      let el: PageChatPanel;

      beforeEach(async () => {
        localStorageStub.getItem.returns(null);
        el = await fixture(html`<page-chat-panel page="test-page" persona="Assistant"></page-chat-panel>`);
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- stubbing private markdownRenderer for testing
        (el as any).markdownRenderer = { renderMarkdown: stub().resolves('<p>Done</p>') };

        // Tool call, plan, & memories arrive before addMessage finishes inserting msg-race
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
        await (el as any).updateToolCall('msg-race', 'tc-1', 'GetFrontmatter', 'in_progress', 'read', 'pantry_inventory');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
        (el as any).updatePlan('msg-race', [{ content: 'Check inventory', status: 'in_progress', priority: 'high' }]);
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
        (el as any).updateMemories('msg-race', [{
          toolCallId: 'tc-sem-race',
          toolName: 'api_v1_SearchService_SemanticSearch',
          query: 'pantry items',
          indexReady: true,
          isError: false,
          error: '',
          results: [{
            rank: 1,
            identifier: 'pantry_inventory',
            title: 'Pantry Inventory',
            score: 0.92,
            chunkText: 'Pasta is on shelf 2.',
            headingPath: ['Pantry'],
            headingSlug: 'pantry',
            chunkOrdinal: 0,
            chunkCount: 1,
          }],
        }]);

        const msg = create(ChatMessageSchema, {
          id: 'msg-race',
          sender: Sender.ASSISTANT,
          content: '\u200B',
          sequence: 1n,
        });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).addMessage(msg);

        // Simulate duplicate/replay NewMessage arriving later
        const replayed = create(ChatMessageSchema, {
          id: 'msg-race',
          sender: Sender.ASSISTANT,
          content: 'Done',
          sequence: 1n,
        });
        // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
        await (el as any).addMessage(replayed);
        await el.updateComplete;
      });

      it('should attach buffered tool calls and preserve them across duplicate message replays', () => {
        expect(el.messages).to.have.lengthOf(1);
        expect(el.messages[0]?.toolCalls).to.have.lengthOf(1);
        expect(el.messages[0]?.toolCalls[0]?.title).to.equal('GetFrontmatter');
      });

      it('should attach buffered plan entries and preserve them across duplicate message replays', () => {
        expect(el.messages[0]?.plan).to.have.lengthOf(1);
        expect(el.messages[0]?.plan[0]?.content).to.equal('Check inventory');
      });

      it('should attach buffered memories and preserve them across duplicate message replays', () => {
        expect(el.messages[0]?.memories).to.have.lengthOf(1);
        expect(el.messages[0]?.memories[0]?.query).to.equal('pantry items');
        expect(el.messages[0]?.memories[0]?.results[0]?.chunkText).to.equal('Pasta is on shelf 2.');
      });

      describe('when clearVisibleChat or page navigation occurs with buffered memories', () => {
        let pendingSizeAfterClear: number;
        let pendingSizeAfterPageChange: number;

        beforeEach(async () => {
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- accessing private state for testing
          const pendingMap = (el as any).pendingMemoriesByMsgId as Map<string, unknown[]>;
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
          (el as any).updateMemories('msg-unattached', [{
            toolCallId: 'tc-pending',
            toolName: 'api_v1_SearchService_SemanticSearch',
            query: 'pending',
            isError: false,
            error: '',
            results: [],
          }]);
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          (el as any).clearVisibleChat();
          pendingSizeAfterClear = pendingMap.size;

          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          (el as any).updateMemories('msg-unattached-2', [{
            toolCallId: 'tc-pending-2',
            toolName: 'api_v1_SearchService_SemanticSearch',
            query: 'pending 2',
            isError: false,
            error: '',
            results: [],
          }]);
          el.page = 'other-page';
          await el.updateComplete;
          pendingSizeAfterPageChange = pendingMap.size;
        });

        it('should clear pending buffered memories on clearVisibleChat and page change', () => {
          expect(pendingSizeAfterClear).to.equal(0);
          expect(pendingSizeAfterPageChange).to.equal(0);
        });
      });

      describe('when zero-hit and errored memories arrive before addMessage and are replayed', () => {
        let zeroMsgState: ChatMessageState | undefined;
        let errMsgState: ChatMessageState | undefined;

        beforeEach(async () => {
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
          (el as any).updateMemories('msg-zero-replay', [{
            toolCallId: 'harness-memory-zero',
            toolName: 'harness_semantic_search',
            query: 'obscure topic',
            indexReady: true,
            isError: false,
            error: '',
            results: [],
          }]);
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private methods for testing
          (el as any).updateMemories('msg-err-replay', [{
            toolCallId: 'harness-memory-err',
            toolName: 'harness_semantic_search',
            query: 'timed out topic',
            isError: true,
            error: 'deadline_exceeded: semantic search timed out',
            results: [],
          }]);

          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          await (el as any).addMessage(create(ChatMessageSchema, {
            id: 'msg-zero-replay',
            sender: Sender.ASSISTANT,
            content: '\u200B',
            sequence: 2n,
          }));
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          await (el as any).addMessage(create(ChatMessageSchema, {
            id: 'msg-err-replay',
            sender: Sender.ASSISTANT,
            content: '\u200B',
            sequence: 3n,
          }));

          // Simulate replay duplicate messages arriving on reconnect.
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          await (el as any).addMessage(create(ChatMessageSchema, {
            id: 'msg-zero-replay',
            sender: Sender.ASSISTANT,
            content: 'Zero-hit answer',
            sequence: 2n,
          }));
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- calling private method for testing
          await (el as any).addMessage(create(ChatMessageSchema, {
            id: 'msg-err-replay',
            sender: Sender.ASSISTANT,
            content: 'Error fallback answer',
            sequence: 3n,
          }));
          await el.updateComplete;
          zeroMsgState = el.messages.find((m) => m.id === 'msg-zero-replay');
          errMsgState = el.messages.find((m) => m.id === 'msg-err-replay');
        });

        it('should preserve buffered zero-hit memories across replay', () => {
          expect(zeroMsgState?.memories).to.have.lengthOf(1);
          expect(zeroMsgState?.memories[0]?.query).to.equal('obscure topic');
          expect(zeroMsgState?.memories[0]?.results).to.have.lengthOf(0);
          expect(zeroMsgState?.memories[0]?.isError).to.equal(false);
        });

        it('should preserve buffered errored memories across replay', () => {
          expect(errMsgState?.memories).to.have.lengthOf(1);
          expect(errMsgState?.memories[0]?.isError).to.equal(true);
          expect(errMsgState?.memories[0]?.error).to.equal('deadline_exceeded: semantic search timed out');
        });
      });
    });
  });
});
