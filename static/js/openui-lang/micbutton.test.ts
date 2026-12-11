/**
 * Behavioural tests for `wiki-page-app-mic-button` (the MicButton component's
 * interactive element). A fake `SpeechRecognition` constructor stands in for
 * the browser API so the recognition pipeline — start, interim/final results,
 * error classes, end-of-session dispatch, abort semantics, hold vs tap mode and
 * the keyboard path — is exercised without a microphone.
 */
import { expect } from '@open-wc/testing';
import { fixture, html } from '@open-wc/testing';
import { PAGE_APP_ACTION_EVENT } from './library.js';
import type { PageAppActionEventDetail, WikiPageAppMicButton } from './library.js';

interface FakeResultSpec {
 transcript: string;
 isFinal: boolean;
}

/** Build a `SpeechRecognitionResultList`-shaped value from simple specs. */
function resultList(specs: FakeResultSpec[]): SpeechRecognitionResultList {
 const list: unknown[] = specs.map((spec) => {
  const alternatives: unknown[] = [{ transcript: spec.transcript, confidence: 1 }];
  Object.assign(alternatives, { isFinal: spec.isFinal, length: 1 });
  return alternatives;
 });
 Object.assign(list, { length: specs.length });
 return list as unknown as SpeechRecognitionResultList;
}

class FakeSpeechRecognition {
 static instances: FakeSpeechRecognition[] = [];
 static throwOnStart: Error | null = null;
 static throwOnStop: Error | null = null;

 continuous = false;
 interimResults = false;
 maxAlternatives = 1;
 lang = '';
 onresult: ((event: unknown) => void) | null = null;
 onerror: ((event: unknown) => void) | null = null;
 onend: (() => void) | null = null;

 startCount = 0;
 stopCount = 0;
 abortCount = 0;

 constructor() {
  FakeSpeechRecognition.instances.push(this);
 }

 start(): void {
  this.startCount += 1;
  if (FakeSpeechRecognition.throwOnStart != null) {
   throw FakeSpeechRecognition.throwOnStart;
  }
 }

 stop(): void {
  this.stopCount += 1;
  if (FakeSpeechRecognition.throwOnStop != null) {
   throw FakeSpeechRecognition.throwOnStop;
  }
 }

 abort(): void {
  this.abortCount += 1;
 }

 /** Simulate the browser delivering a result batch. */
 emitResults(specs: FakeResultSpec[], resultIndex = 0): void {
  this.onresult?.({ resultIndex, results: resultList(specs) });
 }

 emitError(error: string): void {
  this.onerror?.({ error });
 }

 /** Simulate the browser ending the session (always fires after stop/abort). */
 endSession(): void {
  this.onend?.();
 }
}

function latestRecognition(): FakeSpeechRecognition {
 const rec = FakeSpeechRecognition.instances.at(-1);
 if (rec == null) throw new Error('expected the element to construct a recognition instance');
 return rec;
}

const realGlobals = {
 speechRecognition: (globalThis as Record<string, unknown>)['SpeechRecognition'],
 webkitSpeechRecognition: (globalThis as Record<string, unknown>)['webkitSpeechRecognition'],
};

function installFakeSpeechRecognition(): void {
 const g = globalThis as Record<string, unknown>;
 g['SpeechRecognition'] = FakeSpeechRecognition;
 delete g['webkitSpeechRecognition'];
}

function restoreGlobals(): void {
 const g = globalThis as Record<string, unknown>;
 if (realGlobals.speechRecognition === undefined) delete g['SpeechRecognition'];
 else g['SpeechRecognition'] = realGlobals.speechRecognition;
 if (realGlobals.webkitSpeechRecognition === undefined) delete g['webkitSpeechRecognition'];
 else g['webkitSpeechRecognition'] = realGlobals.webkitSpeechRecognition;
}

/** Collect every `wiki-page-app-action` the element dispatches. */
function captureActions(el: WikiPageAppMicButton): PageAppActionEventDetail[] {
 const captured: PageAppActionEventDetail[] = [];
 el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
  captured.push((event as CustomEvent<PageAppActionEventDetail>).detail);
 });
 return captured;
}

describe('WikiPageAppMicButton (supported browser)', () => {
 beforeEach(() => {
  FakeSpeechRecognition.instances = [];
  FakeSpeechRecognition.throwOnStart = null;
  FakeSpeechRecognition.throwOnStop = null;
  installFakeSpeechRecognition();
 });

 afterEach(() => {
  restoreGlobals();
 });

 async function mount(props: { label?: string; mode?: 'hold' | 'tap'; template?: string } = {}): Promise<WikiPageAppMicButton> {
  const el = await fixture<WikiPageAppMicButton>(html`
   <wiki-page-app-mic-button
    .label=${props.label ?? 'Speak'}
    .template=${props.template}
    .mode=${props.mode ?? 'hold'}
   ></wiki-page-app-mic-button>`);
  await el.updateComplete;
  return el;
 }

 function button(el: WikiPageAppMicButton): HTMLButtonElement {
  const btn = el.shadowRoot?.querySelector('button');
  if (btn == null) throw new Error('expected the element to render a button');
  return btn as HTMLButtonElement;
 }

 function press(btn: HTMLElement, type: 'pointerdown' | 'pointerup' | 'pointercancel' | 'pointerleave'): void {
  btn.dispatchEvent(new PointerEvent(type, { bubbles: true, composed: true, pointerId: 1 }));
 }

 function key(btn: HTMLElement, type: 'keydown' | 'keyup', code: string): void {
  btn.dispatchEvent(new KeyboardEvent(type, { bubbles: true, composed: true, code }));
 }

 describe('when connected in a browser that supports speech recognition', () => {
  it('should render an enabled button', async () => {
   const el = await mount();
   const btn = button(el);
   expect(btn.disabled).to.equal(false);
   expect(btn.getAttribute('aria-label')).to.equal('Speak');
   expect(btn.getAttribute('aria-pressed')).to.equal('false');
   expect(el.shadowRoot?.querySelector('.mic-unsupported-label')).to.be.null;
  });
 });

 describe('hold mode', () => {
  it('should start recognition synchronously on pointerdown', async () => {
   const el = await mount();
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   expect(rec.startCount).to.equal(1);
   await el.updateComplete;
   expect(button(el).getAttribute('data-listening')).to.equal('true');
  });

  it('should show the interim transcript while listening', async () => {
   const el = await mount();
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'hello', isFinal: false }]);
   await el.updateComplete;
   expect(el.shadowRoot?.querySelector('.mic-interim')?.textContent?.trim()).to.equal('hello');
  });

  it('should dispatch the raw transcript on pointerup then end-of-session', async () => {
   const el = await mount();
   const actions = captureActions(el);
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'add oat milk', isFinal: true }]);
   press(button(el), 'pointerup');
   expect(rec.stopCount).to.equal(1);
   rec.endSession();
   await el.updateComplete;
   expect(actions).to.have.length(1);
   expect(actions[0]?.plan?.steps[0]).to.deep.equal({ type: 'continue_conversation', message: 'add oat milk' });
   expect(el.shadowRoot?.querySelector('.mic-interim')).to.be.null;
  });

  it('should interpolate the {{transcript}} template', async () => {
   const el = await mount({ template: 'Price this: {{transcript}} (again: {{transcript}})' });
   const actions = captureActions(el);
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'a standing desk', isFinal: true }]);
   press(button(el), 'pointerup');
   rec.endSession();
   expect(actions[0]?.plan?.steps[0]).to.deep.equal({
    type: 'continue_conversation',
    message: 'Price this: a standing desk (again: a standing desk)',
   });
  });

  it('should not dispatch when the transcript is blank', async () => {
   const el = await mount();
   const actions = captureActions(el);
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: '   ', isFinal: true }]);
   press(button(el), 'pointerup');
   rec.endSession();
   expect(actions).to.have.length(0);
  });

  it('should abort without dispatching on pointercancel', async () => {
   const el = await mount();
   const actions = captureActions(el);
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'never mind', isFinal: true }]);
   press(button(el), 'pointercancel');
   expect(rec.stopCount).to.equal(1);
   rec.endSession();
   await el.updateComplete;
   expect(actions).to.have.length(0);
  });

  it('should abort without dispatching on Escape', async () => {
   const el = await mount();
   const actions = captureActions(el);
   const btn = button(el);
   press(btn, 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'scratch that', isFinal: true }]);
   key(btn, 'keydown', 'Escape');
   expect(rec.stopCount).to.equal(1);
   rec.endSession();
   await el.updateComplete;
   expect(actions).to.have.length(0);
  });

  it('should send on pointerleave (hold released off the button)', async () => {
   const el = await mount();
   const actions = captureActions(el);
   const btn = button(el);
   press(btn, 'pointerdown');
   const rec = latestRecognition();
   rec.emitResults([{ transcript: 'released off target', isFinal: true }]);
   press(btn, 'pointerleave');
   rec.endSession();
   expect(actions).to.have.length(1);
  });
 });

 describe('tap mode', () => {
  it('should start on first click and stop on second, then dispatch', async () => {
   const el = await mount({ mode: 'tap' });
   const actions = captureActions(el);
   const btn = button(el);
   btn.click();
   const rec = latestRecognition();
   expect(rec.startCount).to.equal(1);
   expect(rec.continuous).to.equal(true);
   rec.emitResults([{ transcript: 'set a reminder', isFinal: true }]);
   btn.click();
   expect(rec.stopCount).to.equal(1);
   rec.endSession();
   expect(actions[0]?.plan?.steps[0]).to.deep.equal({ type: 'continue_conversation', message: 'set a reminder' });
  });

  it('should ignore pointerdown in tap mode', async () => {
   const el = await mount({ mode: 'tap' });
   press(button(el), 'pointerdown');
   expect(FakeSpeechRecognition.instances).to.have.length(0);
  });
 });

 describe('keyboard hold path', () => {
  it('should start on Space keydown and stop on keyup', async () => {
   const el = await mount();
   const actions = captureActions(el);
   const btn = button(el);
   key(btn, 'keydown', 'Space');
   const rec = latestRecognition();
   expect(rec.startCount).to.equal(1);
   rec.emitResults([{ transcript: 'typed with space held', isFinal: true }]);
   key(btn, 'keyup', 'Space');
   expect(rec.stopCount).to.equal(1);
   rec.endSession();
   expect(actions).to.have.length(1);
  });

  it('should not restart while the key is still held', async () => {
   const el = await mount();
   const btn = button(el);
   key(btn, 'keydown', 'Space');
   key(btn, 'keydown', 'Space');
   expect(FakeSpeechRecognition.instances).to.have.length(1);
  });
 });

 describe('error handling', () => {
  it('should latch permission denial, disable the button and never retry', async () => {
   const el = await mount();
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitError('not-allowed');
   rec.endSession();
   await el.updateComplete;
   const btn = button(el);
   expect(btn.disabled).to.equal(true);
   expect(el.shadowRoot?.querySelector('.mic-status')?.textContent).to.include('Microphone access was blocked');
   press(btn, 'pointerdown');
   expect(FakeSpeechRecognition.instances).to.have.length(1);
  });

  it('should show a retry hint for no-speech', async () => {
   const el = await mount();
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitError('no-speech');
   rec.endSession();
   await el.updateComplete;
   expect(el.shadowRoot?.querySelector('.mic-status')?.textContent).to.include("Didn't catch that");
  });

  it('should show a connection error for network failures', async () => {
   const el = await mount();
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   rec.emitError('network');
   rec.endSession();
   await el.updateComplete;
   const status = el.shadowRoot?.querySelector('.mic-status');
   expect(status?.textContent).to.include('needs a network connection');
   expect(status?.getAttribute('data-kind')).to.equal('error');
  });
 });

 describe('component props', () => {
  it('should forward lang to the recogniser and honour interim=false', async () => {
   const el = await fixture<WikiPageAppMicButton>(html`
    <wiki-page-app-mic-button .label=${'Speak'} .recognitionLang=${'fr-FR'} .interim=${false}></wiki-page-app-mic-button>`);
   await el.updateComplete;
   press(button(el), 'pointerdown');
   const rec = latestRecognition();
   expect(rec.lang).to.equal('fr-FR');
   expect(rec.interimResults).to.equal(false);
  });
 });

 describe('visual state', () => {
  it('should render a mic-circle element', async () => {
   const el = await mount();
   expect(el.shadowRoot?.querySelector('.mic-circle')).to.not.be.null;
  });

  describe('when idle', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    el = await mount();
   });

   it('should have data-listening false', () => {
    expect(button(el).getAttribute('data-listening')).to.equal('false');
   });

   it('should have aria-pressed false', () => {
    expect(button(el).getAttribute('aria-pressed')).to.equal('false');
   });
  });

  describe('when recording is active', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    el = await mount();
    press(button(el), 'pointerdown');
    await el.updateComplete;
   });

   it('should have data-listening true', () => {
    expect(button(el).getAttribute('data-listening')).to.equal('true');
   });

   it('should have aria-pressed true', () => {
    expect(button(el).getAttribute('aria-pressed')).to.equal('true');
   });
  });
 });

 describe('aria-label per state', () => {
  describe('when idle', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    el = await mount({ label: 'Dictate' });
   });

   it('should have the label as aria-label', () => {
    expect(button(el).getAttribute('aria-label')).to.equal('Dictate');
   });
  });

  describe('when recording is active', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    el = await mount({ label: 'Dictate' });
    press(button(el), 'pointerdown');
    await el.updateComplete;
   });

   it('should include the label in aria-label', () => {
    expect(button(el).getAttribute('aria-label')).to.include('Dictate');
   });
  });

  describe('when disabled via prop', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    el = await fixture<WikiPageAppMicButton>(html`
     <wiki-page-app-mic-button .label=${'Speak'} .disabled=${true}></wiki-page-app-mic-button>`);
    await el.updateComplete;
   });

   it('should be disabled', () => {
    expect(button(el).disabled).to.equal(true);
   });

   it('should have the label as aria-label', () => {
    expect(button(el).getAttribute('aria-label')).to.equal('Speak');
   });
  });
 });

 describe('iOS Safari rendering and stability hardening', () => {
  describe('when rendering the microphone SVG icon', () => {
   let el: WikiPageAppMicButton;
   let svgEl: SVGElement | null;

   beforeEach(async () => {
    el = await mount();
    svgEl = el.shadowRoot?.querySelector<SVGElement>('.mic-circle svg') ?? null;
   });

   it('should set explicit width and height attributes so WebKit flex never collapses it to 0x0', () => {
    expect(Number(svgEl?.getAttribute('width'))).to.be.greaterThan(0);
    expect(Number(svgEl?.getAttribute('height'))).to.be.greaterThan(0);
   });

   it('should lay out with non-zero bounding dimensions', () => {
    const rect = svgEl?.getBoundingClientRect();
    expect(rect?.width ?? 0).to.be.greaterThan(0);
    expect(rect?.height ?? 0).to.be.greaterThan(0);
   });

   it('should render SVG path children in the SVG namespace with non-zero bounds', () => {
    const pathEl = svgEl?.querySelector('path');
    expect(pathEl?.namespaceURI).to.equal('http://www.w3.org/2000/svg');
    expect(pathEl?.getBoundingClientRect().width ?? 0).to.be.greaterThan(0);
   });
  });

  describe('when recognition.start() throws synchronously', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    FakeSpeechRecognition.throwOnStart = new DOMException('InvalidStateError', 'InvalidStateError');
    el = await mount({ mode: 'tap' });
    button(el).click();
    await el.updateComplete;
   });

   it('should recover to idle instead of sticking in listening state', () => {
    expect(button(el).getAttribute('data-listening')).to.equal('false');
   });

   it('should display an error status message', () => {
    const status = el.shadowRoot?.querySelector('.mic-status');
    expect(status?.getAttribute('data-kind')).to.equal('error');
   });

   describe('when the user taps again after the failure', () => {
    beforeEach(async () => {
     FakeSpeechRecognition.throwOnStart = null;
     button(el).click();
     await el.updateComplete;
    });

    it('should start a fresh recognition session cleanly', () => {
     expect(FakeSpeechRecognition.instances).to.have.length(2);
     expect(button(el).getAttribute('data-listening')).to.equal('true');
    });
   });
  });

  describe('when iOS Safari never fires onend after stop()', () => {
   let el: WikiPageAppMicButton;
   let actions: PageAppActionEventDetail[];
   let firstRec: FakeSpeechRecognition;

   beforeEach(async () => {
    el = await fixture<WikiPageAppMicButton>(html`
     <wiki-page-app-mic-button
      .label=${'Speak'}
      .mode=${'tap'}
      .stopTimeoutMs=${20}
     ></wiki-page-app-mic-button>`);
    await el.updateComplete;
    actions = captureActions(el);
    button(el).click();
    firstRec = latestRecognition();
    firstRec.emitResults([{ transcript: 'check the timer', isFinal: false }]);
    button(el).click();
    await el.updateComplete;
   });

   it('should leave the active listening UI state immediately on stop', () => {
    expect(button(el).getAttribute('data-listening')).to.equal('false');
   });

   describe('when the safety stop timeout elapses without onend', () => {
    beforeEach(async () => {
     await new Promise((resolve) => setTimeout(resolve, 45));
     await el.updateComplete;
    });

    it('should abort the hung recognition instance', () => {
     expect(firstRec.abortCount).to.equal(1);
    });

    it('should dispatch the accumulated transcript', () => {
     expect(actions).to.have.length(1);
     expect(actions[0]?.plan?.steps[0]).to.deep.equal({
      type: 'continue_conversation',
      message: 'check the timer',
     });
    });

    describe('when the user taps again after recovery', () => {
     beforeEach(async () => {
      button(el).click();
      await el.updateComplete;
     });

     it('should start a new session cleanly', () => {
      expect(FakeSpeechRecognition.instances).to.have.length(2);
      expect(button(el).getAttribute('data-listening')).to.equal('true');
     });
    });
   });
  });

  describe('when a stale onend fires from an earlier session after a new session starts', () => {
   let el: WikiPageAppMicButton;
   let firstRec: FakeSpeechRecognition;

   beforeEach(async () => {
    el = await mount({ mode: 'tap' });
    button(el).click();
    firstRec = latestRecognition();
    firstRec.emitError('no-speech');
    await el.updateComplete;
    // User taps again before the stale first session fires onend.
    button(el).click();
    await el.updateComplete;
    firstRec.endSession();
    await el.updateComplete;
   });

   it('should keep the new session listening without clobbering state', () => {
    expect(FakeSpeechRecognition.instances).to.have.length(2);
    expect(button(el).getAttribute('data-listening')).to.equal('true');
   });
  });

  describe('when iOS Safari re-emits cumulative results with resultIndex 0', () => {
   let el: WikiPageAppMicButton;
   let actions: PageAppActionEventDetail[];

   beforeEach(async () => {
    el = await mount({ mode: 'hold' });
    actions = captureActions(el);
    press(button(el), 'pointerdown');
    const rec = latestRecognition();
    rec.emitResults([{ transcript: 'buy', isFinal: true }], 0);
    rec.emitResults([{ transcript: 'buy oat milk', isFinal: true }], 0);
    press(button(el), 'pointerup');
    rec.endSession();
    await el.updateComplete;
   });

   it('should not duplicate earlier transcript segments', () => {
    expect(actions).to.have.length(1);
    expect(actions[0]?.plan?.steps[0]).to.deep.equal({
     type: 'continue_conversation',
     message: 'buy oat milk',
    });
   });
  });

  describe('when iOS Safari ends without ever marking the final result isFinal=true', () => {
   let el: WikiPageAppMicButton;
   let actions: PageAppActionEventDetail[];

   beforeEach(async () => {
    el = await mount({ mode: 'hold' });
    actions = captureActions(el);
    press(button(el), 'pointerdown');
    const rec = latestRecognition();
    rec.emitResults([{ transcript: 'add two eggs', isFinal: false }], 0);
    press(button(el), 'pointerup');
    rec.endSession();
    await el.updateComplete;
   });

   it('should dispatch the interim transcript instead of dropping it', () => {
    expect(actions).to.have.length(1);
    expect(actions[0]?.plan?.steps[0]).to.deep.equal({
     type: 'continue_conversation',
     message: 'add two eggs',
    });
   });
  });

  describe('when the button loses focus in tap mode', () => {
   let el: WikiPageAppMicButton;
   let rec: FakeSpeechRecognition;

   beforeEach(async () => {
    el = await mount({ mode: 'tap' });
    button(el).click();
    rec = latestRecognition();
    button(el).dispatchEvent(new FocusEvent('blur'));
    await el.updateComplete;
   });

   it('should continue listening instead of aborting tap recording', () => {
    expect(rec.stopCount).to.equal(0);
    expect(button(el).getAttribute('data-listening')).to.equal('true');
   });
  });

  describe('when pointerup fires on window during a hold gesture', () => {
   let el: WikiPageAppMicButton;
   let rec: FakeSpeechRecognition;

   beforeEach(async () => {
    el = await mount({ mode: 'hold' });
    press(button(el), 'pointerdown');
    rec = latestRecognition();
    window.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, pointerId: 1 }));
    await el.updateComplete;
   });

   it('should stop recognition even if pointerup missed the button', () => {
    expect(rec.stopCount).to.equal(1);
    expect(button(el).getAttribute('data-listening')).to.equal('false');
   });
  });

  describe('when a contextmenu event fires during long press', () => {
   let el: WikiPageAppMicButton;
   let menuEvent: Event;

   beforeEach(async () => {
    el = await mount({ mode: 'hold' });
    menuEvent = new Event('contextmenu', { cancelable: true, bubbles: true });
    button(el).dispatchEvent(menuEvent);
   });

   it('should prevent default to stop iOS long-press callouts from cancelling hold', () => {
    expect(menuEvent.defaultPrevented).to.be.true;
   });
  });

  describe('when the component disconnects while listening', () => {
   let el: WikiPageAppMicButton;
   let rec: FakeSpeechRecognition;

   beforeEach(async () => {
    el = await mount({ mode: 'tap' });
    button(el).click();
    rec = latestRecognition();
    el.remove();
   });

   it('should abort the active recognition session cleanly', () => {
    expect(rec.abortCount).to.equal(1);
   });
  });
 });
});
