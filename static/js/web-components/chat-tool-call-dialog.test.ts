import { expect, fixture, html } from '@open-wc/testing';
import sinon from 'sinon';
import './chat-tool-call-dialog.js';
import {
  ChatToolCallDialog,
  formatStructuredPayload,
  formatToolDuration,
  formatToolStartTime,
  hasInspectablePayload,
  isLiveToolCallStatus,
  toolCallKindGlyph,
  toolCallStatusIcon,
  toolCallStatusLabel,
} from './chat-tool-call-dialog.js';
import type { ToolCallState } from './page-chat-panel.js';

describe('ChatToolCallDialog', () => {
  describe('formatting helpers', () => {
    describe('when formatting structured payloads', () => {
      let jsonObjectOut: string;
      let jsonArrayOut: string;
      let plainTextOut: string;
      let indentedPlainOut: string;
      let partialJsonOut: string;
      let whitespaceOut: string;

      beforeEach(() => {
        jsonObjectOut = formatStructuredPayload('{"page":"home","count":3}');
        jsonArrayOut = formatStructuredPayload('[1,{"a":"b"}]');
        plainTextOut = formatStructuredPayload('Exit code 1: permission denied');
        indentedPlainOut = formatStructuredPayload('  line 1\n    line 2');
        partialJsonOut = formatStructuredPayload('{"page":"ho');
        whitespaceOut = formatStructuredPayload('   \n\t  ');
      });

      it('should pretty-print JSON objects', () => {
        expect(jsonObjectOut).to.equal('{\n  "page": "home",\n  "count": 3\n}');
      });

      it('should pretty-print JSON arrays', () => {
        expect(jsonArrayOut).to.equal('[\n  1,\n  {\n    "a": "b"\n  }\n]');
      });

      it('should preserve plain text as-is', () => {
        expect(plainTextOut).to.equal('Exit code 1: permission denied');
      });

      it('should preserve leading indentation in plain text', () => {
        expect(indentedPlainOut).to.equal('  line 1\n    line 2');
      });

      it('should return incomplete streaming JSON as-is without throwing', () => {
        expect(partialJsonOut).to.equal('{"page":"ho');
      });

      it('should return empty string for whitespace-only input', () => {
        expect(whitespaceOut).to.equal('');
      });
    });

    describe('when inspecting status and kind helpers', () => {
      let livePending: boolean;
      let liveInProgress: boolean;
      let liveRunning: boolean;
      let liveCompleted: boolean;
      let iconCompleted: string;
      let iconFailed: string;
      let labelInProgress: string;
      let labelCompleted: string;
      let labelFailed: string;
      let labelPending: string;
      let labelCustom: string;
      let glyphSearch: string;
      let glyphUnknown: string;

      beforeEach(() => {
        livePending = isLiveToolCallStatus('pending');
        liveInProgress = isLiveToolCallStatus('in_progress');
        liveRunning = isLiveToolCallStatus('running');
        liveCompleted = isLiveToolCallStatus('completed');
        iconCompleted = toolCallStatusIcon('completed');
        iconFailed = toolCallStatusIcon('failed');
        labelInProgress = toolCallStatusLabel('in_progress');
        labelCompleted = toolCallStatusLabel('completed');
        labelFailed = toolCallStatusLabel('failed');
        labelPending = toolCallStatusLabel('pending');
        labelCustom = toolCallStatusLabel('queued');
        glyphSearch = toolCallKindGlyph('search');
        glyphUnknown = toolCallKindGlyph('other');
      });

      it('should identify pending as live', () => {
        expect(livePending).to.equal(true);
      });

      it('should identify in_progress as live', () => {
        expect(liveInProgress).to.equal(true);
      });

      it('should identify running as live', () => {
        expect(liveRunning).to.equal(true);
      });

      it('should not identify completed as live', () => {
        expect(liveCompleted).to.equal(false);
      });

      it('should return status icons', () => {
        expect(iconCompleted).to.equal('✅');
        expect(iconFailed).to.equal('❌');
      });

      it('should return human-readable status labels', () => {
        expect(labelPending).to.equal('Pending');
        expect(labelInProgress).to.equal('Running');
        expect(labelCompleted).to.equal('Completed');
        expect(labelFailed).to.equal('Failed');
        expect(labelCustom).to.equal('queued');
      });

      it('should return kind glyphs for recognized kinds only', () => {
        expect(glyphSearch).to.equal('🔍');
        expect(glyphUnknown).to.equal('');
      });
    });

    describe('when checking timing helpers', () => {
      let realStart: ReturnType<typeof formatToolStartTime>;
      let zeroStart: ReturnType<typeof formatToolStartTime>;
      let completedDuration: string;
      let subSecondDuration: string;
      let liveDuration: string;

      beforeEach(() => {
        const nowMs = 1_700_000_005_000;
        realStart = formatToolStartTime(1_700_000_000_000, nowMs);
        zeroStart = formatToolStartTime(0, nowMs);
        completedDuration = formatToolDuration(
          {
            toolCallId: 'tc-1',
            title: 'ReadPage',
            status: 'completed',
            kind: 'read',
            detail: '',
            startedAtMs: 1_700_000_000_000,
            completedAtMs: 1_700_000_002_500,
          },
          nowMs,
        );
        subSecondDuration = formatToolDuration(
          {
            toolCallId: 'tc-2',
            title: 'Fast',
            status: 'completed',
            kind: 'read',
            detail: '',
            startedAtMs: 1_700_000_000_000,
            completedAtMs: 1_700_000_000_340,
          },
          nowMs,
        );
        liveDuration = formatToolDuration(
          {
            toolCallId: 'tc-3',
            title: 'Live',
            status: 'in_progress',
            kind: 'execute',
            detail: '',
            startedAtMs: 1_700_000_000_000,
            completedAtMs: null,
          },
          nowMs,
        );
      });

      it('should return an ISO start timestamp for valid epoch values', () => {
        expect(realStart).to.not.be.null;
        expect(realStart!.iso).to.equal(new Date(1_700_000_000_000).toISOString());
      });

      it('should return a non-empty display start timestamp for valid epoch values', () => {
        expect(realStart).to.not.be.null;
        expect(realStart!.display.length).to.be.greaterThan(0);
      });

      it('should return null start time for missing or zero timestamps', () => {
        expect(zeroStart).to.be.null;
      });

      it('should format multi-second completed durations in seconds', () => {
        expect(completedDuration).to.equal('2s');
      });

      it('should format sub-second completed durations in milliseconds', () => {
        expect(subSecondDuration).to.equal('340ms');
      });

      it('should format live elapsed duration', () => {
        expect(liveDuration).to.equal('5s');
      });
    });

    describe('when checking payload presence', () => {
      let withArgs: boolean;
      let withDetailOnly: boolean;
      let withWhitespaceOnly: boolean;

      beforeEach(() => {
        withArgs = hasInspectablePayload({
          toolCallId: 'tc-a',
          title: 'T',
          status: 'completed',
          kind: '',
          detail: '',
          arguments: '{"k":1}',
          startedAtMs: 0,
          completedAtMs: null,
        });
        withDetailOnly = hasInspectablePayload({
          toolCallId: 'tc-b',
          title: 'T',
          status: 'completed',
          kind: '',
          detail: 'some detail',
          startedAtMs: 0,
          completedAtMs: null,
        });
        withWhitespaceOnly = hasInspectablePayload({
          toolCallId: 'tc-c',
          title: 'T',
          status: 'completed',
          kind: '',
          detail: '   ',
          arguments: '\n',
          result: '\t',
          errorMessage: ' ',
          startedAtMs: 0,
          completedAtMs: null,
        });
      });

      it('should return true for non-empty arguments', () => {
        expect(withArgs).to.equal(true);
      });

      it('should return true for non-empty detail', () => {
        expect(withDetailOnly).to.equal(true);
      });

      it('should return false for empty or whitespace-only payload fields', () => {
        expect(withWhitespaceOnly).to.equal(false);
      });
    });
  });

  describe('when closed by default', () => {
    let el: ChatToolCallDialog;
    let dialogEl: HTMLDialogElement | null;

    beforeEach(async () => {
      el = await fixture<ChatToolCallDialog>(html`<chat-tool-call-dialog></chat-tool-call-dialog>`);
      dialogEl = el.shadowRoot!.querySelector('dialog');
    });

    it('should be an instance of ChatToolCallDialog', () => {
      expect(el).to.be.instanceOf(ChatToolCallDialog);
    });

    it('should render a closed native dialog element', () => {
      expect(dialogEl).to.exist;
      expect(dialogEl!.open).to.equal(false);
    });
  });

  describe('when opened with a full completed tool call', () => {
    let el: ChatToolCallDialog;
    let dialogEl: HTMLDialogElement | null;
    let titleText: string;
    let glyphText: string;
    let statusText: string;
    let startTimeAttr: string | null;
    let durationText: string;
    let argsText: string;
    let resultText: string;
    let detailText: string;
    let errorEl: Element | null;
    let focusInsideDialog: boolean;
    let longValue: string;

    beforeEach(async () => {
      const startedAtMs = 1_700_000_000_000;
      const completedAtMs = 1_700_000_001_250;
      longValue = 'untruncated-segment-'.repeat(40);
      const toolCall: ToolCallState = {
        toolCallId: 'tc-full',
        title: 'ReadPage',
        status: 'completed',
        kind: 'read',
        detail: `read target: ${longValue}`,
        arguments: JSON.stringify({ identifier: 'grocery_list', includeFrontmatter: true }),
        result: JSON.stringify({ title: 'Grocery List', body: longValue }),
        startedAtMs,
        completedAtMs,
      };
      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .open=${true}
          .toolCall=${toolCall}
          .nowMs=${completedAtMs + 1000}
        ></chat-tool-call-dialog>
      `);
      await el.updateComplete;
      dialogEl = el.shadowRoot!.querySelector('dialog');
      titleText = el.shadowRoot!.querySelector('.dialog-title')?.textContent?.trim() ?? '';
      glyphText = el.shadowRoot!.querySelector('.kind-glyph')?.textContent?.trim() ?? '';
      statusText = el.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';
      startTimeAttr = el.shadowRoot!.querySelector('.tool-call-start-time')?.getAttribute('datetime') ?? null;
      durationText = el.shadowRoot!.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';
      argsText = el.shadowRoot!.querySelector('.tool-call-arguments')?.textContent ?? '';
      resultText = el.shadowRoot!.querySelector('.tool-call-output')?.textContent ?? '';
      detailText = el.shadowRoot!.querySelector('.tool-call-detail')?.textContent ?? '';
      errorEl = el.shadowRoot!.querySelector('.tool-call-error');
      focusInsideDialog = Boolean(dialogEl && el.shadowRoot!.activeElement && dialogEl.contains(el.shadowRoot!.activeElement));
    });

    afterEach(() => {
      el.open = false;
    });

    it('should open the native dialog', () => {
      expect(dialogEl!.open).to.equal(true);
    });

    it('should move focus into the modal dialog', () => {
      expect(focusInsideDialog).to.equal(true);
    });

    it('should render the tool name', () => {
      expect(titleText).to.equal('ReadPage');
    });

    it('should render the kind glyph', () => {
      expect(glyphText).to.equal('📄');
    });

    it('should render the status icon', () => {
      expect(statusText).to.contain('✅');
    });

    it('should render the status label', () => {
      expect(statusText).to.contain('Completed');
    });

    it('should render the start timestamp', () => {
      expect(startTimeAttr).to.equal(new Date(1_700_000_000_000).toISOString());
    });

    it('should render the completed duration', () => {
      expect(durationText).to.contain('1s');
    });

    it('should pretty-print JSON arguments without truncation', () => {
      expect(argsText).to.contain('"identifier": "grocery_list"');
      expect(argsText).to.contain('"includeFrontmatter": true');
    });

    it('should pretty-print JSON result without truncation', () => {
      expect(resultText).to.contain('"title": "Grocery List"');
      expect(resultText).to.contain(longValue);
    });

    it('should render the full detail without truncation', () => {
      expect(detailText).to.equal(`read target: ${longValue}`);
    });

    it('should omit the error section', () => {
      expect(errorEl).to.not.exist;
    });
  });

  describe('when opened with a tool call whose payload fields are all empty', () => {
    let el: ChatToolCallDialog;
    let emptyNoticeText: string;

    beforeEach(async () => {
      const emptyCall: ToolCallState = {
        toolCallId: 'tc-empty-fallback',
        title: 'NoPayload',
        status: 'completed',
        kind: 'other',
        detail: '',
        startedAtMs: 0,
        completedAtMs: null,
      };
      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .open=${true}
          .toolCall=${emptyCall}
        ></chat-tool-call-dialog>
      `);
      await el.updateComplete;
      emptyNoticeText = el.shadowRoot!.querySelector('.tool-call-empty')?.textContent?.trim() ?? '';
    });

    afterEach(() => {
      el.open = false;
    });

    it('should render the empty payload notice', () => {
      expect(emptyNoticeText).to.contain('No inspectable payload');
    });
  });

  describe('when result duplicates errorMessage and detail duplicates arguments', () => {
    let el: ChatToolCallDialog;
    let outputEl: Element | null;
    let detailEl: Element | null;
    let errorText: string;
    let argsText: string;

    beforeEach(async () => {
      const dedupCall: ToolCallState = {
        toolCallId: 'tc-dedup',
        title: 'WritePage',
        status: 'failed',
        kind: 'edit',
        detail: '{"page":"home"}',
        arguments: '{"page":"home"}',
        result: 'disk full',
        errorMessage: 'disk full',
        startedAtMs: 1_700_000_000_000,
        completedAtMs: 1_700_000_000_200,
      };
      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .open=${true}
          .toolCall=${dedupCall}
          .nowMs=${1_700_000_001_000}
        ></chat-tool-call-dialog>
      `);
      await el.updateComplete;
      outputEl = el.shadowRoot!.querySelector('.tool-call-output');
      detailEl = el.shadowRoot!.querySelector('.tool-call-detail');
      errorText = el.shadowRoot!.querySelector('.tool-call-error')?.textContent ?? '';
      argsText = el.shadowRoot!.querySelector('.tool-call-arguments')?.textContent ?? '';
    });

    afterEach(() => {
      el.open = false;
    });

    it('should render the error section', () => {
      expect(errorText).to.equal('disk full');
    });

    it('should omit the duplicate result section', () => {
      expect(outputEl).to.not.exist;
    });

    it('should render the arguments section', () => {
      expect(argsText).to.contain('"page": "home"');
    });

    it('should omit the duplicate detail section', () => {
      expect(detailEl).to.not.exist;
    });
  });

  describe('when opened with a failed tool call carrying plain text error and result', () => {
    let el: ChatToolCallDialog;
    let dialogEl: HTMLDialogElement | null;
    let statusText: string;
    let errorText: string;
    let resultText: string;

    beforeEach(async () => {
      const toolCall: ToolCallState = {
        toolCallId: 'tc-fail',
        title: 'EditPage',
        status: 'failed',
        kind: 'edit',
        detail: '',
        arguments: '{"page":"secret"}',
        result: 'partial stdout line 1\n  indented line 2',
        errorMessage: 'permission denied: read-only system page',
        startedAtMs: 1_700_000_000_000,
        completedAtMs: 1_700_000_000_450,
      };
      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .open=${true}
          .toolCall=${toolCall}
          .nowMs=${1_700_000_001_000}
        ></chat-tool-call-dialog>
      `);
      await el.updateComplete;
      dialogEl = el.shadowRoot!.querySelector('dialog');
      statusText = el.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';
      errorText = el.shadowRoot!.querySelector('.tool-call-error')?.textContent ?? '';
      resultText = el.shadowRoot!.querySelector('.tool-call-output')?.textContent ?? '';
    });

    afterEach(() => {
      el.open = false;
    });

    it('should mark the dialog with failed styling', () => {
      expect(dialogEl!.classList.contains('failed')).to.equal(true);
    });

    it('should show Failed status badge', () => {
      expect(statusText).to.contain('❌');
      expect(statusText).to.contain('Failed');
    });

    it('should render the errorMessage text as-is', () => {
      expect(errorText).to.equal('permission denied: read-only system page');
    });

    it('should render distinct plain-text result as-is', () => {
      expect(resultText).to.equal('partial stdout line 1\n  indented line 2');
    });
  });

  describe('when a running tool call updates while the modal is open', () => {
    let el: ChatToolCallDialog;
    let statusBefore: string;
    let durationBefore: string;
    let statusAfter: string;
    let durationAfter: string;
    let resultAfter: string;
    let argsAfter: string;
    let stillOpen: boolean;

    beforeEach(async () => {
      const startedAtMs = 1_700_000_000_000;
      const liveCall: ToolCallState = {
        toolCallId: 'tc-live-update',
        title: 'SemanticSearch',
        status: 'in_progress',
        kind: 'search',
        detail: 'searching wiki',
        arguments: '{"query":"bat',
        startedAtMs,
        completedAtMs: null,
      };
      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .open=${true}
          .toolCall=${liveCall}
          .nowMs=${startedAtMs + 2000}
        ></chat-tool-call-dialog>
      `);
      await el.updateComplete;
      statusBefore = el.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';
      durationBefore = el.shadowRoot!.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';

      // Mutate in place (mirroring page-chat-panel.ts) and re-assign the same reference
      liveCall.arguments = '{"query":"batteries"}';
      liveCall.status = 'completed';
      liveCall.result = '{"hits":2}';
      liveCall.completedAtMs = startedAtMs + 4200;
      el.toolCall = liveCall;
      el.nowMs = startedAtMs + 4200;
      await el.updateComplete;

      statusAfter = el.shadowRoot!.querySelector('.status-badge')?.textContent?.trim() ?? '';
      durationAfter = el.shadowRoot!.querySelector('.tool-call-timing-duration')?.textContent?.trim() ?? '';
      resultAfter = el.shadowRoot!.querySelector('.tool-call-output')?.textContent ?? '';
      argsAfter = el.shadowRoot!.querySelector('.tool-call-arguments')?.textContent ?? '';
      stillOpen = el.shadowRoot!.querySelector('dialog')?.open ?? false;
    });

    afterEach(() => {
      el.open = false;
    });

    it('should initially display the running status', () => {
      expect(statusBefore).to.contain('Running');
    });

    it('should initially display the elapsed time', () => {
      expect(durationBefore).to.contain('2s');
    });

    it('should remain open during updates', () => {
      expect(stillOpen).to.equal(true);
    });

    it('should update status to completed live', () => {
      expect(statusAfter).to.contain('Completed');
    });

    it('should update duration to final duration', () => {
      expect(durationAfter).to.contain('4s');
    });

    it('should pretty-print arguments once JSON completes', () => {
      expect(argsAfter).to.contain('"query": "batteries"');
    });

    it('should render the newly arrived result', () => {
      expect(resultAfter).to.contain('"hits": 2');
    });
  });

  describe('close paths and focus restoration', () => {
    let el: ChatToolCallDialog;
    let triggerBtn: HTMLButtonElement;
    let closeEventCount: number;
    let focusSpy: sinon.SinonSpy;

    const sampleCall: ToolCallState = {
      toolCallId: 'tc-close',
      title: 'ReadPage',
      status: 'completed',
      kind: 'read',
      detail: 'home',
      arguments: '{"page":"home"}',
      startedAtMs: 1_700_000_000_000,
      completedAtMs: 1_700_000_000_500,
    };

    beforeEach(async () => {
      closeEventCount = 0;
      triggerBtn = document.createElement('button');
      triggerBtn.textContent = 'Origin chip';
      document.body.appendChild(triggerBtn);
      triggerBtn.focus();

      el = await fixture<ChatToolCallDialog>(html`
        <chat-tool-call-dialog
          .toolCall=${sampleCall}
          .returnFocusTarget=${triggerBtn}
          @dialog-close=${() => {
            closeEventCount++;
          }}
        ></chat-tool-call-dialog>
      `);
      el.open = true;
      await el.updateComplete;
      focusSpy = sinon.spy(triggerBtn, 'focus');
    });

    afterEach(() => {
      sinon.restore();
      el.open = false;
      triggerBtn.remove();
    });

    describe('when clicking the header close button', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const closeBtn = el.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-close-btn')!;
        closeBtn.click();
        await el.updateComplete;
        dialogOpenAfter = el.shadowRoot!.querySelector('dialog')?.open ?? false;
      });

      it('should close the dialog', () => {
        expect(el.open).to.equal(false);
        expect(dialogOpenAfter).to.equal(false);
      });

      it('should dispatch dialog-close once', () => {
        expect(closeEventCount).to.equal(1);
      });

      it('should return focus to the originating target', () => {
        expect(focusSpy.callCount).to.equal(1);
      });
    });

    describe('when clicking the footer close button', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const footerCloseBtn = el.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-footer-close-btn')!;
        footerCloseBtn.click();
        await el.updateComplete;
        dialogOpenAfter = el.shadowRoot!.querySelector('dialog')?.open ?? false;
      });

      it('should close the dialog', () => {
        expect(el.open).to.equal(false);
        expect(dialogOpenAfter).to.equal(false);
      });

      it('should return focus to the originating target', () => {
        expect(focusSpy.callCount).to.equal(1);
      });
    });

    describe('when clicking the backdrop', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const dialog = el.shadowRoot!.querySelector('dialog')!;
        dialog.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
        dialog.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        await el.updateComplete;
        dialogOpenAfter = dialog.open;
      });

      it('should close the dialog', () => {
        expect(el.open).to.equal(false);
        expect(dialogOpenAfter).to.equal(false);
      });

      it('should return focus to the originating target', () => {
        expect(focusSpy.callCount).to.equal(1);
      });
    });

    describe('when clicking inside the modal content', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const content = el.shadowRoot!.querySelector<HTMLElement>('.content')!;
        content.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
        content.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        await el.updateComplete;
        dialogOpenAfter = el.shadowRoot!.querySelector('dialog')?.open ?? false;
      });

      it('should keep the dialog open', () => {
        expect(el.open).to.equal(true);
        expect(dialogOpenAfter).to.equal(true);
      });
    });

    describe('when dragging a text selection from content out to the backdrop', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const dialog = el.shadowRoot!.querySelector('dialog')!;
        const codeEl = el.shadowRoot!.querySelector<HTMLElement>('.tool-call-arguments')!;
        codeEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
        dialog.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        await el.updateComplete;
        dialogOpenAfter = dialog.open;
      });

      it('should keep the dialog open so text selection is not disrupted', () => {
        expect(el.open).to.equal(true);
        expect(dialogOpenAfter).to.equal(true);
      });
    });

    describe('when Escape keydown is dispatched on the dialog', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const dialog = el.shadowRoot!.querySelector('dialog')!;
        dialog.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
        await el.updateComplete;
        dialogOpenAfter = dialog.open;
      });

      it('should close the dialog', () => {
        expect(el.open).to.equal(false);
        expect(dialogOpenAfter).to.equal(false);
      });

      it('should return focus to the originating target', () => {
        expect(focusSpy.callCount).to.equal(1);
      });
    });

    describe('when native dialog cancel event fires', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const dialog = el.shadowRoot!.querySelector('dialog')!;
        dialog.dispatchEvent(new Event('cancel', { cancelable: true }));
        await el.updateComplete;
        dialogOpenAfter = dialog.open;
      });

      it('should close the dialog', () => {
        expect(el.open).to.equal(false);
        expect(dialogOpenAfter).to.equal(false);
      });

      it('should return focus to the originating target', () => {
        expect(focusSpy.callCount).to.equal(1);
      });
    });

    describe('when a queued close event for a previous session arrives while reopened', () => {
      let dialogOpenAfter: boolean;

      beforeEach(async () => {
        const dialog = el.shadowRoot!.querySelector('dialog')!;
        el.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-close-btn')!.click();
        await el.updateComplete;
        // Reopen before the queued close event for the previous session is dispatched.
        el.open = true;
        await el.updateComplete;
        dialog.dispatchEvent(new Event('close'));
        await el.updateComplete;
        dialogOpenAfter = dialog.open;
      });

      it('should keep the dialog open', () => {
        expect(el.open).to.equal(true);
        expect(dialogOpenAfter).to.equal(true);
      });

      it('should not dispatch an extra dialog-close for the stale event', () => {
        expect(closeEventCount).to.equal(1);
      });
    });

    describe('when opened without prior focus on returnFocusTarget (e.g., mobile tap)', () => {
      let priorInput: HTMLTextAreaElement;
      let unfocusedChip: HTMLButtonElement;
      let unfocusedEl: ChatToolCallDialog;
      let unfocusedSpy: sinon.SinonSpy;
      let priorInputFocusSpy: sinon.SinonSpy;

      beforeEach(async () => {
        priorInput = document.createElement('textarea');
        document.body.appendChild(priorInput);
        priorInput.focus();

        unfocusedChip = document.createElement('button');
        unfocusedChip.textContent = 'Unfocused chip';
        document.body.appendChild(unfocusedChip);

        unfocusedEl = await fixture<ChatToolCallDialog>(html`
          <chat-tool-call-dialog
            .toolCall=${sampleCall}
            .returnFocusTarget=${unfocusedChip}
          ></chat-tool-call-dialog>
        `);
        unfocusedEl.open = true;
        await unfocusedEl.updateComplete;

        unfocusedSpy = sinon.spy(unfocusedChip, 'focus');
        priorInputFocusSpy = sinon.spy(priorInput, 'focus');
        unfocusedEl.shadowRoot!.querySelector<HTMLButtonElement>('.dialog-close-btn')!.click();
        await unfocusedEl.updateComplete;
      });

      afterEach(() => {
        unfocusedEl.open = false;
        unfocusedChip.remove();
        priorInput.remove();
      });

      it('should return focus directly to returnFocusTarget on close', () => {
        expect(unfocusedSpy.callCount).to.equal(1);
      });

      it('should never bounce focus back to the prior textarea', () => {
        expect(priorInputFocusSpy.callCount).to.equal(0);
      });
    });
  });
});
