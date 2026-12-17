import { expect, fixture, html } from '@open-wc/testing';
import { useFakeTimers, type SinonFakeTimers } from 'sinon';
import './chat-message-bubble.js';
import type { ChatMessageBubble, ScrollToMessageEventDetail } from './chat-message-bubble.js';
import type { ChatToolCallDialog } from './chat-tool-call-dialog.js';
import type { ToolCallState, PlanEntryState, InjectedMemoriesState } from './page-chat-panel.js';

function getToolModal(el: ChatMessageBubble): ChatToolCallDialog | null {
  return el.shadowRoot!.querySelector<ChatToolCallDialog>('chat-tool-call-dialog');
}

function getToolModalDialog(el: ChatMessageBubble): HTMLDialogElement | null {
  return getToolModal(el)?.shadowRoot?.querySelector<HTMLDialogElement>('dialog') ?? null;
}

describe('ChatMessageBubble', () => {
  describe('when rendering a user message', () => {
    let el: ChatMessageBubble;

    beforeEach(async () => {
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-1"
          .sender=${'user'}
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
          .sender=${'assistant'}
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
          .sender=${'assistant'}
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
          .sender=${'user'}
          content="Original text"
        ></chat-message-bubble>
      `);
    });

    it('should not show the edited indicator', () => {
      const edited = el.shadowRoot!.querySelector('.edited-indicator');
      expect(edited).to.not.exist;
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
          .sender=${'assistant'}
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
          .sender=${'user'}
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
          .sender=${'user'}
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
          .sender=${'assistant'}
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
          .sender=${'assistant'}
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
          .sender=${'system'}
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

  describe('assistant turn section order and default collapsed state', () => {
    let el: ChatMessageBubble;
    let memoriesEl: HTMLDetailsElement | null;
    let reasoningEl: HTMLDetailsElement | null;
    let toolsEl: HTMLDetailsElement | null;
    let contentEl: Element | null;
    let memoriesBeforeReasoning: boolean;
    let reasoningBeforeTools: boolean;
    let toolsBeforeContent: boolean;

    beforeEach(async () => {
      const nowMs = Date.now();
      const injectedMemories: InjectedMemoriesState = {
        query: 'batteries',
        indexReady: true,
        isError: false,
        error: '',
        chunks: [
          {
            rank: 1,
            identifier: 'household_batteries',
            title: 'Household Batteries',
            score: 12.5,
            chunkText: 'Kitchen junk drawer.',
            headingPath: ['Storage'],
            headingSlug: 'storage',
            chunkOrdinal: 0,
            chunkCount: 1,
          },
        ],
      };
      const toolCalls: ToolCallState[] = [
        {
          toolCallId: 'tc-ord-1',
          title: 'ReadPage',
          status: 'completed',
          kind: 'read',
          detail: 'household_batteries',
          startedAtMs: nowMs - 500,
          completedAtMs: nowMs,
        },
      ];
      el = await fixture(html`
        <chat-message-bubble
          message-id="msg-order"
          .sender=${'assistant'}
          .injectedMemories=${injectedMemories}
          .reasoning=${'Checking the storage notes.'}
          .toolCalls=${toolCalls}
          .renderedHtml=${'<p>They are in the kitchen junk drawer.</p>'}
        ></chat-message-bubble>
      `);
      memoriesEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.memories-disclosure');
      reasoningEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.reasoning-channel');
      toolsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.tools-disclosure');
      contentEl = el.shadowRoot!.querySelector('.content');
      memoriesBeforeReasoning = Boolean(
        memoriesEl && reasoningEl && (memoriesEl.compareDocumentPosition(reasoningEl) & Node.DOCUMENT_POSITION_FOLLOWING),
      );
      reasoningBeforeTools = Boolean(
        reasoningEl && toolsEl && (reasoningEl.compareDocumentPosition(toolsEl) & Node.DOCUMENT_POSITION_FOLLOWING),
      );
      toolsBeforeContent = Boolean(
        toolsEl && contentEl && (toolsEl.compareDocumentPosition(contentEl) & Node.DOCUMENT_POSITION_FOLLOWING),
      );
    });

    it('should render Memories before Thinking/Reasoning', () => {
      expect(memoriesBeforeReasoning).to.equal(true);
    });

    it('should render Thinking/Reasoning before Tools', () => {
      expect(reasoningBeforeTools).to.equal(true);
    });

    it('should render Tools before response content', () => {
      expect(toolsBeforeContent).to.equal(true);
    });

    it('should start Memories collapsed by default', () => {
      expect(memoriesEl).to.exist;
      expect(memoriesEl!.open).to.equal(false);
    });

    it('should start Thinking/Reasoning collapsed by default', () => {
      expect(reasoningEl).to.exist;
      expect(reasoningEl!.open).to.equal(false);
    });

    it('should start Tools collapsed by default', () => {
      expect(toolsEl).to.exist;
      expect(toolsEl!.open).to.equal(false);
    });

    describe('when messageId changes on a reused bubble element', () => {
      let openCountAfterChange: number;
      let modalOpenAfterChange: boolean;
      let inlineInspectorAfterChange: Element | null;

      beforeEach(async () => {
        memoriesEl!.open = true;
        reasoningEl!.open = true;
        toolsEl!.open = true;
        const chip = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-chip.expandable');
        chip?.click();
        await el.updateComplete;
        await getToolModal(el)?.updateComplete;

        el.messageId = 'msg-order-2';
        await el.updateComplete;
        await getToolModal(el)?.updateComplete;

        const detailsList = Array.from(el.shadowRoot!.querySelectorAll<HTMLDetailsElement>('details'));
        openCountAfterChange = detailsList.filter((d) => d.open).length;
        modalOpenAfterChange = getToolModalDialog(el)?.open ?? false;
        inlineInspectorAfterChange = el.shadowRoot!.querySelector('.tool-call-inspector');
      });

      it('should collapse all section disclosures', () => {
        expect(openCountAfterChange).to.equal(0);
      });

      it('should close any open tool-call modal', () => {
        expect(modalOpenAfterChange).to.equal(false);
      });

      it('should not render an inline tool-call inspector', () => {
        expect(inlineInspectorAfterChange).to.not.exist;
      });
    });
  });

  describe('tool call rendering', () => {

    describe('when toolCalls is empty', () => {
      let el: ChatMessageBubble;
      let toolsDisclosure: Element | null;
      let toolCalls: Element | null;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-empty"
            .sender=${'assistant'}
            content="No tools"
            .toolCalls=${[]}
          ></chat-message-bubble>
        `);
        toolsDisclosure = el.shadowRoot!.querySelector('.tools-disclosure');
        toolCalls = el.shadowRoot!.querySelector('.tool-calls');
      });

      it('should not render the tools disclosure section', () => {
        expect(toolsDisclosure).to.not.exist;
      });

      it('should not render the tool-calls container', () => {
        expect(toolCalls).to.not.exist;
      });
    });

    describe('when a tool call has in_progress status (live)', () => {
      let el: ChatMessageBubble;
      let disclosure: HTMLDetailsElement | null;
      let summaryText: string;
      let chip: Element | null;
      let nameText: string;
      let elapsedText: string;
      let statusIconText: string;
      let kindGlyphText: string;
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
            .sender=${'assistant'}
            content="Using tools"
            .toolCalls=${[inProgressToolCall]}
          ></chat-message-bubble>
        `);
        disclosure = el.shadowRoot!.querySelector<HTMLDetailsElement>('.tools-disclosure');
        summaryText = disclosure?.querySelector('.tools-summary')?.textContent?.trim() ?? '';
        chip = el.shadowRoot!.querySelector('.tool-call-chip.live');
        nameText = chip?.querySelector('.tool-call-name')?.textContent?.trim() ?? '';
        elapsedText = chip?.querySelector('.tool-call-elapsed')?.textContent?.trim() ?? '';
        statusIconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
        kindGlyphText = chip?.querySelector('.kind-glyph')?.textContent?.trim() ?? '';
      });

      it('should start the tools section collapsed', () => {
        expect(disclosure).to.exist;
        expect(disclosure!.open).to.equal(false);
      });

      it('should show the tool count in the section summary', () => {
        expect(summaryText).to.contain('Tools (1)');
      });

      it('should show the running status in the section summary', () => {
        expect(summaryText).to.contain('1 running');
      });

      it('should render a compact live chip inside the tools section', () => {
        expect(chip).to.exist;
      });

      it('should display the tool call name in the chip', () => {
        expect(nameText).to.equal('Reading a file');
      });

      it('should display an elapsed time in the chip', () => {
        expect(elapsedText.length).to.be.greaterThan(0);
      });

      it('should show the hourglass icon for in_progress', () => {
        expect(statusIconText).to.equal('⏳');
      });

      it('should show the read kind glyph', () => {
        expect(kindGlyphText).to.equal('📄');
      });

      describe('when the live chip is clicked to inspect its detail', () => {
        let dialogOpen: boolean;
        let detailText: string;
        let inlineInspector: Element | null;

        beforeEach(async () => {
          (chip as HTMLElement).click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          const dialog = getToolModalDialog(el);
          dialogOpen = dialog?.open ?? false;
          detailText = modal?.shadowRoot?.querySelector('.tool-call-detail')?.textContent ?? '';
          inlineInspector = el.shadowRoot!.querySelector('.tool-call-inspector');
        });

        it('should open the tool-call modal dialog', () => {
          expect(dialogOpen).to.equal(true);
        });

        it('should not render an inline inspector', () => {
          expect(inlineInspector).to.not.exist;
        });

        it('should display the detail path inside the modal', () => {
          expect(detailText).to.contain('/some/path/to/file.ts');
        });
      });
    });

    describe('when a tool call has pending status (live)', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let iconText: string;
      let summaryText: string;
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
            .sender=${'assistant'}
            content="Using tools"
            .toolCalls=${[pendingToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip.live');
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
        summaryText = el.shadowRoot!.querySelector('.tools-summary')?.textContent?.trim() ?? '';
      });

      it('should render a compact live chip', () => {
        expect(chip).to.exist;
      });

      it('should show the bullet dot icon for pending', () => {
        expect(iconText).to.equal('•');
      });

      it('should count pending as running in the tools summary', () => {
        expect(summaryText).to.contain('Tools (1)');
        expect(summaryText).to.contain('1 running');
      });
    });

    describe('when a tool call has completed status with completion timestamp', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let iconText: string;
      let glyphText: string;
      let nameText: string;
      let elapsedText: string;
      let titleAttr: string;
      const nowMs = Date.now();
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-done',
        title: 'Read File',
        status: 'completed',
        kind: 'read',
        detail: '/path/file.ts',
        startedAtMs: nowMs - 2000,
        completedAtMs: nowMs,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-done"
            .sender=${'assistant'}
            content="Done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip');
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
        glyphText = chip?.querySelector('.kind-glyph')?.textContent?.trim() ?? '';
        nameText = chip?.querySelector('.tool-call-name')?.textContent?.trim() ?? '';
        elapsedText = chip?.querySelector('.tool-call-elapsed')?.textContent?.trim() ?? '';
        titleAttr = chip?.getAttribute('title') ?? '';
      });

      it('should render as a compact chip', () => {
        expect(chip).to.exist;
      });

      it('should show the check mark icon for completed', () => {
        expect(iconText).to.equal('✅');
      });

      it('should render the kind glyph', () => {
        expect(glyphText).to.equal('📄');
      });

      it('should visibly display the tool name inside the chip', () => {
        expect(nameText).to.equal('Read File');
      });

      it('should display the completed duration', () => {
        expect(elapsedText).to.equal('2s');
      });

      it('should expose the title in the hover title attribute', () => {
        expect(titleAttr).to.contain('Read File');
      });

      it('should expose the detail in the hover title attribute', () => {
        expect(titleAttr).to.contain('/path/file.ts');
      });
    });

    describe('when a completed tool call finishes in under one second', () => {
      let el: ChatMessageBubble;
      let elapsedText: string;

      beforeEach(async () => {
        const nowMs = Date.now();
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-subsec"
            .sender=${'assistant'}
            content="Fast"
            .toolCalls=${[{
              toolCallId: 'tc-fast',
              title: 'GetFrontmatter',
              status: 'completed',
              kind: 'read',
              detail: '',
              startedAtMs: nowMs - 420,
              completedAtMs: nowMs,
            }]}
          ></chat-message-bubble>
        `);
        elapsedText = el.shadowRoot!.querySelector('.tool-call-chip .tool-call-elapsed')?.textContent?.trim() ?? '';
      });

      it('should format sub-second duration in milliseconds', () => {
        expect(elapsedText).to.equal('420ms');
      });
    });

    describe('when a tool call has failed status', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let iconText: string;
      let summaryText: string;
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
            .sender=${'assistant'}
            content="Failed"
            .toolCalls=${[failedToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip.failed');
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
        summaryText = el.shadowRoot!.querySelector('.tools-summary')?.textContent?.trim() ?? '';
      });

      it('should render as a failed chip', () => {
        expect(chip).to.exist;
      });

      it('should show the cross mark icon for failed', () => {
        expect(iconText).to.equal('❌');
      });

      it('should show the failed count in the tools summary', () => {
        expect(summaryText).to.contain('Tools (1)');
        expect(summaryText).to.contain('1 failed');
      });
    });

    describe('when toolCalls has entries with mixed statuses', () => {
      let el: ChatMessageBubble;
      let container: Element | null;
      let chipCount: number;
      let liveCount: number;
      let failedCount: number;
      let summaryText: string;
      const toolCalls: ToolCallState[] = [
        { toolCallId: 'tc-1', title: 'Read File', status: 'completed', kind: 'read', detail: '', completedAtMs: Date.now() - 3000, startedAtMs: Date.now() - 5000 },
        { toolCallId: 'tc-2', title: 'Execute Shell', status: 'in_progress', kind: 'execute', detail: 'running...', completedAtMs: null, startedAtMs: Date.now() - 1000 },
        { toolCallId: 'tc-3', title: 'Failed Op', status: 'failed', kind: 'other', detail: '', completedAtMs: Date.now() - 200, startedAtMs: Date.now() - 500 },
      ];

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-multi"
            .sender=${'assistant'}
            content="Used tools"
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        container = el.shadowRoot!.querySelector('.tool-calls');
        chipCount = el.shadowRoot!.querySelectorAll('.tool-call-chip').length;
        liveCount = el.shadowRoot!.querySelectorAll('.tool-call-chip.live').length;
        failedCount = el.shadowRoot!.querySelectorAll('.tool-call-chip.failed').length;
        summaryText = el.shadowRoot!.querySelector('.tools-summary')?.textContent?.trim() ?? '';
      });

      it('should render the tool-calls container', () => {
        expect(container).to.exist;
      });

      it('should render a compact chip for every tool call', () => {
        expect(chipCount).to.equal(3);
      });

      it('should mark one chip as live', () => {
        expect(liveCount).to.equal(1);
      });

      it('should mark one chip as failed', () => {
        expect(failedCount).to.equal(1);
      });

      it('should show the total count in the section header', () => {
        expect(summaryText).to.contain('Tools (3)');
      });

      it('should show the running count in the section header', () => {
        expect(summaryText).to.contain('1 running');
      });

      it('should show the failed count in the section header', () => {
        expect(summaryText).to.contain('1 failed');
      });
    });

    describe('when toolCalls has an entry with unknown status', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let isLive: boolean;
      let iconText: string;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-unknown"
            .sender=${'assistant'}
            content="Unknown status"
            .toolCalls=${[{ toolCallId: 'tc-x', title: 'Mystery', status: 'unknown_status', kind: '', detail: '', completedAtMs: null, startedAtMs: Date.now() }]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip');
        isLive = chip?.classList.contains('live') ?? false;
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
      });

      it('should render as a non-live compact chip for unknown status', () => {
        expect(chip).to.exist;
        expect(isLive).to.equal(false);
      });

      it('should show bullet icon for unknown status', () => {
        expect(iconText).to.equal('•');
      });
    });
  });

  describe('long-running tool call rendering', () => {
    describe('when a tool call has been in_progress for over 30 seconds', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let nameText: string;
      let elapsedText: string;
      const startedAtMs = Date.now() - 45_000;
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
            .sender=${'assistant'}
            content="Working on it"
            .toolCalls=${[longRunningToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip.live.long-running');
        nameText = chip?.querySelector('.tool-call-name')?.textContent?.trim() ?? '';
        elapsedText = chip?.querySelector('.tool-call-elapsed')?.textContent?.trim() ?? '';
      });

      it('should render a live chip with long-running class', () => {
        expect(chip).to.exist;
      });

      it('should display the tool call name', () => {
        expect(nameText).to.equal('A2A Agent Call: Cluster Health Investigation');
      });

      it('should display an elapsed time', () => {
        expect(elapsedText.length).to.be.greaterThan(0);
      });

      describe('when inspected by clicking the chip', () => {
        let detailText: string;

        beforeEach(async () => {
          (chip as HTMLElement).click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          detailText = modal?.shadowRoot?.querySelector('.tool-call-detail')?.textContent ?? '';
        });

        it('should display the queue position detail', () => {
          expect(detailText).to.contain('Queued: position 2 of 3');
        });
      });
    });

    describe('when a long-running tool call completes with timestamps', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let nameText: string;
      let elapsedText: string;
      let iconText: string;
      const nowMs = Date.now();
      const completedToolCall: ToolCallState = {
        toolCallId: 'tc-long-done',
        title: 'A2A Agent Call: Cluster Health Investigation',
        status: 'completed',
        kind: 'other',
        detail: 'All nodes ready. No issues found.',
        startedAtMs: nowMs - 185_000,
        completedAtMs: nowMs,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-long-done"
            .sender=${'assistant'}
            content="Done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip');
        nameText = chip?.querySelector('.tool-call-name')?.textContent?.trim() ?? '';
        elapsedText = chip?.querySelector('.tool-call-elapsed')?.textContent?.trim() ?? '';
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
      });

      it('should render as a compact chip', () => {
        expect(chip).to.exist;
      });

      it('should display the tool call name in the chip', () => {
        expect(nameText).to.equal('A2A Agent Call: Cluster Health Investigation');
      });

      it('should display the formatted duration in minutes and seconds', () => {
        expect(elapsedText).to.equal('3m5s');
      });

      it('should show the check mark icon for completed', () => {
        expect(iconText).to.equal('✅');
      });

      describe('when inspected by clicking the chip', () => {
        let detailText: string;

        beforeEach(async () => {
          (chip as HTMLElement).click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          detailText = modal?.shadowRoot?.querySelector('.tool-call-detail')?.textContent ?? '';
        });

        it('should display the completion detail text in the modal', () => {
          expect(detailText).to.contain('All nodes ready');
        });
      });
    });

    describe('when a long-running tool call has failed', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let iconText: string;
      let elapsedText: string;
      const nowMs = Date.now();
      const failedToolCall: ToolCallState = {
        toolCallId: 'tc-long-fail',
        title: 'A2A Agent Call: Host Remediation',
        status: 'failed',
        kind: 'other',
        detail: 'Error: SSH connection timed out',
        startedAtMs: nowMs - 95_000,
        completedAtMs: nowMs,
      };

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-long-fail"
            .sender=${'assistant'}
            content="Failed"
            .toolCalls=${[failedToolCall]}
          ></chat-message-bubble>
        `);
        chip = el.shadowRoot!.querySelector('.tool-call-chip.failed');
        iconText = chip?.querySelector('.status-icon')?.textContent?.trim() ?? '';
        elapsedText = chip?.querySelector('.tool-call-elapsed')?.textContent?.trim() ?? '';
      });

      it('should render a compact failed chip', () => {
        expect(chip).to.exist;
      });

      it('should show the cross mark icon for failed', () => {
        expect(iconText).to.equal('❌');
      });

      it('should format the elapsed duration', () => {
        expect(elapsedText).to.equal('1m35s');
      });

      describe('when inspected by clicking the failed chip', () => {
        let dialogFailed: boolean;
        let detailText: string;

        beforeEach(async () => {
          (chip as HTMLElement).click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          const dialog = getToolModalDialog(el);
          dialogFailed = Boolean(dialog?.open && dialog.classList.contains('failed'));
          detailText = modal?.shadowRoot?.querySelector('.tool-call-detail')?.textContent ?? '';
        });

        it('should apply failed styling to the modal dialog', () => {
          expect(dialogFailed).to.equal(true);
        });

        it('should display the error detail text', () => {
          expect(detailText).to.contain('SSH connection timed out');
        });
      });
    });

    describe('when a short-completed task has a sibling live tool call keeping the timer ticking', () => {
      let el: ChatMessageBubble;
      let clock: SinonFakeTimers;
      let completedElapsedBefore: string;
      let completedElapsedAfter: string;
      let liveElapsedAfter: string;

      beforeEach(async () => {
        clock = useFakeTimers({ now: 1_700_000_000_000 });
        const shortCompleted: ToolCallState = {
          toolCallId: 'tc-short',
          title: 'Quick Read',
          status: 'completed',
          kind: 'read',
          detail: '/path/file.ts',
          startedAtMs: Date.now() - 2000,
          completedAtMs: Date.now(),
        };
        const liveInProgress: ToolCallState = {
          toolCallId: 'tc-live',
          title: 'Long Search',
          status: 'in_progress',
          kind: 'search',
          detail: 'query: test',
          startedAtMs: Date.now(),
          completedAtMs: null,
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-sibling"
            .sender=${'assistant'}
            content="Working"
            .toolCalls=${[shortCompleted, liveInProgress]}
          ></chat-message-bubble>
        `);
        completedElapsedBefore = el.shadowRoot!.querySelector('.tool-call-chip[data-tool-call-id="tc-short"] .tool-call-elapsed')?.textContent?.trim() ?? '';
        await clock.tickAsync(35_000);
        await el.updateComplete;
        completedElapsedAfter = el.shadowRoot!.querySelector('.tool-call-chip[data-tool-call-id="tc-short"] .tool-call-elapsed')?.textContent?.trim() ?? '';
        liveElapsedAfter = el.shadowRoot!.querySelector('.tool-call-chip[data-tool-call-id="tc-live"] .tool-call-elapsed')?.textContent?.trim() ?? '';
      });

      afterEach(() => {
        clock.restore();
      });

      it('should keep the completed tool call duration frozen', () => {
        expect(completedElapsedBefore).to.equal('2s');
        expect(completedElapsedAfter).to.equal('2s');
      });

      it('should advance the live tool call elapsed time', () => {
        expect(liveElapsedAfter).to.equal('35s');
      });
    });

    describe('when a completed tool call has no completion timestamp', () => {
      let el: ChatMessageBubble;
      let elapsedEl: Element | null;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tc-no-completed-at"
            .sender=${'assistant'}
            content="Done"
            .toolCalls=${[{
              toolCallId: 'tc-no-end',
              title: 'Historical Read',
              status: 'completed',
              kind: 'read',
              detail: '',
              startedAtMs: Date.now() - 5000,
              completedAtMs: null,
            }]}
          ></chat-message-bubble>
        `);
        elapsedEl = el.shadowRoot!.querySelector('.tool-call-chip .tool-call-elapsed');
      });

      it('should omit the duration indicator', () => {
        expect(elapsedEl).to.not.exist;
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
            .sender=${'assistant'}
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
        let liveChip: Element | null;

        beforeEach(async () => {
          el.toolCalls = [{ ...liveToolCall, status: 'completed' }];
          await el.updateComplete;
          liveChip = el.shadowRoot!.querySelector('.tool-call-chip.live');
        });

        it('should no longer mark the chip as live', () => {
          expect(liveChip).to.not.exist;
        });
      });
    });

    describe('when a live tool call has no startedAtMs (historical, not replayed with a timestamp)', () => {
      let el: ChatMessageBubble;
      let chip: Element | null;
      let elapsedEl: Element | null;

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
            .sender=${'assistant'}
            content="Tool running"
            .toolCalls=${[toolCallWithoutStart]}
          ></chat-message-bubble>
        `);
        await el.updateComplete;
        chip = el.shadowRoot!.querySelector('.tool-call-chip.live');
        elapsedEl = el.shadowRoot!.querySelector('.tool-call-elapsed');
      });

      it('should still render the live chip', () => {
        expect(chip).to.exist;
      });

      it('should not render an elapsed indicator (avoids "NaNs")', () => {
        expect(elapsedEl).to.not.exist;
      });
    });

    describe('when connected with only completed tool calls', () => {
      let el: ChatMessageBubble;
      let liveChip: Element | null;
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
            .sender=${'assistant'}
            content="Tool done"
            .toolCalls=${[completedToolCall]}
          ></chat-message-bubble>
        `);
        await el.updateComplete;
        liveChip = el.shadowRoot!.querySelector('.tool-call-chip.live');
      });

      it('should not show a live chip', () => {
        expect(liveChip).to.not.exist;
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
            .sender=${'assistant'}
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
            .sender=${'assistant'}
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
            .sender=${'assistant'}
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

  describe('per-call tool detail modal', () => {
    describe('when multiple completed tool calls carry JSON arguments and results', () => {
      let el: ChatMessageBubble;
      let detailsEl: HTMLDetailsElement;
      let firstChip: HTMLButtonElement;
      let secondChip: HTMLButtonElement;
      let modalOpenBefore: boolean;
      let inlineInspectorBefore: Element | null;
      let firstChipHasPopup: string | null;

      beforeEach(async () => {
        const nowMs = 1_700_000_005_000;
        const toolCalls: ToolCallState[] = [
          {
            toolCallId: 'tc-inspect-1',
            title: 'read_page',
            status: 'completed',
            kind: 'read',
            detail: 'home',
            arguments: '{"page":"home","includeFrontmatter":true}',
            result: '{"title":"Home Page"}',
            startedAtMs: nowMs - 500,
            completedAtMs: nowMs,
          },
          {
            toolCallId: 'tc-inspect-2',
            title: 'search_wiki',
            status: 'completed',
            kind: 'search',
            detail: 'batteries',
            arguments: '{"query":"batteries"}',
            result: '{"hits":4}',
            startedAtMs: nowMs - 200,
            completedAtMs: nowMs,
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-inspect"
            .sender=${'assistant'}
            content="Read it."
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        detailsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.tools-disclosure')!;
        detailsEl.open = true;
        await el.updateComplete;
        firstChip = el.shadowRoot!.querySelector<HTMLButtonElement>('.tool-call-chip.expandable[data-tool-call-id="tc-inspect-1"]')!;
        secondChip = el.shadowRoot!.querySelector<HTMLButtonElement>('.tool-call-chip.expandable[data-tool-call-id="tc-inspect-2"]')!;
        modalOpenBefore = getToolModalDialog(el)?.open ?? false;
        inlineInspectorBefore = el.shadowRoot!.querySelector('.tool-call-inspector');
        firstChipHasPopup = firstChip.getAttribute('aria-haspopup');
      });

      it('should mark expandable chips with aria-haspopup="dialog"', () => {
        expect(firstChipHasPopup).to.equal('dialog');
      });

      it('should keep the modal closed before activation', () => {
        expect(modalOpenBefore).to.equal(false);
      });

      it('should never render an inline tool-call inspector', () => {
        expect(inlineInspectorBefore).to.not.exist;
      });

      describe('when the first chip is clicked', () => {
        let dialogOpen: boolean;
        let inlineInspector: Element | null;
        let modalTitle: string;
        let modalGlyph: string;
        let modalStatus: string;
        let modalStartAttr: string | null;
        let modalDuration: string;
        let argsText: string;
        let outputText: string;
        let detailText: string;
        let modalText: string;
        let focusMovedIntoModal: boolean;

        beforeEach(async () => {
          firstChip.focus();
          firstChip.click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          const dialog = getToolModalDialog(el);
          dialogOpen = dialog?.open ?? false;
          inlineInspector = el.shadowRoot!.querySelector('.tool-call-inspector');
          modalTitle = modal?.shadowRoot?.querySelector('.dialog-title')?.textContent?.trim() ?? '';
          modalGlyph = modal?.shadowRoot?.querySelector('.kind-glyph')?.textContent?.trim() ?? '';
          modalStatus = modal?.shadowRoot?.querySelector('.status-badge')?.textContent?.trim() ?? '';
          modalStartAttr = modal?.shadowRoot?.querySelector('.tool-call-start-time')?.getAttribute('datetime') ?? null;
          modalDuration = modal?.shadowRoot?.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';
          argsText = modal?.shadowRoot?.querySelector('.tool-call-arguments')?.textContent ?? '';
          outputText = modal?.shadowRoot?.querySelector('.tool-call-output')?.textContent ?? '';
          detailText = modal?.shadowRoot?.querySelector('.tool-call-detail')?.textContent ?? '';
          modalText = dialog?.textContent ?? '';
          focusMovedIntoModal = Boolean(
            dialog && modal?.shadowRoot?.activeElement && dialog.contains(modal.shadowRoot.activeElement),
          );
        });

        it('should open the modal dialog', () => {
          expect(dialogOpen).to.equal(true);
        });

        it('should not render an inline inspector', () => {
          expect(inlineInspector).to.not.exist;
        });

        it('should move focus into the modal dialog', () => {
          expect(focusMovedIntoModal).to.equal(true);
        });

        it('should display the selected call title', () => {
          expect(modalTitle).to.equal('read_page');
        });

        it('should display the selected call kind glyph', () => {
          expect(modalGlyph).to.equal('📄');
        });

        it('should display the call status', () => {
          expect(modalStatus).to.contain('Completed');
        });

        it('should display the call timing', () => {
          expect(modalStartAttr).to.equal(new Date(1_700_000_004_500).toISOString());
          expect(modalDuration).to.equal('500ms');
        });

        it('should pretty-print JSON arguments', () => {
          expect(argsText).to.contain('"page": "home"');
        });

        it('should display the tool result', () => {
          expect(outputText).to.contain('"title": "Home Page"');
        });

        it('should preserve distinct tool detail in the modal', () => {
          expect(detailText).to.equal('home');
        });

        it('should exclude sibling call payloads', () => {
          expect(modalText).to.not.contain('search_wiki');
          expect(modalText).to.not.contain('"query": "batteries"');
        });

        describe('when the header close button is clicked', () => {
          let dialogOpenAfter: boolean;
          let activeElAfter: Element | null;

          beforeEach(async () => {
            const modal = getToolModal(el)!;
            modal.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-close-btn')!.click();
            await modal.updateComplete;
            await el.updateComplete;
            dialogOpenAfter = getToolModalDialog(el)?.open ?? false;
            activeElAfter = el.shadowRoot!.activeElement;
          });

          it('should close the modal dialog', () => {
            expect(dialogOpenAfter).to.equal(false);
          });

          it('should return focus to the originating chip', () => {
            expect(activeElAfter).to.equal(firstChip);
          });
        });

        describe('when the footer close button is clicked', () => {
          let dialogOpenAfter: boolean;
          let activeElAfter: Element | null;

          beforeEach(async () => {
            const modal = getToolModal(el)!;
            modal.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-footer-close-btn')!.click();
            await modal.updateComplete;
            await el.updateComplete;
            dialogOpenAfter = getToolModalDialog(el)?.open ?? false;
            activeElAfter = el.shadowRoot!.activeElement;
          });

          it('should close the modal dialog', () => {
            expect(dialogOpenAfter).to.equal(false);
          });

          it('should return focus to the originating chip', () => {
            expect(activeElAfter).to.equal(firstChip);
          });
        });

        describe('when the backdrop is clicked', () => {
          let dialogOpenAfter: boolean;
          let activeElAfter: Element | null;

          beforeEach(async () => {
            const modal = getToolModal(el)!;
            const dialog = getToolModalDialog(el)!;
            dialog.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
            dialog.dispatchEvent(new MouseEvent('click', { bubbles: true }));
            await modal.updateComplete;
            await el.updateComplete;
            dialogOpenAfter = dialog.open;
            activeElAfter = el.shadowRoot!.activeElement;
          });

          it('should close the modal dialog', () => {
            expect(dialogOpenAfter).to.equal(false);
          });

          it('should return focus to the originating chip', () => {
            expect(activeElAfter).to.equal(firstChip);
          });
        });

        describe('when Escape is pressed', () => {
          let dialogOpenAfter: boolean;
          let activeElAfter: Element | null;

          beforeEach(async () => {
            const modal = getToolModal(el)!;
            const dialog = getToolModalDialog(el)!;
            dialog.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
            await modal.updateComplete;
            await el.updateComplete;
            dialogOpenAfter = dialog.open;
            activeElAfter = el.shadowRoot!.activeElement;
          });

          it('should close the modal dialog', () => {
            expect(dialogOpenAfter).to.equal(false);
          });

          it('should return focus to the originating chip', () => {
            expect(activeElAfter).to.equal(firstChip);
          });
        });

        describe('when native dialog cancel event fires', () => {
          let dialogOpenAfter: boolean;
          let activeElAfter: Element | null;

          beforeEach(async () => {
            const modal = getToolModal(el)!;
            const dialog = getToolModalDialog(el)!;
            dialog.dispatchEvent(new Event('cancel', { cancelable: true }));
            await modal.updateComplete;
            await el.updateComplete;
            dialogOpenAfter = dialog.open;
            activeElAfter = el.shadowRoot!.activeElement;
          });

          it('should close the modal dialog', () => {
            expect(dialogOpenAfter).to.equal(false);
          });

          it('should return focus to the originating chip', () => {
            expect(activeElAfter).to.equal(firstChip);
          });
        });
      });

      describe('when the second chip is clicked', () => {
        let modalTitle: string;
        let argsText: string;
        let modalText: string;

        beforeEach(async () => {
          secondChip.click();
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          modalTitle = modal?.shadowRoot?.querySelector('.dialog-title')?.textContent?.trim() ?? '';
          argsText = modal?.shadowRoot?.querySelector('.tool-call-arguments')?.textContent ?? '';
          modalText = getToolModalDialog(el)?.textContent ?? '';
        });

        it('should display the second call only', () => {
          expect(modalTitle).to.equal('search_wiki');
          expect(argsText).to.contain('"query": "batteries"');
          expect(modalText).to.not.contain('read_page');
        });
      });

      describe('when Enter is pressed on a focused chip', () => {
        let dialogOpen: boolean;
        let modalTitle: string;

        beforeEach(async () => {
          firstChip.focus();
          firstChip.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          dialogOpen = getToolModalDialog(el)?.open ?? false;
          modalTitle = modal?.shadowRoot?.querySelector('.dialog-title')?.textContent?.trim() ?? '';
        });

        it('should open the modal for that tool call', () => {
          expect(dialogOpen).to.equal(true);
          expect(modalTitle).to.equal('read_page');
        });
      });

      describe('when Space is pressed on a focused chip', () => {
        let dialogOpen: boolean;
        let modalTitle: string;

        beforeEach(async () => {
          secondChip.focus();
          secondChip.dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true }));
          await el.updateComplete;
          const modal = getToolModal(el);
          await modal?.updateComplete;
          dialogOpen = getToolModalDialog(el)?.open ?? false;
          modalTitle = modal?.shadowRoot?.querySelector('.dialog-title')?.textContent?.trim() ?? '';
        });

        it('should open the modal for that tool call', () => {
          expect(dialogOpen).to.equal(true);
          expect(modalTitle).to.equal('search_wiki');
        });
      });
    });

    describe('when a live tool call updates while its modal is open', () => {
      let el: ChatMessageBubble;
      let clock: SinonFakeTimers;
      let statusInitial: string;
      let elapsedAfterTick: string;
      let statusFinal: string;
      let argsFinal: string;
      let resultFinal: string;
      let durationFinal: string;
      let stillOpen: boolean;

      beforeEach(async () => {
        clock = useFakeTimers({ now: 1_700_000_000_000 });
        try {
          const runningCall: ToolCallState = {
            toolCallId: 'tc-live-stream',
            title: 'SemanticSearch',
            status: 'in_progress',
            kind: 'search',
            detail: 'querying index',
            arguments: '{"query":"bat',
            startedAtMs: 1_700_000_000_000,
            completedAtMs: null,
          };
          el = await fixture(html`
            <chat-message-bubble
              message-id="msg-live-modal"
              .sender=${'assistant'}
              content=""
              .toolCalls=${[runningCall]}
            ></chat-message-bubble>
          `);
          const detailsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.tools-disclosure')!;
          detailsEl.open = true;
          await el.updateComplete;
          el.shadowRoot!.querySelector<HTMLButtonElement>('.tool-call-chip.expandable')!.click();
          await el.updateComplete;
          const modal = getToolModal(el);
          if (!modal) {
            throw new Error('Expected chat-tool-call-dialog to exist');
          }
          await modal.updateComplete;

          statusInitial = modal.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';

          await clock.tickAsync(3000);
          await el.updateComplete;
          await modal.updateComplete;
          elapsedAfterTick = modal.shadowRoot!.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';

          // Simulate page-chat-panel mutating the existing object in place and cloning the array
          runningCall.arguments = '{"query":"batteries"}';
          runningCall.status = 'completed';
          runningCall.result = '{"hits":3}';
          runningCall.completedAtMs = 1_700_000_003_200;
          el.toolCalls = [...el.toolCalls];
          await el.updateComplete;
          await modal.updateComplete;

          stillOpen = getToolModalDialog(el)?.open ?? false;
          statusFinal = modal.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';
          argsFinal = modal.shadowRoot!.querySelector('.tool-call-arguments')?.textContent ?? '';
          resultFinal = modal.shadowRoot!.querySelector('.tool-call-output')?.textContent ?? '';
          durationFinal = modal.shadowRoot!.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';
        } finally {
          clock.restore();
        }
      });

      it('should initially show running status', () => {
        expect(statusInitial).to.contain('Running');
      });

      it('should tick elapsed time live inside the open modal', () => {
        expect(elapsedAfterTick).to.equal('3s');
      });

      it('should keep the modal open after completion arrives', () => {
        expect(stillOpen).to.equal(true);
      });

      it('should reflect streamed completion status', () => {
        expect(statusFinal).to.contain('Completed');
      });

      it('should reflect streamed arguments', () => {
        expect(argsFinal).to.contain('"query": "batteries"');
      });

      it('should reflect streamed result', () => {
        expect(resultFinal).to.contain('"hits": 3');
      });

      it('should reflect final completed duration', () => {
        expect(durationFinal).to.equal('3s');
      });
    });

    describe('when the inspected tool call disappears from toolCalls while open', () => {
      let el: ChatMessageBubble;
      let dialogOpenAfterRemoval: boolean;
      let dialogOpenAfterReappear: boolean;

      beforeEach(async () => {
        const goneCall: ToolCallState = {
          toolCallId: 'tc-gone',
          title: 'ReadPage',
          status: 'completed',
          kind: 'read',
          detail: 'home',
          arguments: '{"page":"home"}',
          startedAtMs: 1_700_000_000_000,
          completedAtMs: 1_700_000_000_200,
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-disappear"
            .sender=${'assistant'}
            content=""
            .toolCalls=${[goneCall]}
          ></chat-message-bubble>
        `);
        el.shadowRoot!.querySelector<HTMLButtonElement>('.tool-call-chip.expandable')!.click();
        await el.updateComplete;
        await getToolModal(el)?.updateComplete;

        el.toolCalls = [{
          toolCallId: 'tc-other',
          title: 'Other',
          status: 'completed',
          kind: 'read',
          detail: 'other',
          startedAtMs: 1_700_000_000_000,
          completedAtMs: 1_700_000_000_300,
        }];
        await el.updateComplete;
        await getToolModal(el)?.updateComplete;
        dialogOpenAfterRemoval = getToolModalDialog(el)?.open ?? false;

        // Re-introducing the same toolCallId (e.g., snapshot replay) must not
        // spontaneously re-open the previously dismissed modal.
        el.toolCalls = [goneCall];
        await el.updateComplete;
        await getToolModal(el)?.updateComplete;
        dialogOpenAfterReappear = getToolModalDialog(el)?.open ?? false;
      });

      it('should close the modal cleanly', () => {
        expect(dialogOpenAfterRemoval).to.equal(false);
      });

      it('should not spontaneously reopen if the toolCallId later reappears', () => {
        expect(dialogOpenAfterReappear).to.equal(false);
      });
    });

    describe('when a tool call has whitespace-only payload fields', () => {
      let el: ChatMessageBubble;
      let expandableChip: Element | null;
      let plainChip: HTMLElement | null;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-ws-payload"
            .sender=${'assistant'}
            content="Done."
            .toolCalls=${[{
              toolCallId: 'tc-ws',
              title: 'noop',
              status: 'completed',
              kind: 'other',
              detail: '   \n  ',
              arguments: '  ',
              result: '\t',
              startedAtMs: 0,
              completedAtMs: null,
            }]}
          ></chat-message-bubble>
        `);
        expandableChip = el.shadowRoot!.querySelector('.tool-call-chip.expandable');
        plainChip = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-chip');
      });

      it('should render a non-activatable span chip', () => {
        expect(plainChip).to.exist;
        expect(plainChip!.tagName.toLowerCase()).to.equal('span');
        expect(expandableChip).to.not.exist;
      });

      describe('when the non-activatable chip is clicked', () => {
        let modalOpenAfterClick: boolean;

        beforeEach(async () => {
          plainChip?.click();
          await el.updateComplete;
          modalOpenAfterClick = getToolModalDialog(el)?.open ?? false;
        });

        it('should keep the modal closed', () => {
          expect(modalOpenAfterClick).to.equal(false);
        });
      });
    });

    describe('when an expandable tool call has undefined detail at runtime', () => {
      let el: ChatMessageBubble;
      let dialogOpen: boolean;
      let detailSection: Element | null;

      beforeEach(async () => {
        const toolCall = {
          toolCallId: 'tc-undef-detail',
          title: 'read_page',
          status: 'completed',
          kind: 'read',
          detail: undefined as unknown as string,
          arguments: '{"page":"home"}',
          startedAtMs: 0,
          completedAtMs: null,
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-undef-detail"
            .sender=${'assistant'}
            content="Done."
            .toolCalls=${[toolCall]}
          ></chat-message-bubble>
        `);
        const chip = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-chip.expandable')!;
        chip.click();
        await el.updateComplete;
        const modal = getToolModal(el);
        await modal?.updateComplete;
        dialogOpen = getToolModalDialog(el)?.open ?? false;
        detailSection = modal?.shadowRoot?.querySelector('.tool-call-detail') ?? null;
      });

      it('should open the modal without throwing', () => {
        expect(dialogOpen).to.equal(true);
      });

      it('should omit the detail section', () => {
        expect(detailSection).to.not.exist;
      });
    });

    describe('when a failed tool call carries an error message', () => {
      let el: ChatMessageBubble;
      let dialogFailed: boolean;
      let errText: string;

      beforeEach(async () => {
        const nowMs = Date.now();
        const toolCalls: ToolCallState[] = [
          {
            toolCallId: 'tc-err-1',
            title: 'edit_page',
            status: 'failed',
            kind: 'edit',
            detail: '',
            arguments: '{"page":"secret"}',
            errorMessage: 'permission denied',
            startedAtMs: nowMs - 300,
            completedAtMs: nowMs,
          },
        ];
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-err"
            .sender=${'assistant'}
            content="Failed."
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        const chip = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-chip.expandable')!;
        chip.click();
        await el.updateComplete;
        const modal = getToolModal(el);
        await modal?.updateComplete;
        const dialog = getToolModalDialog(el);
        dialogFailed = Boolean(dialog?.open && dialog.classList.contains('failed'));
        errText = modal?.shadowRoot?.querySelector('.tool-call-error')?.textContent ?? '';
      });

      it('should apply failed styling to the modal dialog', () => {
        expect(dialogFailed).to.equal(true);
      });

      it('should render the error message section', () => {
        expect(errText).to.equal('permission denied');
      });
    });
  });

  describe('collapsible reasoning channel', () => {
    describe('when native AG-UI reasoning is present alongside renderedHtml', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-reason"
            .sender=${'assistant'}
            .reasoning=${'Let me check the page.'}
            .renderedHtml=${'<p>Here is the answer.</p>'}
          ></chat-message-bubble>
        `);
      });

      it('should render the dedicated reasoning channel collapsed by default', () => {
        const channel = el.shadowRoot!.querySelector<HTMLDetailsElement>('.reasoning-channel');
        expect(channel).to.exist;
        expect(channel!.open).to.be.false;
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
            .sender=${'assistant'}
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
      let channel: HTMLDetailsElement | null;
      let summaryText: string;
      let contentEl: Element | null;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-reason-only"
            .sender=${'assistant'}
            .reasoning=${'Checking pantry frontmatter'}
          ></chat-message-bubble>
        `);
        channel = el.shadowRoot!.querySelector<HTMLDetailsElement>('.reasoning-channel');
        summaryText = channel?.querySelector('.reasoning-summary')?.textContent?.trim() ?? '';
        contentEl = el.shadowRoot!.querySelector('.content');
      });

      it('should start collapsed even while streaming with a Thinking summary', () => {
        expect(channel).to.exist;
        expect(channel!.open).to.equal(false);
        expect(summaryText).to.equal('💭 Thinking…');
      });

      it('should not render an empty .content node', () => {
        expect(contentEl).to.be.null;
      });
    });

    describe('when message holds only a placeholder for pre-text tool calls', () => {
      let el: ChatMessageBubble;
      let contentEl: Element | null;
      let chipName: string;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-tool-only"
            .sender=${'assistant'}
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
        contentEl = el.shadowRoot!.querySelector('.content');
        chipName = el.shadowRoot!.querySelector('.tool-call-chip .tool-call-name')?.textContent?.trim() ?? '';
      });

      it('should render the live tool call inside the tools section without an empty .content container', () => {
        expect(contentEl).to.be.null;
        expect(chipName).to.equal('GetFrontmatter');
      });
    });
  });

  describe('memories injected disclosure', () => {
    describe('when injectedMemories is null', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-no-mem"
            .sender=${'assistant'}
            .renderedHtml=${'<p>Regular answer without search.</p>'}
            .injectedMemories=${null}
          ></chat-message-bubble>
        `);
      });

      it('should not render the memories disclosure', () => {
        expect(el.shadowRoot!.querySelector('.memories-disclosure')).to.be.null;
      });
    });

    describe('when harness-injected memories are present alongside model tool calls', () => {
      let el: ChatMessageBubble;
      let longChunk: string;
      let detailsEl: HTMLDetailsElement | null;
      let chips: NodeListOf<Element>;

      beforeEach(async () => {
        longChunk = 'AA and AAA batteries live in the kitchen junk drawer. '.repeat(25);
        const injectedMemories: InjectedMemoriesState = {
          query: 'where are batteries',
          indexReady: true,
          isError: false,
          error: '',
          chunks: [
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
        };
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
            .sender=${'assistant'}
            .renderedHtml=${'<p>Batteries are in the kitchen junk drawer.</p>'}
            .injectedMemories=${injectedMemories}
            .toolCalls=${toolCalls}
          ></chat-message-bubble>
        `);
        detailsEl = el.shadowRoot!.querySelector<HTMLDetailsElement>('.memories-disclosure');
        chips = el.shadowRoot!.querySelectorAll('.tool-call-chip');
      });

      it('should render the memories disclosure collapsed by default', () => {
        expect(detailsEl).to.exist;
        expect(detailsEl!.open).to.equal(false);
      });

      it('should show the injected chunk count and search query preview in the summary', () => {
        expect(detailsEl!.querySelector('.memories-label')?.textContent).to.contain('Memories (2 injected)');
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('where are batteries');
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('Household Batteries');
      });

      it('should keep model-initiated SemanticSearch tool calls as ordinary tool chips in the tools section', () => {
        expect(chips).to.have.lengthOf(2);
        expect(chips[0]?.getAttribute('title')).to.contain('SemanticSearch');
        expect(chips[1]?.getAttribute('title')).to.contain('ReadPage');
      });

      describe('when expanded by the user', () => {
        let itemEls: NodeListOf<Element>;

        beforeEach(async () => {
          detailsEl!.open = true;
          await el.updateComplete;
          itemEls = el.shadowRoot!.querySelectorAll('.memory-item');
        });

        it('should display the pre-inference search query text', () => {
          expect(el.shadowRoot!.querySelector('.memory-query')?.textContent).to.equal('where are batteries');
        });

        it('should list every injected chunk with rank, title link, id, heading path, score, and full untruncated chunk text', () => {
          expect(itemEls).to.have.lengthOf(2);
          expect(itemEls[0]!.querySelector('.memory-rank')?.textContent).to.equal('#1');
          expect(itemEls[0]!.querySelector<HTMLAnchorElement>('.memory-title')?.textContent).to.equal('Household Batteries');
          expect(itemEls[0]!.querySelector<HTMLAnchorElement>('.memory-title')?.getAttribute('href')).to.equal('/household_batteries#batteries');
          expect(itemEls[0]!.querySelector('.memory-id')?.textContent).to.equal('household_batteries');
          expect(itemEls[0]!.querySelector('.memory-path')?.textContent).to.equal('Storage › Batteries');
          expect(itemEls[0]!.querySelector('.memory-score')?.textContent).to.equal('score 0.874');
          expect(itemEls[0]!.querySelector('.memory-chunk')?.textContent).to.equal(longChunk);
          expect(itemEls[1]!.querySelector('.memory-rank')?.textContent).to.equal('#2');
          expect(itemEls[1]!.querySelector('.memory-chunk')?.textContent).to.equal('Spare 9V batteries are in bin B3 on the west shelf.');
        });
      });
    });

    describe('when the pre-inference search ran while the semantic index is backfilling', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const injectedMemories: InjectedMemoriesState = {
          query: 'holiday trash delay schedule',
          indexReady: false,
          isError: false,
          error: '',
          chunks: [],
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-backfill"
            .sender=${'assistant'}
            .renderedHtml=${'<p>Answer while index backfills.</p>'}
            .injectedMemories=${injectedMemories}
          ></chat-message-bubble>
        `);
      });

      it('should render a single disclosure showing zero results and index backfilling badge', () => {
        expect(el.shadowRoot!.querySelectorAll('.memories-disclosure')).to.have.lengthOf(1);
        expect(el.shadowRoot!.querySelector('.memories-label')?.textContent).to.contain('Memories (0 results)');
        expect(el.shadowRoot!.querySelectorAll('.memories-payload')).to.have.lengthOf(1);
        expect(el.shadowRoot!.querySelector('.memory-badge.warn')?.textContent).to.equal('index backfilling');
        expect(el.shadowRoot!.querySelector('.memory-empty')?.textContent).to.contain('Pre-inference search returned 0 results — no memories injected.');
      });
    });

    describe('when the pre-inference search fails with an error', () => {
      let el: ChatMessageBubble;

      beforeEach(async () => {
        const injectedMemories: InjectedMemoriesState = {
          query: 'failing query',
          isError: true,
          error: 'FAILED_PRECONDITION: semantic search is disabled',
          chunks: [],
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-err"
            .sender=${'assistant'}
            .renderedHtml=${'<p>I fell back to keyword search.</p>'}
            .injectedMemories=${injectedMemories}
          ></chat-message-bubble>
        `);
      });

      it('should label the summary as an error and display the error text', () => {
        expect(el.shadowRoot!.querySelector('.memories-label')?.textContent).to.contain('Memories (error)');
        expect(el.shadowRoot!.querySelector('.memory-error')?.textContent).to.equal('FAILED_PRECONDITION: semantic search is disabled');
      });
    });

    describe('when the pre-inference search ran with zero hits', () => {
      let el: ChatMessageBubble;
      let detailsEl: HTMLDetailsElement | null;

      beforeEach(async () => {
        const injectedMemories: InjectedMemoriesState = {
          query: 'obscure topic with no hits',
          indexReady: true,
          isError: false,
          error: '',
          chunks: [],
        };
        el = await fixture(html`
          <chat-message-bubble
            message-id="msg-mem-zero"
            .sender=${'assistant'}
            .renderedHtml=${'<p>Here is my answer.</p>'}
            .injectedMemories=${injectedMemories}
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

      it('should show the search query in the summary preview', () => {
        expect(detailsEl!.querySelector('.memories-preview')?.textContent).to.contain('obscure topic with no hits');
      });

      it('should display the empty-hits note in the body', () => {
        expect(el.shadowRoot!.querySelector('.memory-empty')?.textContent).to.contain('Pre-inference search returned 0 results — no memories injected.');
      });
    });
  });
});
