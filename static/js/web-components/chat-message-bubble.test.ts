import { expect, fixture, html } from '@open-wc/testing';
import { useFakeTimers, type SinonFakeTimers } from 'sinon';
import { Sender } from '../gen/api/v1/chat_pb.js';
import './chat-message-bubble.js';
import type { ChatMessageBubble, ReactionGroup, ScrollToMessageEventDetail } from './chat-message-bubble.js';
import type { ToolCallState, PlanEntryState, MemorySearchCallState } from './page-chat-panel.js';

describe('ChatMessageBubble', () => {
  describe('when rendering a user message', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-1"
          .sender=${Sender.USER}
          content="Hello there"
        ></chat-message-bubble>
      `);
    });

    it('should render with user class', () => {
      const bubble = el.shadowRoot!.querySelector('.bubble');
      expect(bubble!.classList.contains('user')).to.equal(true);
    });

    it('should display the content as text', () => {
      const content = el.shadowRoot!.querySelector('.content');
      expect(content!.textContent!.trim()).to.equal('Hello there');
    });
  });

  describe('when rendering an assistant message with HTML', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-2"
          .sender=${Sender.ASSISTANT}
          .renderedHtml=${'<p>Hello <strong>world</strong></p>'}
        ></chat-message-bubble>
      `);
    });

    it('should render with assistant class', () => {
      const bubble = el.shadowRoot!.querySelector('.bubble');
      expect(bubble!.classList.contains('assistant')).to.equal(true);
    });

    it('should render HTML content', () => {
      const strong = el.shadowRoot!.querySelector('.content strong');
      expect(strong).to.not.be.null;
      expect(strong!.textContent).to.equal('world');
    });
  });

  describe('when the message is edited', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-3"
          .sender=${Sender.ASSISTANT}
          content="Updated text"
          ?edited=${true}
        ></chat-message-bubble>
      `);
    });

    it('should show the edited indicator', () => {
      const edited = el.shadowRoot!.querySelector('.edited-indicator');
      expect(edited).to.not.be.null;
      expect(edited!.textContent).to.contain('(edited)');
    });
  });

  describe('when the message is not edited', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-4"
          .sender=${Sender.USER}
          content="Original text"
        ></chat-message-bubble>
      `);
    });

    it('should not show the edited indicator', () => {
      const edited = el.shadowRoot!.querySelector('.edited-indicator');
      expect(edited).to.not.exist;
    });
  });

  describe('when the message has reactions', () => {
    let el: ChatMessageBubble;
    const reactions: ReactionGroup[] = [
      { emoji: '👍', reactors: ['assistant'], count: 1 },
      { emoji: '❤️', reactors: ['assistant', 'user1'], count: 2 },
    ];

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-5"
          .sender=${Sender.ASSISTANT}
          content="Great idea"
          .reactions=${reactions}
        ></chat-message-bubble>
      `);
    });

    it('should render reaction chips', () => {
      const chips = el.shadowRoot!.querySelectorAll('.reaction-chip');
      expect(chips).to.have.lengthOf(2);
    });

    it('should show count badge for reactions with count > 1', () => {
      const counts = el.shadowRoot!.querySelectorAll('.reaction-count');
      expect(counts).to.have.lengthOf(1);
      expect(counts[0]!.textContent).to.equal('2');
    });
  });

  describe('when the message has no reactions', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-6"
          .sender=${Sender.USER}
          content="Test"
        ></chat-message-bubble>
      `);
    });

    it('should not render the reactions container', () => {
      const reactions = el.shadowRoot!.querySelector('.reactions');
      expect(reactions).to.not.exist;
    });
  });

  describe('when the message has a reply-to link', () => {
    let el: ChatMessageBubble;
    let eventDetail: ScrollToMessageEventDetail | null;

    beforeEach(async () => {
      eventDetail = null;
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-7"
          .sender=${Sender.ASSISTANT}
          content="This is a reply"
          reply-to-id="msg-1"
        ></chat-message-bubble>
      `);
      el.addEventListener('scroll-to-message', ((e: CustomEvent<ScrollToMessageEventDetail>) => {
        eventDetail = e.detail;
      }) as EventListener);
    });

    it('should render the reply link', () => {
      const replyLink = el.shadowRoot!.querySelector('.reply-link');
      expect(replyLink).to.not.be.null;
    });

    describe('when the reply link is clicked', () => {
      beforeEach(async () => {
        const replyLink = el.shadowRoot!.querySelector('.reply-link')!;
        (replyLink as HTMLElement).click();
      });

      it('should dispatch scroll-to-message event', () => {
        expect(eventDetail).to.not.be.null;
      });

      it('should include the parent message ID in the event', () => {
        expect(eventDetail!.messageId).to.equal('msg-1');
      });
    });
  });

  describe('when the message has no reply-to link', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-8"
          .sender=${Sender.USER}
          content="Not a reply"
        ></chat-message-bubble>
      `);
    });

    it('should not render the reply link', () => {
      const replyLink = el.shadowRoot!.querySelector('.reply-link');
      expect(replyLink).to.not.exist;
    });
  });

  describe('when sender-name is provided', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-9"
          .sender=${Sender.USER}
          sender-name="Alice"
          content="Named message"
        ></chat-message-bubble>
      `);
    });

    it('should display the sender name', () => {
      const name = el.shadowRoot!.querySelector('.sender-name');
      expect(name).to.not.be.null;
      expect(name!.textContent).to.equal('Alice');
    });
  });

  describe('when an assistant message has agent-display-name', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-agent-1"
          .sender=${Sender.ASSISTANT}
          .senderName=${'TestPersona'}
          agent-display-name="Helper Agent"
          content="Here is your answer"
        ></chat-message-bubble>
      `);
    });

    it('should render the agent label', () => {
      const label = el.shadowRoot!.querySelector('.agent-label');
      expect(label).to.exist;
      expect(label!.textContent).to.include('via Helper Agent');
    });
  });

  describe('when an assistant message has no agent-display-name (legacy)', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-agent-2"
          .sender=${Sender.ASSISTANT}
          content="Legacy answer"
        ></chat-message-bubble>
      `);
    });

    it('should not render the agent label', () => {
      const label = el.shadowRoot!.querySelector('.agent-label');
      expect(label).to.not.exist;
    });
  });

  describe('when the message is a system event', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="agent-change-1"
          .sender=${Sender.SENDER_UNSPECIFIED}
          .systemEvent=${true}
          content="Brendan switched the agent to Helper Agent"
        ></chat-message-bubble>
      `);
    });

    it('should render with the system-event class', () => {
      const bubble = el.shadowRoot!.querySelector('.bubble');
      expect(bubble!.classList.contains('system-event')).to.equal(true);
    });

    it('should not render as user or assistant bubbles', () => {
      const bubble = el.shadowRoot!.querySelector('.bubble');
      expect(bubble!.classList.contains('user')).to.equal(false);
      expect(bubble!.classList.contains('assistant')).to.equal(false);
    });

    it('should display the event text', () => {
      const content = el.shadowRoot!.querySelector('.content');
      expect(content!.textContent!.trim()).to.equal('Brendan switched the agent to Helper Agent');
    });
  });

  describe('tool call rendering', () => {

    describe('when toolCalls is empty', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-empty"
            .sender=${Sender.ASSISTANT}
            content="No tools"
            .toolCalls=${[]}
          ></chat-message-bubble>
        `);
      });

      it('should not render the tool-calls container', () => {
        const toolCalls = el.shadowRoot!.querySelector('.tool-calls');
        expect(toolCalls).to.not.exist;
      });
    });

    describe('when a tool call has in_progress status (live)', () => {
      let el: ChatMessageBubble;
      const startedAtMs = Date.now() - 3500;
      const inProgressToolCall: ToolCallState = {
        toolCallId: 'tc-live',
        title: 'Reading a file',
        status: 'in_progress',
        kind: 'read',
        detail: '/some/path/to/file.ts',
        startedAtMs, completedAtMs: null,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-live"
            .sender=${Sender.ASSISTANT}
            content="Using tools"
            .toolCalls=${[inProgressToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render the live tool-call row', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live');
        expect(live).to.not.be.null;
      });

      it('should display the tool call title in the live row', () => {
        const title = el.shadowRoot!.querySelector('.tool-call-live-title');
        expect(title).to.not.be.null;
        expect(title!.textContent).to.equal('Reading a file');
      });

      it('should display the detail text', () => {
        const detail = el.shadowRoot!.querySelector('.tool-call-detail');
        expect(detail).to.not.be.null;
        expect(detail!.textContent).to.contain('/some/path/to/file.ts');
      });

      it('should display an elapsed time', () => {
        const elapsed = el.shadowRoot!.querySelector('.tool-call-elapsed');
        expect(elapsed).to.not.be.null;
        expect(elapsed!.textContent!.trim().length).to.be.greaterThan(0);
      });

      it('should show the hourglass icon for in_progress', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-live .status-icon');
        expect(icon!.textContent).to.equal('⏳');
      });

      it('should NOT render as a compact pill', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.exist;
      });
    });

    describe('when a tool call has pending status (live)', () => {
      let el: ChatMessageBubble;
      const pendingToolCall: ToolCallState = {
        toolCallId: 'tc-pending',
        title: 'Searching',
        status: 'pending',
        kind: 'search',
        detail: '',
        completedAtMs: null, startedAtMs: Date.now(),
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-pending"
            .sender=${Sender.ASSISTANT}
            content="Using tools"
            .toolCalls=${[pendingToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render the live tool-call row', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live');
        expect(live).to.not.be.null;
      });

      it('should show the bullet dot icon for pending', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-live .status-icon');
        expect(icon!.textContent).to.equal('•');
      });
    });

    describe('when a tool call has completed status', () => {
      let el: ChatMessageBubble;
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-done',
        title: 'Read File',
        status: 'completed',
        kind: 'read',
        detail: '/path/file.ts',
        completedAtMs: null, startedAtMs: Date.now() - 2000,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-done"
            .sender=${Sender.ASSISTANT}
            content="Done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render as a compact pill', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.be.null;
      });

      it('should show the check mark icon for completed', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-pill .status-icon');
        expect(icon!.textContent).to.equal('✅');
      });

      it('should render the kind glyph as the primary mark', () => {
        const glyph = el.shadowRoot!.querySelector('.tool-call-pill .kind-glyph');
        expect(glyph!.textContent).to.equal('📄');
      });

      it('should collapse to icons only (no label text)', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill!.textContent).to.not.contain('Read File');
      });

      it('should expose the title in the hover title attribute', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill!.getAttribute('title')).to.contain('Read File');
      });

      it('should expose the detail in the hover title attribute', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill!.getAttribute('title')).to.contain('/path/file.ts');
      });

      it('should NOT render the expanded live row', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live');
        expect(live).to.not.exist;
      });

      it('should NOT render the detail element', () => {
        const detail = el.shadowRoot!.querySelector('.tool-call-detail');
        expect(detail).to.not.exist;
      });
    });

    describe('when a tool call has failed status', () => {
      let el: ChatMessageBubble;
      const failedToolCall: ToolCallState = {
        toolCallId: 'tc-fail',
        title: 'Execute Shell',
        status: 'failed',
        kind: 'execute',
        detail: 'Exit code 1',
        completedAtMs: null, startedAtMs: Date.now() - 1000,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-fail"
            .sender=${Sender.ASSISTANT}
            content="Failed"
            .toolCalls=${[failedToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render as a compact pill', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.be.null;
      });

      it('should show the cross mark icon for failed', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-pill .status-icon');
        expect(icon!.textContent).to.equal('❌');
      });

      it('should NOT render the expanded live row', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live');
        expect(live).to.not.exist;
      });
    });

    describe('when toolCalls has entries with mixed statuses', () => {
      let el: ChatMessageBubble;
      const toolCalls: ToolCallState[] = [
        { toolCallId: 'tc-1', title: 'Read File', status: 'completed', kind: 'read', detail: '', completedAtMs: null, startedAtMs: Date.now() - 5000 },
        { toolCallId: 'tc-2', title: 'Execute Shell', status: 'in_progress', kind: 'execute', detail: 'running...', completedAtMs: null, startedAtMs: Date.now() - 1000 },
        { toolCallId: 'tc-3', title: 'Failed Op', status: 'failed', kind: 'other', detail: '', completedAtMs: null, startedAtMs: Date.now() - 500 },
      ];

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-multi"
            .sender=${Sender.ASSISTANT}
            content="Used tools"
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
      });

      it('should render the tool-calls container', () => {
        const container = el.shadowRoot!.querySelector('.tool-calls');
        expect(container).to.not.be.null;
      });

      it('should render one pill for the completed tool call', () => {
        const pills = el.shadowRoot!.querySelectorAll('.tool-call-pill');
        expect(pills).to.have.lengthOf(2);
      });

      it('should render one live row for the in_progress tool call', () => {
        const liveRows = el.shadowRoot!.querySelectorAll('.tool-call-live');
        expect(liveRows).to.have.lengthOf(1);
      });
    });

    describe('when toolCalls has an entry with unknown status', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-unknown"
            .sender=${Sender.ASSISTANT}
            content="Unknown status"
            .toolCalls=${[{ toolCallId: 'tc-x', title: 'Mystery', status: 'unknown_status', kind: '', detail: '', completedAtMs: null, startedAtMs: Date.now() }]}
          ></chat-message-bubble>
        `);
      });

      it('should render as a compact pill (not live) for unknown status', () => {
        // Unknown status is not pending/in_progress, so it renders as a compact pill
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.be.null;
      });

      it('should show bullet icon for unknown status', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-pill .status-icon');
        expect(icon!.textContent).to.equal('•');
      });
    });
  });

  describe('long-running tool call rendering', () => {
    describe('when a tool call has been in_progress for over 30 seconds', () => {
      let el: ChatMessageBubble;
      const startedAtMs = Date.now() - 45_000; // 45s elapsed
      const longRunningToolCall: ToolCallState = {
        toolCallId: 'tc-long-live',
        title: 'A2A Agent Call: Cluster Health Investigation',
        status: 'in_progress',
        kind: 'other',
        detail: 'Queued: position 2 of 3',
        startedAtMs, completedAtMs: null,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-long-live"
            .sender=${Sender.ASSISTANT}
            content="Working on it"
            .toolCalls=${[longRunningToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render the live tool-call row with long-running class', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live.long-running');
        expect(live).to.not.be.null;
      });

      it('should display the tool call title', () => {
        const title = el.shadowRoot!.querySelector('.tool-call-live-title');
        expect(title!.textContent).to.equal('A2A Agent Call: Cluster Health Investigation');
      });

      it('should display the detail text with queue position', () => {
        const detail = el.shadowRoot!.querySelector('.tool-call-detail');
        expect(detail!.textContent).to.contain('Queued: position 2 of 3');
      });

      it('should display an elapsed time', () => {
        const elapsed = el.shadowRoot!.querySelector('.tool-call-elapsed');
        expect(elapsed).to.not.be.null;
        expect(elapsed!.textContent!.trim().length).to.be.greaterThan(0);
      });

      it('should NOT render as a compact pill', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.exist;
      });
    });

    describe('when a long-running tool call has just completed', () => {
      let el: ChatMessageBubble;
      const startedAtMs = Date.now() - 185_000;
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-long-done',
        title: 'A2A Agent Call: Cluster Health Investigation',
        status: 'completed',
        kind: 'other',
        detail: 'All nodes ready. No issues found.',
        startedAtMs, completedAtMs: null,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-long-done"
            .sender=${Sender.ASSISTANT}
            content="Done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render an expanded result card (not a pill)', () => {
        const result = el.shadowRoot!.querySelector('.tool-call-result');
        expect(result).to.not.be.null;
      });

      it('should NOT render as a compact pill', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.exist;
      });

      it('should display the tool call title in the result card', () => {
        const title = el.shadowRoot!.querySelector('.tool-call-result-title');
        expect(title!.textContent).to.equal('A2A Agent Call: Cluster Health Investigation');
      });

      it('should display the duration in the result card', () => {
        const elapsed = el.shadowRoot!.querySelector('.tool-call-result-elapsed');
        expect(elapsed).to.not.be.null;
        expect(elapsed!.textContent!.trim().length).to.be.greaterThan(0);
      });

      it('should display the detail text in the result card', () => {
        const detail = el.shadowRoot!.querySelector('.tool-call-result-detail');
        expect(detail).to.not.be.null;
        expect(detail!.textContent).to.contain('All nodes ready');
      });

      it('should show the check mark icon for completed', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-result .status-icon');
        expect(icon!.textContent).to.equal('✅');
      });
    });

    describe('when a long-running tool call has failed', () => {
      let el: ChatMessageBubble;
      const startedAtMs = Date.now() - 95_000;
      const failedToolCall: ToolCallState = {
        toolCallId: 'tc-long-fail',
        title: 'A2A Agent Call: Host Remediation',
        status: 'failed',
        kind: 'other',
        detail: 'Error: SSH connection timed out',
        startedAtMs, completedAtMs: null,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-long-fail"
            .sender=${Sender.ASSISTANT}
            content="Failed"
            .toolCalls=${[failedToolCall]}
          ></chat-message-bubble>
        `);
      });

      it('should render an expanded result card with failed class', () => {
        const result = el.shadowRoot!.querySelector('.tool-call-result.failed');
        expect(result).to.not.be.null;
      });

      it('should show the cross mark icon for failed', () => {
        const icon = el.shadowRoot!.querySelector('.tool-call-result .status-icon');
        expect(icon!.textContent).to.equal('❌');
      });

      it('should display the error detail in the result card', () => {
        const detail = el.shadowRoot!.querySelector('.tool-call-result-detail');
        expect(detail!.textContent).to.contain('SSH connection timed out');
      });
    });

    describe('when a short tool call completes (under 30s)', () => {
      let el: ChatMessageBubble;
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-short-done',
        title: 'Read File',
        status: 'completed',
        kind: 'read',
        detail: '/path/file.ts',
        completedAtMs: null, startedAtMs: Date.now() - 2000,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-short-done"
            .sender=${Sender.ASSISTANT}
            content="Done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
      });

      describe('when a short-completed task has a sibling live tool call keeping the timer ticking', () => {
        let el: ChatMessageBubble;
        let clock: SinonFakeTimers;

        beforeEach(() => {
          clock = useFakeTimers();
        });

        afterEach(() => {
          clock.restore();
        });
        const shortCompleted: ToolCallState = {
          toolCallId: 'tc-short',
          title: 'Quick Read',
          status: 'completed',
          kind: 'read',
          detail: '/path/file.ts',
          completedAtMs: Date.now() - 2000, startedAtMs: Date.now() - 2000,
        };
        const liveInProgress: ToolCallState = {
          toolCallId: 'tc-live',
          title: 'Long Search',
          status: 'in_progress',
          kind: 'search',
          detail: 'query: test',
          completedAtMs: null, startedAtMs: Date.now(),
        };

        beforeEach(async () => {
          el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-sibling"
            .sender=${Sender.ASSISTANT}
            content="Working"
            .toolCalls=${[shortCompleted, liveInProgress]}
          ></chat-message-bubble>
        `);
          // Advance the clock past the 30s threshold — the live tool call keeps
          // the elapsed timer ticking, which used to cause the short-completed
          // task's duration to grow and trigger the long-running result card.
          await clock.tickAsync(35000);
          await el.updateComplete;
        });

        it('should NOT render an expanded result card for the short-completed task', () => {
          const result = el.shadowRoot!.querySelector('.tool-call-result');
          expect(result).to.not.exist;
        });

        it('should render the short-completed task as a compact pill', () => {
          const pills = el.shadowRoot!.querySelectorAll('.tool-call-pill');
          expect(pills).to.have.lengthOf(1);
        });

        it('should still render the live tool call as a live row', () => {
          const live = el.shadowRoot!.querySelector('.tool-call-live');
          expect(live).to.not.be.null;
        });
      });

      it('should collapse to a compact pill (not an expanded result card)', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill');
        expect(pill).to.not.be.null;
      });

      it('should NOT render an expanded result card', () => {
        const result = el.shadowRoot!.querySelector('.tool-call-result');
        expect(result).to.not.exist;
      });
    });
  });

  describe('elapsed timer lifecycle', () => {
    let clock: SinonFakeTimers;

    beforeEach(() => {
      clock = useFakeTimers();
    });

    afterEach(() => {
      clock.restore();
    });

    describe('when connected with a live tool call', () => {
      let el: ChatMessageBubble;
      const liveToolCall: ToolCallState = {
        toolCallId: 'tc-timer',
        title: 'Running',
        status: 'in_progress',
        kind: 'execute',
        detail: 'working...',
        completedAtMs: null, startedAtMs: 0,
      };

      let elapsedBefore: string | null;
      let elapsedAfter: string | null;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-timer"
            .sender=${Sender.ASSISTANT}
            content="Tool running"
            .toolCalls=${[liveToolCall]}
          ></chat-message-bubble>
        `);
        await el.updateComplete;
        elapsedBefore = el.shadowRoot!.querySelector('.tool-call-elapsed')!.textContent;
        clock.tick(1000);
        await el.updateComplete;
        elapsedAfter = el.shadowRoot!.querySelector('.tool-call-elapsed')!.textContent;
      });

      it('should render an elapsed indicator for the live tool call', () => {
        expect(elapsedBefore).to.not.be.null;
      });

      it('should advance the elapsed time when the timer ticks', () => {
        expect(elapsedAfter).to.not.equal(elapsedBefore);
      });

      describe('when the tool call completes (status changes)', () => {
        beforeEach(async () => {
          el.toolCalls = [{ ...liveToolCall, status: 'completed' }];
          await el.updateComplete;
        });

        it('should not render the live row anymore', () => {
          const live = el.shadowRoot!.querySelector('.tool-call-live');
          expect(live).to.not.exist;
        });
      });
    });

    describe('when a live tool call has no startedAtMs (historical, not replayed with a timestamp)', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const toolCallWithoutStart = {
          toolCallId: 'tc-no-start',
          title: 'Running',
          status: 'in_progress',
          kind: 'execute',
          detail: 'working...',
          completedAtMs: null, startedAtMs: undefined as unknown as number,
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-no-start"
            .sender=${Sender.ASSISTANT}
            content="Tool running"
            .toolCalls=${[toolCallWithoutStart]}
          ></chat-message-bubble>
        `);
        await el.updateComplete;
      });

      it('should still render the live row', () => {
        expect(el.shadowRoot!.querySelector('.tool-call-live')).to.not.be.null;
      });

      it('should not render an elapsed indicator (avoids "NaNs")', () => {
        expect(el.shadowRoot!.querySelector('.tool-call-elapsed')).to.not.exist;
      });
    });

    describe('when connected with only completed tool calls', () => {
      let el: ChatMessageBubble;
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-done',
        title: 'Done',
        status: 'completed',
        kind: 'read',
        detail: '',
        completedAtMs: null, startedAtMs: 0,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-timer-done"
            .sender=${Sender.ASSISTANT}
            content="Tool done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
        await el.updateComplete;
      });

      it('should not show a live row', () => {
        const live = el.shadowRoot!.querySelector('.tool-call-live');
        expect(live).to.not.exist;
      });
    });
  });

  describe('plan rendering', () => {

    describe('when plan is empty', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-plan-empty"
            .sender=${Sender.ASSISTANT}
            content="No plan"
            .plan=${[]}
          ></chat-message-bubble>
        `);
      });

      it('should not render the plan block', () => {
        const planBlock = el.shadowRoot!.querySelector('.plan-block');
        expect(planBlock).to.not.exist;
      });
    });

    describe('when plan is set to undefined (message state without a plan field)', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-plan-undefined"
            .sender=${Sender.ASSISTANT}
            content="No plan field"
            .plan=${undefined as unknown as PlanEntryState[]}
          ></chat-message-bubble>
        `);
      });

      it('should render without throwing', () => {
        expect(el).to.exist;
      });

      it('should not render the plan block', () => {
        const planBlock = el.shadowRoot!.querySelector('.plan-block');
        expect(planBlock).to.not.exist;
      });
    });

    describe('when plan has entries', () => {
      let el: ChatMessageBubble;
      const plan: PlanEntryState[] = [
        { content: 'Search for the page', status: 'completed', priority: 'high' },
        { content: 'Read the content', status: 'in_progress', priority: 'high' },
        { content: 'Update the page', status: 'pending', priority: 'medium' },
      ];

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-plan"
            .sender=${Sender.ASSISTANT}
            content="Working..."
            .plan=${plan}
          ></chat-message-bubble>
        `);
      });

      it('should render the plan block', () => {
        const planBlock = el.shadowRoot!.querySelector('.plan-block');
        expect(planBlock).to.not.be.null;
      });

      it('should render three plan entries', () => {
        const entries = el.shadowRoot!.querySelectorAll('.plan-entry');
        expect(entries).to.have.lengthOf(3);
      });

      it('should show the check glyph for completed entries', () => {
        const entries = el.shadowRoot!.querySelectorAll('.plan-entry');
        const icon = entries[0]!.querySelector('.plan-entry-icon');
        expect(icon!.textContent).to.equal('☑');
      });

      it('should show the spinning glyph for in_progress entries', () => {
        const entries = el.shadowRoot!.querySelectorAll('.plan-entry');
        const icon = entries[1]!.querySelector('.plan-entry-icon');
        expect(icon!.textContent).to.equal('🔄');
      });

      it('should show the empty checkbox glyph for pending entries', () => {
        const entries = el.shadowRoot!.querySelectorAll('.plan-entry');
        const icon = entries[2]!.querySelector('.plan-entry-icon');
        expect(icon!.textContent).to.equal('☐');
      });

      it('should display the content of each entry', () => {
        const entries = el.shadowRoot!.querySelectorAll('.plan-entry');
        expect(entries[0]!.textContent).to.contain('Search for the page');
        expect(entries[1]!.textContent).to.contain('Read the content');
        expect(entries[2]!.textContent).to.contain('Update the page');
      });
    });
  });

  describe('expandable tool-call inspector', () => {
    describe('when a completed tool call carries JSON arguments and result', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const now = Date.now();
        const toolCalls: ToolCallState[] = [
          {
            toolCallId: 'tc-inspect-1',
            title: 'read_page',
            status: 'completed',
            kind: 'read',
            detail: 'home',
            arguments: '{"page":"home","includeFrontmatter":true}',
            result: '{"title":"Home Page"}',
            startedAtMs: now - 500,
            completedAtMs: now,
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-inspect"
            .sender=${Sender.ASSISTANT}
            content="Read it."
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
      });

      it('should render a compact expandable pill by default', () => {
        const pill = el.shadowRoot!.querySelector('.tool-call-pill.expandable');
        expect(pill).to.exist;
      });

      it('should not show the inspector before clicking', () => {
        const inspector = el.shadowRoot!.querySelector('.tool-call-inspector');
        expect(inspector).to.not.exist;
      });

      describe('when the pill is clicked', () => {
        beforeEach(async () => {
          const pill = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-pill.expandable')!;
          pill.click();
          await el.updateComplete;
        });

        it('should expand the inspector card', () => {
          const inspector = el.shadowRoot!.querySelector('.tool-call-inspector');
          expect(inspector).to.exist;
        });

        it('should pretty-print JSON arguments', () => {
          const args = el.shadowRoot!.querySelector('.tool-call-arguments');
          expect(args!.textContent).to.contain('"page": "home"');
        });

        it('should display the tool result', () => {
          const out = el.shadowRoot!.querySelector('.tool-call-output');
          expect(out!.textContent).to.contain('"title": "Home Page"');
        });

        describe('when the collapse button is clicked', () => {
          beforeEach(async () => {
            const btn = el.shadowRoot!.querySelector<HTMLButtonElement>('.tool-call-collapse-btn')!;
            btn.click();
            await el.updateComplete;
          });

          it('should return to the compact pill', () => {
            expect(el.shadowRoot!.querySelector('.tool-call-inspector')).to.not.exist;
            expect(el.shadowRoot!.querySelector('.tool-call-pill.expandable')).to.exist;
          });
        });
      });

      describe('when Enter is pressed on the pill', () => {
        beforeEach(async () => {
          const pill = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-pill.expandable')!;
          pill.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
          await el.updateComplete;
        });

        it('should expand the inspector card', () => {
          expect(el.shadowRoot!.querySelector('.tool-call-inspector')).to.exist;
        });
      });
    });

    describe('when a failed tool call carries an error message', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const now = Date.now();
        const toolCalls: ToolCallState[] = [
          {
            toolCallId: 'tc-err-1',
            title: 'edit_page',
            status: 'failed',
            kind: 'edit',
            detail: '',
            arguments: '{"page":"secret"}',
            errorMessage: 'permission denied',
            startedAtMs: now - 300,
            completedAtMs: now,
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-err"
            .sender=${Sender.ASSISTANT}
            content="Failed."
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        const pill = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-pill.expandable')!;
        pill.click();
        await el.updateComplete;
      });

      it('should apply failed styling to the inspector', () => {
        const inspector = el.shadowRoot!.querySelector('.tool-call-inspector.failed');
        expect(inspector).to.exist;
      });

      it('should render the error message section', () => {
        const err = el.shadowRoot!.querySelector('.tool-call-error');
        expect(err!.textContent).to.equal('permission denied');
      });
    });
  });

  describe('collapsible reasoning channel', () => {
    describe('when renderedHtml starts with a Thinking details block', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-reason"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<details><summary>Thinking...</summary><p>Let me check the page.</p></details><p>Here is the answer.</p>'}
          ></chat-message-bubble>
        `);
      });

      it('should render the dedicated reasoning channel', () => {
        const channel = el.shadowRoot!.querySelector('.reasoning-channel');
        expect(channel).to.exist;
      });

      it('should place the reasoning text inside the reasoning body', () => {
        const body = el.shadowRoot!.querySelector('.reasoning-body');
        expect(body!.textContent).to.contain('Let me check the page.');
      });

      it('should keep only the response body inside .content', () => {
        const content = el.shadowRoot!.querySelector('.content');
        expect(content!.textContent!.trim()).to.equal('Here is the answer.');
        expect(content!.querySelector('details')).to.not.exist;
      });
    });

    describe('when explicit reasoning property is set', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-reason-prop"
            .sender=${Sender.ASSISTANT}
            content="Final answer"
            reasoning="Step-by-step analysis"
          ></chat-message-bubble>
        `);
      });

      it('should render the reasoning channel with the provided text', () => {
        const body = el.shadowRoot!.querySelector('.reasoning-body');
        expect(body!.textContent!.trim()).to.equal('Step-by-step analysis');
      });
    });

    describe('when reasoning is streaming before any body text arrives', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-reason-only"
            .sender=${Sender.ASSISTANT}
            .content=${'<details><summary>Thinking...</summary>\n\nChecking pantry frontmatter\n\n</details>\n\n'}
            .renderedHtml=${'<details><summary>Thinking...</summary><p>Checking pantry frontmatter</p></details>'}
          ></chat-message-bubble>
        `);
      });

      it('should open the reasoning channel live with a Thinking summary', () => {
        const channel = el.shadowRoot!.querySelector<HTMLDetailsElement>('.reasoning-channel');
        expect(channel).to.exist;
        expect(channel!.open).to.be.true;
        expect(channel!.querySelector('.reasoning-summary')?.textContent?.trim()).to.equal('💭 Thinking…');
      });

      it('should not leak raw <details> markup into .content', () => {
        expect(el.shadowRoot!.querySelector('.content')).to.be.null;
      });
    });

    describe('when message holds only a placeholder for pre-text tool calls', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tool-only"
            .sender=${Sender.ASSISTANT}
            content=${'\u200B'}
            .toolCalls=${[{
              toolCallId: 'tc-1',
              title: 'GetFrontmatter',
              status: 'in_progress',
              kind: 'read',
              detail: 'pantry_inventory',
              startedAtMs: Date.now(),
              completedAtMs: null,
            }]}
          ></chat-message-bubble>
        `);
      });

      it('should render the live tool call without an empty .content container', () => {
        expect(el.shadowRoot!.querySelector('.content')).to.be.null;
        expect(el.shadowRoot!.querySelector('.tool-call-live-title')?.textContent?.trim()).to.equal('GetFrontmatter');
      });
    });
  });

  describe('memories injected disclosure', () => {
    describe('when memories is empty', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-no-mem"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<p>Regular answer without search.</p>'}
            .memories=${[]}
          ></chat-message-bubble>
        `);
      });

      it('should not render the memories disclosure', () => {
        expect(el.shadowRoot!.querySelector('.memories-disclosure')).to.be.null;
      });
    });

    describe('when a single harness memory retrieval returned results alongside model tool calls', () => {
      let el: ChatMessageBubble;
      let longChunk: string;
      let detailsEl: HTMLDetailsElement | null;
      let pills: NodeListOf<Element>;

      beforeEach(async () => {
        longChunk = 'AA and AAA batteries live in the kitchen junk drawer. '.repeat(25);
        const memories: MemorySearchCallState[] = [
          {
            toolCallId: 'tc-sem-1',
            toolName: 'harness_semantic_search',
            query: 'where are batteries',
            indexReady: true,
            isError: false,
            error: '',
            results: [
              {
                rank: 1,
                identifier: 'household_batteries',
                title: 'Household Batteries',
                score: 0.8742,
                chunkText: longChunk,
                headingPath: ['Storage', 'Batteries'],
                headingSlug: 'batteries',
                chunkOrdinal: 0,
                chunkCount: 2,
              },
              {
                rank: 2,
                identifier: 'garage_organizer',
                title: 'Garage Organizer',
                score: 0.612,
                chunkText: 'Spare 9V batteries are in bin B3 on the west shelf.',
                headingPath: ['Garage'],
                headingSlug: 'garage',
                chunkOrdinal: 1,
                chunkCount: 3,
              },
            ],
          },
        ];
        const toolCalls: ToolCallState[] = [
          {
            toolCallId: 'tc-sem-1',
            title: 'mcp',
            status: 'completed',
            kind: 'other',
            detail: 'wiki_api_v1_SearchService_SemanticSearch',
            startedAtMs: Date.now() - 500,
            completedAtMs: Date.now(),
          },
          {
            toolCallId: 'tc-read-other',
            title: 'ReadPage',
            status: 'completed',
            kind: 'read',
            detail: 'kitchen',
            startedAtMs: Date.now() - 300,
            completedAtMs: Date.now(),
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-single"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<p>Batteries are in the kitchen junk drawer.</p>'}
            .memories=${memories}
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        detailsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.memories-disclosure');
        pills = el.shadowRoot!.querySelectorAll('.tool-call-pill');
      });

      it('should render the memories disclosure collapsed by default', () => {
        expect(detailsEl).to.exist;
        expect(detailsEl!.open).to.equal(false);
      });

      it('should show the result count and query preview in the summary', () => {
        expect(detailsEl!.querySelector('.memories-label')?.textContent).to.contain('Memories (2 results)');
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('where are batteries');
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('Household Batteries');
      });

      it('should keep model-initiated SemanticSearch tool calls visible as ordinary tool pills', () => {
        expect(pills).to.have.lengthOf(2);
        expect(pills[0]?.getAttribute('title')).to.contain('SemanticSearch');
        expect(pills[1]?.getAttribute('title')).to.contain('ReadPage');
      });

      describe('when expanded by the user', () => {
        let hitEls: NodeListOf<Element>;

        beforeEach(async () => {
          detailsEl!.open = true;
          await el.updateComplete;
          hitEls = el.shadowRoot!.querySelectorAll('.memory-hit');
        });

        it('should display the query text', () => {
          expect(el.shadowRoot!.querySelector('.memory-query')?.textContent).to.equal('where are batteries');
        });

        it('should list every returned hit with rank, title link, id, heading path, score, and full untruncated chunk text', () => {
          expect(hitEls).to.have.lengthOf(2);
          expect(hitEls[0]!.querySelector('.memory-rank')?.textContent).to.equal('#1');
          expect(hitEls[0]!.querySelector<HTMLAnchorElement>('.memory-title')?.textContent).to.equal('Household Batteries');
          expect(hitEls[0]!.querySelector<HTMLAnchorElement>('.memory-title')?.getAttribute('href')).to.equal('/household_batteries#batteries');
          expect(hitEls[0]!.querySelector('.memory-id')?.textContent).to.equal('household_batteries');
          expect(hitEls[0]!.querySelector('.memory-path')?.textContent).to.equal('Storage › Batteries');
          expect(hitEls[0]!.querySelector('.memory-score')?.textContent).to.equal('score 0.874');
          expect(hitEls[0]!.querySelector('.memory-chunk')?.textContent).to.equal(longChunk);
          expect(hitEls[1]!.querySelector('.memory-rank')?.textContent).to.equal('#2');
          expect(hitEls[1]!.querySelector('.memory-chunk')?.textContent).to.equal('Spare 9V batteries are in bin B3 on the west shelf.');
        });
      });
    });

    describe('when multiple SemanticSearch calls occur in one turn', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const memories: MemorySearchCallState[] = [
          {
            toolCallId: 'tc-sem-a',
            toolName: 'api_v1_SearchService_SemanticSearch',
            query: 'first query',
            indexReady: true,
            isError: false,
            error: '',
            results: [
              {
                rank: 1,
                identifier: 'page_one',
                title: 'Page One',
                score: 0.9,
                chunkText: 'Chunk one.',
                headingPath: [],
                headingSlug: '',
                chunkOrdinal: 0,
                chunkCount: 1,
              },
            ],
          },
          {
            toolCallId: 'tc-sem-b',
            toolName: 'api_v1_SearchService_SemanticSearch',
            query: 'second query',
            indexReady: false,
            isError: false,
            error: '',
            results: [],
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-multi"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<p>Combined answer.</p>'}
            .memories=${memories}
          ></chat-message-bubble>
        `);
      });

      it('should accumulate all calls into a single disclosure with combined counts', () => {
        expect(el.shadowRoot!.querySelectorAll('.memories-disclosure')).to.have.lengthOf(1);
        expect(el.shadowRoot!.querySelector('.memories-label')?.textContent).to.contain('Memories (2 searches · 1 result)');
        expect(el.shadowRoot!.querySelectorAll('.memory-call')).to.have.lengthOf(2);
      });

      it('should show index backfilling badge and empty message when indexReady is false with no hits', () => {
        expect(el.shadowRoot!.querySelector('.memory-badge.warn')?.textContent).to.equal('index backfilling');
        expect(el.shadowRoot!.querySelector('.memory-empty')?.textContent).to.contain('No matching memory chunks returned.');
      });
    });

    describe('when a SemanticSearch call fails with an error', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const memories: MemorySearchCallState[] = [
          {
            toolCallId: 'tc-sem-err',
            toolName: 'api_v1_SearchService_SemanticSearch',
            query: 'failing query',
            isError: true,
            error: 'FAILED_PRECONDITION: semantic search is disabled',
            results: [],
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-err"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<p>I fell back to keyword search.</p>'}
            .memories=${memories}
          ></chat-message-bubble>
        `);
      });

      it('should label the summary as an error and display the error text', () => {
        expect(el.shadowRoot!.querySelector('.memories-label')?.textContent).to.contain('Memories (error)');
        expect(el.shadowRoot!.querySelector('.memory-error')?.textContent).to.equal('FAILED_PRECONDITION: semantic search is disabled');
      });
    });

    describe('when a single harness memory retrieval ran with zero hits', () => {
      let el: ChatMessageBubble;
      let detailsEl: HTMLDetailsElement | null;

      beforeEach(async () => {
        const memories: MemorySearchCallState[] = [
          {
            toolCallId: 'harness-memory-empty',
            toolName: 'harness_semantic_search',
            query: 'obscure topic with no hits',
            indexReady: true,
            isError: false,
            error: '',
            results: [],
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-zero"
            .sender=${Sender.ASSISTANT}
            .renderedHtml=${'<p>Here is my answer.</p>'}
            .memories=${memories}
          ></chat-message-bubble>
        `);
        detailsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.memories-disclosure');
      });

      it('should render the disclosure collapsed by default', () => {
        expect(detailsEl).to.exist;
        expect(detailsEl!.open).to.equal(false);
      });

      it('should show zero results in the summary label', () => {
        expect(detailsEl!.querySelector('.memories-label')?.textContent).to.contain('Memories (0 results)');
      });

      it('should show the query in the summary preview', () => {
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('obscure topic with no hits');
      });

      it('should display the empty-hits note in the body', () => {
        expect(el.shadowRoot!.querySelector('.memory-empty')?.textContent).to.contain('No matching memory chunks returned.');
      });
    });
  });
});
