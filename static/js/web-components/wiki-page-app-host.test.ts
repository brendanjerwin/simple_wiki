/**
 * Tests for wiki-page-app-host with fully stubbed Connect clients.
 *
 * Element instances are created manually (document.createElement) so the
 * tests can replace the private Connect client objects BEFORE
 * connectedCallback fires — no real network calls ever happen.
 */
import { expect } from '@open-wc/testing';
import { stub, useFakeTimers, type SinonFakeTimers, type SinonStub } from 'sinon';
import { create } from '@bufbuild/protobuf';
import { ConnectError, Code } from '@connectrpc/connect';
import {
 GetPageAppResponseSchema,
 GetPageAppStateResponseSchema,
 MergePageAppStateResponseSchema,
 WatchPageAppResponseSchema,
 WatchPageAppResponse_Kind,
 WatchSiteChangesResponseSchema,
 type GetPageAppResponse,
 type WatchPageAppResponse,
 type WatchSiteChangesResponse,
} from '../gen/api/v1/page_app_pb.js';
import {
 ListPagesByFrontmatterResponseSchema,
} from '../gen/api/v1/search_pb.js';
import {
 GetFrontmatterResponseSchema,
 MergeFrontmatterResponseSchema,
 PatchFrontmatterResponseSchema,
} from '../gen/api/v1/frontmatter_pb.js';
import { PageDataWatchBus } from './page-data-watch-bus.js';
import {
 WikiPageAppHost,
} from './wiki-page-app-host.js';
import type { ConfirmationInterlockButton } from './confirmation-interlock-button.js';
import type { PageAppActionEventDetail } from '../openui-lang/library.js';
import { resetAudioContextForTest } from '../openui-lang/audio.js';

function pageAppResponse(source: string): GetPageAppResponse {
 return create(GetPageAppResponseSchema, {
  source,
  lang: 'openui-lang',
  version: BigInt(1),
  versionHash: 'hash-1',
  library: 'wiki-core@3',
  updatedBy: 'test',
  automated: false,
 });
}

function stateResponse(state: Record<string, unknown>, hash: string) {
 return create(GetPageAppStateResponseSchema, {
  state: state as never,
  stateVersionHash: hash,
 });
}

/** A watch stream that yields the initial snapshot and then blocks open. */
// eslint-disable-next-line require-yield
async function* openWatchStream(initial: { kind: WatchPageAppResponse_Kind; source: string }) {
 yield create(WatchPageAppResponseSchema, initial);
 await new Promise(() => { }); // keep connected until aborted
}

type StubbedHost = {
 el: WikiPageAppHost;
 getArtifact: SinonStub;
 getPageAppState: SinonStub;
 mergePageAppState: SinonStub;
 clearArtifact: SinonStub;
 watchArtifact: SinonStub;
};

/**
 * Build a host with stubbed clients. Clients are swapped in before the
 * element is connected, so load()/watch() run against the stubs only.
 */
async function stubbedHost(programSource = 'root = Card("Hello", [t])\nt = Text("world")'): Promise<StubbedHost> {
 const getArtifact = stub().resolves(pageAppResponse(programSource));
 const getPageAppState = stub().resolves(stateResponse({}, 'state-hash-1'));
 const mergePageAppState = stub().resolves(
  create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
 );
 const clearArtifact = stub().resolves({});
 const watchArtifact = stub().returns(openWatchStream({
  kind: WatchPageAppResponse_Kind.INITIAL,
  source: programSource,
 }));

 const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
 await customElements.whenDefined('wiki-page-app-host');
 if (!(el instanceof WikiPageAppHost)) {
  throw new Error('wiki-page-app-host did not upgrade — is the custom element registered?');
 }
 el.page = 'stub-page';
 const clients = el as unknown as {
  pageAppClient: Record<string, unknown>;
  stateClient: Record<string, unknown>;
 };
 clients.pageAppClient['getPageApp'] = getArtifact;
 clients.pageAppClient['clearPageApp'] = clearArtifact;
 clients.pageAppClient['watchPageApp'] = watchArtifact;
 clients.stateClient['getPageAppState'] = getPageAppState;
 clients.stateClient['mergePageAppState'] = mergePageAppState;

 document.body.appendChild(el);
 await el.updateComplete;
 return { el, getArtifact, getPageAppState, mergePageAppState, clearArtifact, watchArtifact };
}

describe('WikiPageAppHost @ToAssistant channel', () => {
 let sendMessage: SinonStub;
 let stubs: StubbedHost;

 beforeEach(async () => {
  stubs = await stubbedHost();
  // Swap in an AG-UI chat client stub; @ToAssistant fires POST /api/agui/run via AGUIChatClient.
  sendMessage = stub().resolves({ threadId: 'stub-page', runId: 'run-1' });
  const clients = stubs.el as unknown as { chatClient: Record<string, SinonStub> };
  clients.chatClient['sendMessage'] = sendMessage;
  await stubs.el.updateComplete;
 });

 it('delivers a chat message on the page app page and dispatches simple-wiki:open-chat-panel', () => {
  const openEvents: CustomEvent[] = [];
  const onOpen = (e: Event) => {
   e.preventDefault();
   openEvents.push(e as CustomEvent);
  };
  window.addEventListener('simple-wiki:open-chat-panel', onOpen);
  try {
   stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: { plan: { steps: [{ type: 'continue_conversation' as never, message: 'increment completed sessions' }] } },
    bubbles: true,
    composed: true,
   }));
   expect(openEvents).to.have.lengthOf(1);
   expect(openEvents[0]!.detail).to.deep.equal({ page: 'stub-page' });
   expect(sendMessage).to.have.been.calledOnceWith('stub-page', 'increment completed sessions');
  } finally {
   window.removeEventListener('simple-wiki:open-chat-panel', onOpen);
  }
 });

 it('shows a toast with a link to /<page>/view when no chat panel intercepts open-chat-panel (e.g. /bare)', async () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: { plan: { steps: [{ type: 'continue_conversation' as never, message: 'session done' }] } },
   bubbles: true,
   composed: true,
  }));
  expect(sendMessage).to.have.been.calledOnceWith('stub-page', 'session done');
  await new Promise((r) => setTimeout(r, 0));
  await stubs.el.updateComplete;
  const link = stubs.el.shadowRoot?.querySelector<HTMLAnchorElement>('.wiki-page-app-toast-link');
  expect(link).to.exist;
  expect(link?.getAttribute('href')).to.equal('/stub-page/view');
 });
});

describe('WikiPageAppHost @Beep custom action', () => {
 let mergeCalls: Record<string, unknown>[];
 let stubs: StubbedHost;

 beforeEach(async () => {
  stubs = await stubbedHost('$holds = 0\nroot = Card("T", [b])\nb = Button("done", @Beep())');
  mergeCalls = [];
  const clients = stubs.el as unknown as { stateClient: Record<string, unknown> };
  clients.stateClient['mergePageAppState'] = stub().callsFake((req: { state: Record<string, unknown> }) => {
   mergeCalls.push({ ...req.state });
   return Promise.resolve(
    create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
   );
  });
  await stubs.el.updateComplete;
 });

 afterEach(() => {
  stubs.el.remove();
 });

 it('executes a custom_action Beep plan and still flushes the store', () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Beep', params: {} }] } },
   bubbles: true,
   composed: true,
  }));
  expect(mergeCalls).to.have.lengthOf(1, 'a Beep-only plan still flushes the snapshot');
 });

 it('does not surface an action error for a known Beep step', async () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Beep', params: { kind: 'double' } }] } },
   bubbles: true,
   composed: true,
  }));
  await stubs.el.updateComplete;
  expect(stubs.el.shadowRoot?.querySelector('error-display')).to.not.exist;
 });

 it('surfaces an error for an unknown library action name', async () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'NotARealmAction', params: {} }] } },
   bubbles: true,
   composed: true,
  }));
  await stubs.el.updateComplete;
  expect(stubs.el.shadowRoot?.querySelector('error-display')).to.exist;
 });

 it('renders a host toast for a Notify custom action without error', async () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Notify', params: { message: 'Saved!', kind: 'success' } }] } },
   bubbles: true,
   composed: true,
  }));
  await stubs.el.updateComplete;
  const toast = stubs.el.shadowRoot?.querySelector('.wiki-page-app-toast');
  expect(toast?.getAttribute('data-kind')).to.equal('success');
  expect(toast?.textContent).to.include('Saved!');
  expect(stubs.el.shadowRoot?.querySelector('error-display')).to.not.exist;
 });

 it('accepts Copy and Speak custom actions without surfacing an action error', async () => {
  stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
   detail: {
    plan: {
     steps: [
      { type: 'custom_action' as never, name: 'Copy', params: { text: 'summary' } },
      { type: 'custom_action' as never, name: 'Speak', params: { text: 'Switch legs', rate: 1.0 } },
     ],
    },
   },
   bubbles: true,
   composed: true,
  }));
  await stubs.el.updateComplete;
  expect(stubs.el.shadowRoot?.querySelector('error-display')).to.not.exist;
 });
});

describe('WikiPageAppHost inline embedded mode', () => {
 let hostA: WikiPageAppHost;
 let hostB: WikiPageAppHost;
 let getPageAppSpy: ReturnType<typeof stub>;
 let mergeCalls: Record<string, unknown>[];

 function toBase64Utf8(source: string): string {
  const bytes = new TextEncoder().encode(source);
  let binary = '';
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary);
 }

 beforeEach(async () => {
  mergeCalls = [];
  getPageAppSpy = stub().rejects(new Error('GetPageApp should not be called for inline hosts'));
  const makeInlineHost = async (program: string): Promise<WikiPageAppHost> => {
   const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.setAttribute('page', 'inline-page');
   el.setAttribute('inline', 'true');
   el.setAttribute('data-source-b64', toBase64Utf8(program));
   const clients = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
   };
   clients.pageAppClient['getPageApp'] = getPageAppSpy;
   clients.stateClient['getPageAppState'] = stub().resolves(
    create(GetPageAppStateResponseSchema, { state: { $count: 1 } as never, stateVersionHash: 'h1' }),
   );
   clients.stateClient['mergePageAppState'] = stub().callsFake((req: { state: Record<string, unknown> }) => {
    mergeCalls.push({ ...req.state });
    return Promise.resolve(
     create(MergePageAppStateResponseSchema, { state: req.state as never, stateVersionHash: 'h2' }),
    );
   });
   document.body.appendChild(el);
   await new Promise((resolve) => setTimeout(resolve, 20));
   await el.updateComplete;
   return el;
  };
  hostA = await makeInlineHost('$count = 0\nroot = Card("Widget A → 1", Stack([Text("A: " + $count), Button("Inc", @Set($count, $count + 1))]))');
  hostB = await makeInlineHost('$count = 0\nroot = Card("Widget B", Text("B: " + $count))');
 });

 afterEach(() => {
  hostA.remove();
  hostB.remove();
 });

 it('should decode UTF-8 base64 program source without calling GetPageApp', () => {
  expect(getPageAppSpy).to.not.have.been.called;
  expect(hostA.shadowRoot?.querySelector('.wiki-page-app-card-title')?.textContent).to.equal('Widget A → 1');
 });

 it('should omit page-level remove and PWA install chrome in inline mode', () => {
  expect(hostA.shadowRoot?.querySelector('.wiki-page-app-remove')).to.be.null;
  expect(hostA.shadowRoot?.querySelector('wiki-pwa-install')).to.be.null;
 });

 it('should hydrate persisted state and sync updates live to sibling inline hosts on the same page', async () => {
  expect(hostA.shadowRoot?.textContent).to.include('A: 1');
  expect(hostB.shadowRoot?.textContent).to.include('B: 1');

  const btn = hostA.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
  btn?.click();
  await new Promise((resolve) => setTimeout(resolve, 20));
  await hostA.updateComplete;
  await hostB.updateComplete;

  expect(mergeCalls).to.have.lengthOf(1);
  expect(hostA.shadowRoot?.textContent).to.include('A: 2');
  expect(hostB.shadowRoot?.textContent).to.include('B: 2');
 });
});

describe('when a Beep plan plays audio', () => {
 // The audio module caches one AudioContext at module scope, and earlier
 // tests in this file construct a REAL one via the host's unlock call —
 // reset before and after so tests see only their own fake.
 beforeEach(() => {
  resetAudioContextForTest();
 });
 let oscillatorCtorCalls: number;
 let nextFakeState: 'running' | 'suspended' = 'running';

 /** Minimal Web Audio fake covering exactly the members playBeepSound
  * touches; a class so installing it needs no type assertions. `connect`
  * returns the node it was given, mirroring the real AudioNode chain the
  * playback code composes. */
 class FakeAudioContext {
  state: 'running' | 'suspended' = nextFakeState;
  currentTime = 0;
  readonly destination = {};

  resume(): Promise<void> {
   return Promise.resolve();
  }

  createGain(): {
   gain: {
    setValueAtTime: (value: number, time: number) => void;
    exponentialRampToValueAtTime: (value: number, time: number) => void;
   };
   connect: (destination: unknown) => unknown;
  } {
   return {
    gain: {
     setValueAtTime: () => { },
     exponentialRampToValueAtTime: () => { },
    },
    connect: (destination: unknown) => destination,
   };
  }

  createOscillator(): {
   type: string;
   frequency: { value: number };
   connect: (destination: unknown) => unknown;
   start: (when: number) => void;
   stop: (when: number) => void;
  } {
   oscillatorCtorCalls += 1;
   return {
    type: 'sine',
    frequency: { value: 0 },
    connect: (destination: unknown) => destination,
    start: () => { },
    stop: () => { },
   };
  }
 }

 function installFakeAudioContext(state: 'running' | 'suspended'): void {
  nextFakeState = state;
  oscillatorCtorCalls = 0;
  Object.defineProperty(globalThis, 'AudioContext', {
   configurable: true,
   value: FakeAudioContext,
  });
 }

 // The host module caches one AudioContext at module scope: dropping the
 // fake property after every test gives each test a fresh construction
 // reading its own nextFakeState.
 afterEach(() => {
  Reflect.deleteProperty(globalThis, 'AudioContext');
 });

 describe('when the context is running (unlocked by a prior gesture)', () => {
  let el: WikiPageAppHost;

  beforeEach(async () => {
   installFakeAudioContext('running');
   const stubs = await stubbedHost('$holds = 0\nroot = Card("T", [b])\nb = Button("done", @Beep())');
   el = stubs.el;
  });

  afterEach(() => {
   el.remove();
  });

  it('schedules exactly one oscillator for @Beep()', () => {
   el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Beep', params: {} }] } },
    bubbles: true,
    composed: true,
   }));
   expect(oscillatorCtorCalls).to.equal(1, 'a running context schedules exactly one tone for @Beep()');
  });

  it('schedules nothing for an unknown action name', () => {
   el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'NotARealmAction', params: {} }] } },
    bubbles: true,
    composed: true,
   }));
   expect(oscillatorCtorCalls).to.equal(0, 'unknown custom actions must not schedule a tone');
  });

  it('schedules two oscillators for @Beep("double")', () => {
   el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Beep', params: { kind: 'double' } }] } },
    bubbles: true,
    composed: true,
   }));
   expect(oscillatorCtorCalls).to.equal(2, 'the double kind schedules two tones');
  });
 });

 describe('when the context is suspended (no successful unlock)', () => {
  let el: WikiPageAppHost;

  beforeEach(async () => {
   installFakeAudioContext('suspended');
   const stubs = await stubbedHost('$holds = 0\nroot = Card("T", [b])\nb = Button("done", @Beep())');
   el = stubs.el;
  });

  afterEach(() => {
   el.remove();
  });

  it('stays silent (autoplay policy) even for a @Beep step', () => {
   el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: { plan: { steps: [{ type: 'custom_action' as never, name: 'Beep', params: {} }] } },
    bubbles: true,
    composed: true,
   }));
   expect(oscillatorCtorCalls).to.equal(0, 'a suspended context stays silent');
  });
 });
});


describe('WikiPageAppHost', () => {
 describe('when the page has a page app', () => {
  let stubs: StubbedHost;

  beforeEach(async () => {
   stubs = await stubbedHost();
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   stubs.el.remove();
  });

  it('should fetch the page app with the page attribute', () => {
   expect(stubs.getArtifact).to.have.been.calledOnce;
   const request = stubs.getArtifact.firstCall.args[0];
   expect(request.page).to.equal('stub-page');
  });

  it('should render the program into the shadow DOM', async () => {
   await new Promise((resolve) => setTimeout(resolve, 20));
   await stubs.el.updateComplete;
   expect(stubs.el.shadowRoot?.innerHTML ?? '').to.include('Hello');
   expect(stubs.el.shadowRoot?.innerHTML ?? '').to.include('world');
  });

  it('should show the remove-the-app confirmation interlock', () => {
   const interlock = stubs.el.shadowRoot?.querySelector('confirmation-interlock-button.wiki-page-app-remove');
   expect(interlock).to.exist;
  });
 });

 describe('when an Input onChange @Set fires', () => {
  let stubs: StubbedHost;
  let mergeCalls: Record<string, unknown>[];

  beforeEach(async () => {
   stubs = await stubbedHost(
    '$name = ""\nroot = Card("T", [Input("your name", $name), Text("hi " + $name)])',
   );
   mergeCalls = [];
   const clients = stubs.el as unknown as { stateClient: Record<string, unknown> };
   clients.stateClient['mergePageAppState'] = stub().callsFake((req: { state: Record<string, unknown> }) => {
    mergeCalls.push({ ...req.state });
    return Promise.resolve(
     create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
    );
   });

   // Simulate typing: the Input control dispatches the onChange plan with
   // the control's value as detail.value.
   stubs.el.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: {
     plan: { steps: [{ type: 'set' as never, target: '$name', valueAST: { k: 'StateRef', n: '$value' } }] },
     value: 'Ada',
    },
    bubbles: true,
    composed: true,
   }));
   await stubs.el.updateComplete;
   await new Promise((resolve) => setTimeout(resolve, 10));
  });

  it('should write the typed value into the store as the target variable', () => {
   expect(mergeCalls[0]?.['$name']).to.equal('Ada');
  });

  it('should flush the merged snapshot to PageAppStateService', () => {
   expect(mergeCalls).to.have.lengthOf(1);
  });
 });

 describe('when a rendered Countdown completes', () => {
  let stubs: StubbedHost;
  let mergeCalls: Record<string, unknown>[];

  beforeEach(async () => {
   // Program exactly as authored (the @Set refers to $holds; the element's
   // completion dispatch must land $holds + 1 in the host store).
   stubs = await stubbedHost(
    '$holds = 0\nroot = Card("T", [c])\nc = Countdown(30, "hold", @Set($holds, $holds + 1))',
   );
   mergeCalls = [];
   const clients = stubs.el as unknown as { stateClient: Record<string, unknown> };
   clients.stateClient['mergePageAppState'] = stub().callsFake((req: { state: Record<string, unknown> }) => {
    mergeCalls.push({ ...req.state });
    return Promise.resolve(
     create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
    );
   });
   await stubs.el.updateComplete;
   await new Promise((resolve) => setTimeout(resolve, 20));
   await stubs.el.updateComplete;
  });

  it('should execute the completed plan against the host store and flush it', async () => {
   // Find the countdown rendered INSIDE the host's shadow root and fire
   // its completion dispatch — composed so it crosses the shadow
   // boundary to the host listener, exactly like a real tick.
   const countdown = stubs.el.shadowRoot?.querySelector('wiki-page-app-countdown');
   expect(countdown, 'program must render a Countdown in the host shadow root').to.exist;

   const completedDetail: PageAppActionEventDetail | undefined = { plan: { steps: [{ type: 'set' as never, target: '$holds', valueAST: { k: 'BinOp', op: '+', left: { k: 'StateRef', n: '$holds' }, right: { k: 'Num', v: 1 } } }] } };
   countdown?.dispatchEvent(new CustomEvent('wiki-page-app-action', {
    detail: completedDetail satisfies PageAppActionEventDetail,
    bubbles: true,
    composed: true,
   }));
   await stubs.el.updateComplete;
   await new Promise((resolve) => setTimeout(resolve, 10));

   expect(mergeCalls).to.have.lengthOf(1, 'completed countdown must flush the store snapshot');
   expect(mergeCalls[0]?.['$holds']).to.equal(1, '@Set($holds, $holds + 1) must land in the flushed snapshot');
  });
 });

 async function mountAndArmRemoveInterlock(
  configure?: (stubs: StubbedHost) => void,
 ): Promise<{
  stubs: StubbedHost;
  interlock: ConfirmationInterlockButton | null;
  getRemovedEvent: () => Event | null;
 }> {
  let removedEvent: Event | null = null;
  const stubs = await stubbedHost();
  configure?.(stubs);
  stubs.el.addEventListener('wiki-page-app-removed', (event) => {
   removedEvent = event;
  });
  await stubs.el.updateComplete;
  const interlock = stubs.el.shadowRoot?.querySelector<ConfirmationInterlockButton>(
   'confirmation-interlock-button.wiki-page-app-remove',
  ) ?? null;
  await interlock?.updateComplete;
  interlock?.shadowRoot?.querySelector<HTMLButtonElement>('.button-trigger')?.click();
  await interlock?.updateComplete;
  await stubs.el.updateComplete;
  return { stubs, interlock, getRemovedEvent: () => removedEvent };
 }

 describe('when the remove trigger is clicked once', () => {
  let stubs: StubbedHost;
  let interlock: ConfirmationInterlockButton | null;
  let getRemovedEvent: () => Event | null;

  beforeEach(async () => {
   ({ stubs, interlock, getRemovedEvent } = await mountAndArmRemoveInterlock());
  });

  afterEach(() => {
   stubs.el.remove();
  });

  it('should arm the confirmation interlock', () => {
   expect(interlock?.armed).to.be.true;
  });

  it('should not call ClearPageApp', () => {
   expect(stubs.clearArtifact.callCount).to.equal(0);
  });

  it('should not dispatch wiki-page-app-removed', () => {
   expect(getRemovedEvent()).to.be.null;
  });
 });

 describe('when removal is cancelled via the interlock', () => {
  let stubs: StubbedHost;
  let interlock: ConfirmationInterlockButton | null;
  let getRemovedEvent: () => Event | null;

  beforeEach(async () => {
   ({ stubs, interlock, getRemovedEvent } = await mountAndArmRemoveInterlock());
   interlock?.shadowRoot?.querySelector<HTMLButtonElement>('.button-no')?.click();
   await interlock?.updateComplete;
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   stubs.el.remove();
  });

  it('should disarm the confirmation interlock', () => {
   expect(interlock?.armed).to.be.false;
  });

  it('should not call ClearPageApp', () => {
   expect(stubs.clearArtifact.callCount).to.equal(0);
  });

  it('should not dispatch wiki-page-app-removed', () => {
   expect(getRemovedEvent()).to.be.null;
  });
 });

 describe('when removal is confirmed via the interlock', () => {
  let stubs: StubbedHost;
  let getRemovedEvent: () => Event | null;

  beforeEach(async () => {
   let interlock: ConfirmationInterlockButton | null;
   ({ stubs, interlock, getRemovedEvent } = await mountAndArmRemoveInterlock());
   interlock?.shadowRoot?.querySelector<HTMLButtonElement>('.button-yes')?.click();
   await interlock?.updateComplete;
   await stubs.el.updateComplete;
   await new Promise((resolve) => setTimeout(resolve, 10));
  });

  afterEach(() => {
   stubs.el.remove();
  });

  it('should call ClearPageApp with the page app version hash', () => {
   expect(stubs.clearArtifact.callCount).to.equal(1);
   const request = stubs.clearArtifact.firstCall.args[0];
   expect(request?.page).to.equal('stub-page');
   expect(request?.expectedVersionHash).to.equal('hash-1');
  });

  it('should dispatch wiki-page-app-removed for the shell to reload plain markdown', () => {
   expect(getRemovedEvent()).to.exist;
  });
 });

 describe('when removal is already in flight', () => {
  let stubs: StubbedHost;
  let interlock: ConfirmationInterlockButton | null;
  let resolveClear: (() => void) | undefined;

  beforeEach(async () => {
   resolveClear = undefined;
   ({ stubs, interlock } = await mountAndArmRemoveInterlock((mounted) => {
    mounted.clearArtifact.returns(new Promise<Record<string, never>>((resolve) => {
     resolveClear = () => resolve({});
    }));
   }));
   interlock?.shadowRoot?.querySelector<HTMLButtonElement>('.button-yes')?.click();
   await stubs.el.updateComplete;
   // Fire a second confirmed event while the first ClearPageApp RPC is pending.
   interlock?.dispatchEvent(new CustomEvent('confirmed', { bubbles: true, composed: true }));
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   resolveClear?.();
   stubs.el.remove();
  });

  it('should disable the interlock button while ClearPageApp is pending', () => {
   expect(interlock?.disabled).to.be.true;
  });

  it('should not issue a duplicate ClearPageApp RPC', () => {
   expect(stubs.clearArtifact.callCount).to.equal(1);
  });
 });

 describe('when ClearPageApp fails after confirmation', () => {
  let stubs: StubbedHost;
  let getRemovedEvent: () => Event | null;

  beforeEach(async () => {
   let interlock: ConfirmationInterlockButton | null;
   ({ stubs, interlock, getRemovedEvent } = await mountAndArmRemoveInterlock((mounted) => {
    mounted.clearArtifact.rejects(new ConnectError('server error', Code.Internal));
   }));
   interlock?.shadowRoot?.querySelector<HTMLButtonElement>('.button-yes')?.click();
   await interlock?.updateComplete;
   await new Promise((resolve) => setTimeout(resolve, 10));
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   stubs.el.remove();
  });

  it('should render an error display', () => {
   expect(stubs.el.shadowRoot?.querySelector('error-display')).to.exist;
  });

  it('should not dispatch wiki-page-app-removed', () => {
   expect(getRemovedEvent()).to.be.null;
  });

  it('should reset the removing state after failure', () => {
   const hostState = stubs.el as unknown as { removing: boolean };
   expect(hostState.removing).to.be.false;
  });
 });

 describe('when the page lacks a page app', () => {
  let stubs: StubbedHost;

  beforeEach(async () => {
   stubs = await stubbedHost('');
   await stubs.el.updateComplete;
  });

  it('should render an empty shell', () => {
   expect(stubs.el.shadowRoot?.querySelector('.wiki-page-app-remove')).to.be.null;
  });
 });
});

// Suspension/reconnect recovery (issue #1272 user feedback): a killed
// watch stream — exactly what happens when a browser suspends the tab —
// must show a non-blocking "reconnecting" banner and recover WITHOUT a
// manual refresh.
describe('WikiPageAppHost suspension recovery', () => {
 // Deterministic backoff: the full-jitter ladder is randomized, so pin
 // the timer machinery by replacing Math.random during these tests.
 let randomStub: SinonStub;

 beforeEach(() => {
  randomStub = stub(Math, 'random').returns(0.999);
 });

 afterEach(() => {
  randomStub.restore();
 });

 it('shows the reconnecting banner and recovers the app without refresh', async () => {
  const program = 'root = Card("Hello", [t])\nt = Text("world")';
  const getArtifact = stub().resolves(pageAppResponse(program));
  const getPageAppState = stub().resolves(stateResponse({}, 'state-hash-1'));
  const mergePageAppState = stub().resolves(
   create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
  );
  const clearArtifact = stub().resolves({});

  // First watch call: yields INITIAL then dies (suspension). Second
  // call (retry): healthy open stream.
  let callCount = 0;
  const watchArtifact = stub().callsFake(() => {
   callCount += 1;
   if (callCount === 1) {
    return (async function*() {
     yield create(WatchPageAppResponseSchema, {
      kind: WatchPageAppResponse_Kind.INITIAL,
      source: program,
     });
     // Simulate the suspension: stream tears down with a network error.
     throw new Error('network connection lost');
    })();
   }
   return openWatchStream({ kind: WatchPageAppResponse_Kind.INITIAL, source: program });
  });

  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = 'stub-page';
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: getArtifact, clearPageApp: clearArtifact, watchPageApp: watchArtifact };
  clients['stateClient'] = { getPageAppState, mergePageAppState };
  document.body.appendChild(el);
  await el.updateComplete;

  // Initial render happened before the stream died.
  const textAfterFirst = () => el.shadowRoot?.textContent ?? '';
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(textAfterFirst()).to.include('Hello');

  // Suspended: stream dies → reconnecting banner (NOT the error screen).
  await new Promise((resolve) => setTimeout(resolve, 30));
  expect(el.shadowRoot?.querySelector('error-display')).to.not.exist;

  // Recovery ladder fires (first backoff = min(cap, 1000 * 2^0) with
  // jitter 0.999 → ~1s). Wait for the retried load.
  await new Promise((resolve) => setTimeout(resolve, 1300));
  await el.updateComplete;

  // Watch was called twice: original + recovery attempt.
  expect(callCount).to.equal(2);
  // App recovered: hydrated again, banner gone, no error screen.
  expect(el.shadowRoot?.textContent ?? '').to.include('Hello');
  expect(el.shadowRoot?.querySelector('.reconnecting-note')).to.not.exist;
  expect(el.shadowRoot?.querySelector('error-display')).to.not.exist;
  el.remove();
 });

 it('recovers on visibility return without waiting the backoff', async () => {
  // Shrink the ladder for deterministic, fast timings.
  const HostClass = WikiPageAppHost as unknown as {
   RETRY_BASE_MS: number;
   RETRY_MAX_ATTEMPTS: number;
   RETRY_MAX_MS: number;
  };
  const saved = { BASE: HostClass.RETRY_BASE_MS, MAX: HostClass.RETRY_MAX_ATTEMPTS, CAP: HostClass.RETRY_MAX_MS };
  HostClass.RETRY_BASE_MS = 200;
  HostClass.RETRY_MAX_ATTEMPTS = 5;
  HostClass.RETRY_MAX_MS = 400;

  const program = 'root = Card("Hello", [t])\nt = Text("world")';
  const getArtifact = stub().resolves(pageAppResponse(program));
  const getPageAppState = stub().resolves(stateResponse({}, 'state-hash-1'));
  // Watch dies on the FIRST call only (suspension); retries healthy.
  let watchCalls = 0;
  const watchArtifact = stub().callsFake(() => {
   watchCalls += 1;
   if (watchCalls === 1) {
    return (async function*() {
     yield create(WatchPageAppResponseSchema, { kind: WatchPageAppResponse_Kind.INITIAL, source: program });
     throw new Error('network connection lost');
    })();
   }
   return openWatchStream({ kind: WatchPageAppResponse_Kind.INITIAL, source: program });
  });
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = 'stub-page';
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: getArtifact, clearPageApp: stub(), watchPageApp: watchArtifact };
  clients['stateClient'] = { getPageAppState, mergePageAppState: stub() };
  document.body.appendChild(el);

  // Wait for the reconnecting state (stream died, ladder running).
  const waitForReconnecting = async () => {
   const deadline = Date.now() + 3000;
   while (Date.now() < deadline) {
    await el.updateComplete;
    if (el.shadowRoot?.querySelector('.reconnecting-note')) return;
    await new Promise((resolve) => setTimeout(resolve, 100));
   }
  };
  await waitForReconnecting();

  // Mid-ladder: reconnecting banner is showing. Tab becomes visible →
  // immediate recovery instead of waiting the jitter delay.
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' });
  document.dispatchEvent(new Event('visibilitychange'));

  const deadline3 = Date.now() + 5000;
  let visibleRecovered = false;
  while (Date.now() < deadline3 && !visibleRecovered) {
   await el.updateComplete;
   visibleRecovered = el.shadowRoot?.textContent?.includes('Hello') === true
    && !el.shadowRoot?.querySelector('.reconnecting-note');
   if (!visibleRecovered) await new Promise((resolve) => setTimeout(resolve, 200));
  }
  expect(visibleRecovered).to.be.true;
  expect(watchCalls).to.be.greaterThan(1);
  el.remove();
  HostClass.RETRY_BASE_MS = saved.BASE;
  HostClass.RETRY_MAX_ATTEMPTS = saved.MAX;
  HostClass.RETRY_MAX_MS = saved.CAP;
 });
});
// Issue #1283 bug 1 regression: load() detected the terminal NotFound case
// by matching the error *message* for the substring 'NotFound'. connect-web
// formats Go codes.NotFound as '[not_found] …' (lowercase), so the branch
// never matched: a page with no page app walked the whole retry ladder and
// surfaced a bogus 'failed after N retries' error. Terminal detection must
// use the shared isTerminal() helper (code-based), exactly like
// hydrateState and watch.
describe('WikiPageAppHost terminal NotFound on load', () => {
 it('should not schedule a retry when GetPageApp rejects with NotFound', async () => {
  const notFound = new ConnectError('no page app: stub-page', Code.NotFound);
  const getArtifact = stub().rejects(notFound);
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = 'stub-page';
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: getArtifact, clearPageApp: stub(), watchPageApp: stub() };
  clients['stateClient'] = { getPageAppState: stub().resolves(stateResponse({}, 'state-hash-1')), mergePageAppState: stub() };
  // Replace the retry ladder with a counting spy: no timers are armed, so
  // the test needs no real-time waits — a buggy scheduleRetry call is
  // synchronously observable through the async load() catch path.
  let ladderRuns = 0;
  (el as unknown as { scheduleRetry: () => void }).scheduleRetry = () => { ladderRuns += 1; };
  document.body.appendChild(el);
  // Double updateComplete: one settle for the initial render; the second
  // pumps the async load() catch path so a buggy scheduleRetry call has
  // already happened before the assertion.
  await el.updateComplete;
  await el.updateComplete;

  expect(getArtifact.callCount).to.equal(1);
  expect(ladderRuns).to.equal(0);
  // Terminal NotFound renders the app-less state, not a reconnecting
  // banner or a retry-ladder error screen. Boolean-shaped so the
  // assertion message stays a primitive (WTR serializes failures with
  // structuredClone — a sinon stub in `actual` hangs the session).
  const shadow = el.shadowRoot;
  expect(shadow?.querySelector('.reconnecting-note') == null).to.equal(true);
  expect(shadow?.querySelector('error-display') == null).to.equal(true);
  expect((shadow?.textContent ?? '').includes('retries')).to.equal(false);
  el.remove();
 });

 it('should surface non-NotFound terminal errors instead of retrying or parking on the busy shell', async () => {
  // Control for the terminal branch's other codes: a PermissionDenied
  // can't be fixed by retrying — it must show the actual error, not the
  // reconnecting banner or an indefinite busy placeholder.
  const denied = new ConnectError('not allowed', Code.PermissionDenied);
  const getArtifact = stub().rejects(denied);
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = 'stub-page';
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: getArtifact, clearPageApp: stub(), watchPageApp: stub() };
  clients['stateClient'] = { getPageAppState: stub().resolves(stateResponse({}, 'h')), mergePageAppState: stub() };
  let ladderRuns = 0;
  (el as unknown as { scheduleRetry: () => void }).scheduleRetry = () => { ladderRuns += 1; };
  document.body.appendChild(el);
  await el.updateComplete;
  await el.updateComplete;

  expect(getArtifact.callCount).to.equal(1);
  expect(ladderRuns).to.equal(0);
  const shadow = el.shadowRoot;
  expect(shadow?.querySelector('.reconnecting-note') == null).to.equal(true);
  expect(shadow?.querySelector('error-display') != null).to.equal(true);
  el.remove();
 });

 it('should still schedule a retry on a transient non-connect error', async () => {
  // Control guarding the terminal branch against over-matching: plain
  // Errors (not ConnectErrors) must still enter the retry ladder.
  const getArtifact = stub().rejects(new Error('network connection lost'));
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = 'stub-page';
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: getArtifact, clearPageApp: stub(), watchPageApp: stub() };
  clients['stateClient'] = { getPageAppState: stub().resolves(stateResponse({}, 'h')), mergePageAppState: stub() };
  let ladderRuns = 0;
  (el as unknown as { scheduleRetry: () => void }).scheduleRetry = () => { ladderRuns += 1; };
  document.body.appendChild(el);
  await el.updateComplete;
  await el.updateComplete;

  expect(getArtifact.callCount).to.equal(1);
  expect(ladderRuns).to.equal(1);
  el.remove();
 });
});

// Issue #1283 bug 2 regression: toolProvider() resolved `page` from the
// program-supplied args (argPage(args, this.page)) for EVERY allowed RPC,
// including the three PageAppStateService methods. A Lang program could
// declare Mutation("MergePageAppState", { page: "other-page", … }) and
// read/merge/delete ANOTHER page's app state. Page app state is
// own-page-only: the host must pin all three state RPCs to its own page
// and ignore args.page entirely.
describe('WikiPageAppHost toolProvider state page pinning', () => {
 // toolProvider() is private on the host; the test seam is an unchecked
 // cast to a named local shape (same pattern as the client swaps in
 // stubbedHost above).
 type ToolProviderHost = { toolProvider(): { callTool(t: string, a: Record<string, unknown>): Promise<unknown> } };
 type StateClient = Record<string, SinonStub>;

 function hostWithStateClient(stateClient: StateClient, page = 'my-page'): { provider: ToolProviderHost; el: WikiPageAppHost } {
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  el.page = page;
  const clients = el as unknown as Record<string, Record<string, unknown>>;
  clients['pageAppClient'] = { getPageApp: stub(), clearPageApp: stub(), watchPageApp: stub() };
  clients['stateClient'] = stateClient;
  // No connection needed: toolProvider() is a plain method over the
  // swapped-in client stubs.
  return { provider: el as unknown as ToolProviderHost, el };
 }

 let stateClient: StateClient;

 beforeEach(() => {
  stateClient = {
   getPageAppState: stub().resolves(stateResponse({}, 'hash-a')),
   mergePageAppState: stub().resolves(create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'hash-b' })),
  };
 });

 it('pins GetPageAppState to the host page even when args name another page', async () => {
  const { provider, el } = hostWithStateClient(stateClient);
  const { callTool } = provider.toolProvider();
  await callTool('GetPageAppState', { page: 'other-page' });
  expect(stateClient['getPageAppState']?.callCount).to.equal(1);
  expect((stateClient['getPageAppState']?.firstCall.args[0] as { page: string } | undefined)?.page).to.equal('my-page');
  el.remove();
 });

 it('pins MergePageAppState to the host page even when args name another page', async () => {
  const { provider, el } = hostWithStateClient(stateClient);
  const { callTool } = provider.toolProvider();
  await callTool('MergePageAppState', { page: 'other-page', state: { counter: 1 } });
  expect(stateClient['mergePageAppState']?.callCount).to.equal(1);
  expect((stateClient['mergePageAppState']?.firstCall.args[0] as { page: string } | undefined)?.page).to.equal('my-page');
  el.remove();
 });

 it('pins DeletePageAppState to the host page even when args name another page', async () => {
  stateClient['deletePageAppState'] = stub().resolves({});
  const { provider, el } = hostWithStateClient(stateClient);
  const { callTool } = provider.toolProvider();
  await callTool('DeletePageAppState', { page: 'other-page', stateExpectedVersionHash: 'h' });
  expect(stateClient['deletePageAppState']?.callCount).to.equal(1);
  expect((stateClient['deletePageAppState']?.firstCall.args[0] as { page: string } | undefined)?.page).to.equal('my-page');
  el.remove();
 });
});

describe('WikiPageAppHost live Input keystroke reactivity (Issue #1607)', () => {
 let stubs: StubbedHost;
 let mergeCalls: Record<string, unknown>[];
 let input: HTMLInputElement;
 let button: HTMLButtonElement;

 beforeEach(async () => {
  stubs = await stubbedHost([
   '$itemName = ""',
   'itemInput = Input("Item name", $itemName, @Set($itemName, $value))',
   'sendBtn = Button("Send", @ToAssistant("Update: " + $itemName), "primary", $itemName == "")',
   'root = Card("Quick Update", [itemInput, sendBtn])',
  ].join('\n'));
  mergeCalls = [];
  const clients = stubs.el as unknown as { stateClient: Record<string, unknown> };
  clients.stateClient['mergePageAppState'] = stub().callsFake((req: { state: Record<string, unknown> }) => {
   mergeCalls.push({ ...req.state });
   return Promise.resolve(
    create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-live' }),
   );
  });
  await stubs.el.updateComplete;
  input = stubs.el.shadowRoot?.querySelector<HTMLInputElement>('input.wiki-page-app-input') as HTMLInputElement;
  button = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button') as HTMLButtonElement;
 });

 it('starts with the submit button disabled when $itemName is empty', () => {
  expect(button.disabled).to.be.true;
 });

 describe('when the user types a character without blurring', () => {
  beforeEach(async () => {
   input.value = 'Eggs';
   input.dispatchEvent(new Event('input', { bubbles: true }));
   await stubs.el.updateComplete;
  });

  it('enables the reactive submit button immediately on keystroke', () => {
   const refreshedButton = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
   expect(refreshedButton?.disabled).to.be.false;
  });

  it('debounces the server-side MergePageAppState RPC instead of flushing on every keystroke', () => {
   expect(mergeCalls).to.have.lengthOf(0);
  });

  describe('when the input later commits via change (blur/Enter)', () => {
   beforeEach(async () => {
    input.dispatchEvent(new Event('change', { bubbles: true }));
    await stubs.el.updateComplete;
    await new Promise((resolve) => setTimeout(resolve, 10));
   });

   it('flushes the live $itemName state to PageAppStateService immediately', () => {
    expect(mergeCalls).to.have.lengthOf(1);
    expect(mergeCalls[0]?.['$itemName']).to.equal('Eggs');
   });
  });
 });
});

async function flushAsyncMicrotasks(rounds = 8): Promise<void> {
 for (let i = 0; i < rounds; i += 1) {
  await Promise.resolve();
 }
}

describe('WikiPageAppHost self-page frontmatter mutations (Issue #1623)', () => {
 type ToolProviderHost = { toolProvider(): { callTool(t: string, a: Record<string, unknown>): Promise<unknown> } };

 describe('when a program invokes MergeFrontmatter or PatchFrontmatter naming another page', () => {
  let mergeFrontmatterStub: SinonStub;
  let patchFrontmatterStub: SinonStub;
  let el: WikiPageAppHost;

  beforeEach(async () => {
   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   mergeFrontmatterStub = stub().resolves(create(MergeFrontmatterResponseSchema, { frontmatter: {} }));
   patchFrontmatterStub = stub().resolves(create(PatchFrontmatterResponseSchema, { frontmatter: {} }));
   const internal = el as unknown as {
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.frontmatterClient = {
    mergeFrontmatter: mergeFrontmatterStub,
    patchFrontmatter: patchFrontmatterStub,
   };
   internal.dataWatchBus = new PageDataWatchBus();

   const { callTool } = (el as unknown as ToolProviderHost).toolProvider();
   await callTool('api_v1_Frontmatter_MergeFrontmatter', {
    page: 'secret_other_page',
    frontmatter: { pantry: { last_checked: '2026-12-11' } },
   });
   await callTool('api_v1_Frontmatter_PatchFrontmatter', {
    page: 'secret_other_page',
    path: 'pantry.items',
    match: { name: 'Olive Oil' },
    merge: { status: 'out' },
   });
   await callTool('api_v1_Frontmatter_PatchFrontmatter', {
    page: 'secret_other_page',
    patches: [
     { path: 'pantry.items[name=Milk].status', value: 'out' },
    ],
   });
  });

  afterEach(() => {
   el.remove();
  });

  it('pins MergeFrontmatter to the host page', () => {
   expect(mergeFrontmatterStub.callCount).to.equal(1);
   const req = mergeFrontmatterStub.firstCall.args[0] as { page: string; frontmatter: Record<string, unknown> };
   expect(req.page).to.equal('pantry_inventory');
   expect(req.frontmatter).to.deep.equal({ pantry: { last_checked: '2026-12-11' } });
  });

  it('pins shorthand PatchFrontmatter to the host page', () => {
   expect(patchFrontmatterStub.callCount).to.equal(2);
   const req = patchFrontmatterStub.firstCall.args[0] as {
    page: string;
    path: string;
    match: Record<string, unknown>;
    merge: Record<string, unknown>;
   };
   expect(req.page).to.equal('pantry_inventory');
   expect(req.path).to.equal('pantry.items');
   expect(req.match).to.deep.equal({ name: 'Olive Oil' });
   expect(req.merge).to.deep.equal({ status: 'out' });
  });

  it('pins batch patches PatchFrontmatter to the host page', () => {
   const req = patchFrontmatterStub.secondCall.args[0] as {
    page: string;
    patches: Array<{ path: string }>;
   };
   expect(req.page).to.equal('pantry_inventory');
   expect(req.patches).to.have.lengthOf(1);
   expect(req.patches[0]?.path).to.equal('pantry.items[name=Milk].status');
  });
 });

 describe('when calling frontmatter write tools with malformed arguments', () => {
  let el: WikiPageAppHost;
  let mergeFrontmatterStub: SinonStub;
  let patchFrontmatterStub: SinonStub;
  let badMatchErr: unknown;
  let combinedPatchErr: unknown;
  let badBatchItemErr: unknown;
  let badMergeErr: unknown;

  beforeEach(async () => {
   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   mergeFrontmatterStub = stub().resolves(create(MergeFrontmatterResponseSchema, { frontmatter: {} }));
   patchFrontmatterStub = stub().resolves(create(PatchFrontmatterResponseSchema, { frontmatter: {} }));
   const internal = el as unknown as {
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.frontmatterClient = {
    mergeFrontmatter: mergeFrontmatterStub,
    patchFrontmatter: patchFrontmatterStub,
   };
   internal.dataWatchBus = new PageDataWatchBus();

   const { callTool } = (el as unknown as ToolProviderHost).toolProvider();
   try {
    await callTool('api_v1_Frontmatter_PatchFrontmatter', {
     path: 'pantry.items',
     match: 'Olive Oil',
     value: 'out',
    });
   } catch (err) {
    badMatchErr = err;
   }
   try {
    await callTool('api_v1_Frontmatter_PatchFrontmatter', {
     path: 'pantry.items',
     value: 'out',
     patches: [{ path: 'title', value: 'x' }],
    });
   } catch (err) {
    combinedPatchErr = err;
   }
   try {
    await callTool('api_v1_Frontmatter_PatchFrontmatter', {
     patches: ['not-an-object'],
    });
   } catch (err) {
    badBatchItemErr = err;
   }
   try {
    await callTool('api_v1_Frontmatter_MergeFrontmatter', {
     frontmatter: 'not-an-object',
    });
   } catch (err) {
    badMergeErr = err;
   }
  });

  afterEach(() => {
   el.remove();
  });

  it('rejects non-object match instead of overwriting the array', () => {
   expect(badMatchErr).to.be.instanceOf(Error);
   expect((badMatchErr as Error).message).to.include('"match" must be an object');
  });

  it('rejects combining patches with shorthand patch fields', () => {
   expect(combinedPatchErr).to.be.instanceOf(Error);
   expect((combinedPatchErr as Error).message).to.include('cannot combine');
  });

  it('rejects non-object entries in patches array', () => {
   expect(badBatchItemErr).to.be.instanceOf(Error);
   expect((badBatchItemErr as Error).message).to.include('patches[0]');
  });

  it('rejects missing or non-object frontmatter in MergeFrontmatter', () => {
   expect(badMergeErr).to.be.instanceOf(Error);
   expect((badMergeErr as Error).message).to.include('"frontmatter" object');
  });

  it('never dispatches malformed write RPCs', () => {
   expect(patchFrontmatterStub.callCount).to.equal(0);
   expect(mergeFrontmatterStub.callCount).to.equal(0);
  });
 });

 describe('when clicking a button wired to Action([@Call(...), @Notify(...), @ToAssistant(...)])', () => {
  let stubs: StubbedHost;
  let patchFrontmatterStub: SinonStub;
  let sendMessageStub: SinonStub;

  beforeEach(async () => {
   const program = [
    'btn = Button("Mark Out", Action([',
    '  @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: "Olive Oil" }, merge: { status: "out" } }),',
    '  @Notify("Marked out!", "success"),',
    '  @ToAssistant("Olive Oil is out"),',
    ']))',
    'root = Card("Pantry", [btn])',
   ].join('\n');
   stubs = await stubbedHost(program);
   patchFrontmatterStub = stub().resolves(create(PatchFrontmatterResponseSchema, { frontmatter: {} }));
   sendMessageStub = stub().resolves({});
   const internal = stubs.el as unknown as {
    frontmatterClient: Record<string, unknown>;
    chatClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.frontmatterClient['patchFrontmatter'] = patchFrontmatterStub;
   internal.chatClient['sendMessage'] = sendMessageStub;
   internal.dataWatchBus = new PageDataWatchBus();
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   stubs.el.remove();
  });

  describe('when @Call succeeds', () => {
   beforeEach(async () => {
    const btn = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
    btn?.click();
    await flushAsyncMicrotasks();
    await stubs.el.updateComplete;
   });

   it('executes PatchFrontmatter pinned to the host page', () => {
    expect(patchFrontmatterStub.callCount).to.equal(1);
    const req = patchFrontmatterStub.firstCall.args[0] as { page: string; path: string };
    expect(req.page).to.equal('stub-page');
    expect(req.path).to.equal('pantry.items');
   });

   it('shows the @Notify toast after success', () => {
    expect(stubs.el.shadowRoot?.querySelector('.wiki-page-app-toast')?.textContent).to.include('Marked out!');
   });

   it('runs the subsequent @ToAssistant step after success', () => {
    expect(sendMessageStub.callCount).to.equal(1);
   });
  });

  describe('when @Call fails', () => {
   beforeEach(async () => {
    patchFrontmatterStub.rejects(new ConnectError('reserved namespace wiki', Code.InvalidArgument));
    const btn = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
    btn?.click();
    await flushAsyncMicrotasks();
    await stubs.el.updateComplete;
   });

   it('halts subsequent @Notify step', () => {
    expect(stubs.el.shadowRoot?.querySelector('.wiki-page-app-toast')).to.not.exist;
   });

   it('halts subsequent @ToAssistant step', () => {
    expect(sendMessageStub.callCount).to.equal(0);
   });

   it('surfaces the error through error-display', () => {
    expect(stubs.el.shadowRoot?.querySelector('error-display')).to.exist;
   });
  });
 });

 describe('when clicking a button wired to @Run(mutation)', () => {
  let stubs: StubbedHost;
  let patchFrontmatterStub: SinonStub;
  let sendMessageStub: SinonStub;

  beforeEach(async () => {
   const program = [
    '$target = "Olive Oil"',
    'markOut = Mutation("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: $target }, merge: { status: "out" } })',
    'btn = Button("Mark Out", Action([@Set($target, "Eggs"), @Run(markOut), @ToAssistant("Done")]))',
    'root = Card("Pantry", [btn])',
   ].join('\n');
   stubs = await stubbedHost(program);
   patchFrontmatterStub = stub().resolves(create(PatchFrontmatterResponseSchema, { frontmatter: {} }));
   sendMessageStub = stub().resolves({});
   const internal = stubs.el as unknown as {
    frontmatterClient: Record<string, unknown>;
    chatClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.frontmatterClient['patchFrontmatter'] = patchFrontmatterStub;
   internal.chatClient['sendMessage'] = sendMessageStub;
   internal.dataWatchBus = new PageDataWatchBus();
   await stubs.el.updateComplete;
  });

  afterEach(() => {
   stubs.el.remove();
  });

  describe('when the mutation succeeds', () => {
   beforeEach(async () => {
    const btn = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
    btn?.click();
    await flushAsyncMicrotasks();
    await stubs.el.updateComplete;
   });

   it('evaluates the Mutation against the @Set-updated $target', () => {
    expect(patchFrontmatterStub.callCount).to.equal(1);
    const req = patchFrontmatterStub.firstCall.args[0] as { match: Record<string, unknown> };
    expect(req.match).to.deep.equal({ name: 'Eggs' });
   });

   it('proceeds to @ToAssistant after mutation success', () => {
    expect(sendMessageStub.callCount).to.equal(1);
   });
  });

  describe('when the mutation fails', () => {
   beforeEach(async () => {
    patchFrontmatterStub.rejects(new ConnectError('no element matched', Code.NotFound));
    const btn = stubs.el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
    btn?.click();
    await flushAsyncMicrotasks();
    await stubs.el.updateComplete;
   });

   it('halts subsequent @ToAssistant step', () => {
    expect(sendMessageStub.callCount).to.equal(0);
   });
  });
 });
});

describe('WikiPageAppHost Query() auto-refresh on DATA_CHANGED (Issue #1625)', () => {
 describe('when WatchPageApp emits rapid DATA_CHANGED events on a top-level host', () => {
  let clock: SinonFakeTimers;
  let el: WikiPageAppHost;
  let getFrontmatterStub: SinonStub;
  let pushEvent: (evt: WatchPageAppResponse) => void;
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   clock = useFakeTimers();
   const program = [
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { status: "loading" } })',
    'root = Card("Pantry", Text("Status: " + fm.frontmatter.status))',
   ].join('\n');

   bus = new PageDataWatchBus();
   let callIndex = 0;
   getFrontmatterStub = stub().callsFake(() => {
    callIndex += 1;
    const status = callIndex === 1 ? 'in_stock' : 'out';
    return Promise.resolve(create(GetFrontmatterResponseSchema, {
     frontmatter: { status },
    }));
   });

   const queue: WatchPageAppResponse[] = [];
   let wake: (() => void) | null = null;
   pushEvent = (evt: WatchPageAppResponse) => {
    queue.push(evt);
    wake?.();
    wake = null;
   };

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => (async function* () {
    yield create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.INITIAL,
     source: program,
     dataVersionHash: 'data-hash-1',
    });
    while (!opts?.signal?.aborted) {
     while (queue.length > 0) {
      const next = queue.shift();
      if (next !== undefined) yield next;
     }
     await new Promise<void>((resolve) => {
      wake = resolve;
      opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
     });
    }
   })());
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 'state-1'));
   internal.frontmatterClient['getFrontmatter'] = getFrontmatterStub;

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;

   // Push 3 rapid DATA_CHANGED events — debounce must coalesce them into 1 refetch.
   pushEvent(create(WatchPageAppResponseSchema, { kind: WatchPageAppResponse_Kind.DATA_CHANGED, dataVersionHash: 'data-hash-2' }));
   pushEvent(create(WatchPageAppResponseSchema, { kind: WatchPageAppResponse_Kind.DATA_CHANGED, dataVersionHash: 'data-hash-3' }));
   pushEvent(create(WatchPageAppResponseSchema, { kind: WatchPageAppResponse_Kind.DATA_CHANGED, dataVersionHash: 'data-hash-4' }));

   await flushAsyncMicrotasks();
   await clock.tickAsync(150);
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
   clock.restore();
  });

  it('coalesces rapid DATA_CHANGED events into a single debounced query refetch', () => {
   expect(getFrontmatterStub.callCount).to.equal(2);
  });

  it('re-renders the updated query binding in place', () => {
   expect(el.shadowRoot?.textContent).to.include('Status: out');
  });

  describe('when UPDATED arrives with a newer dataVersionHash', () => {
   beforeEach(async () => {
    pushEvent(create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.UPDATED,
     source: [
      'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { status: "loading" } })',
      'root = Card("Pantry v2", Text("Status: " + fm.frontmatter.status))',
     ].join('\n'),
     dataVersionHash: 'data-hash-5',
    }));
    await flushAsyncMicrotasks();
    await clock.tickAsync(150);
    await flushAsyncMicrotasks();
    await el.updateComplete;
   });

   it('invalidates and refetches active Query bindings on UPDATED data changes', () => {
    expect(getFrontmatterStub.callCount).to.equal(3);
   });
  });
 });

 describe('when a host has both self-page and cross-page Query() bindings', () => {
  let clock: SinonFakeTimers;
  let el: WikiPageAppHost;
  let getFrontmatterStub: SinonStub;
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   clock = useFakeTimers();
   const program = [
    'selfFm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { label: "self-init" } })',
    'otherFm = Query("api_v1_Frontmatter_GetFrontmatter", { page: "other_page" }, { frontmatter: { label: "other-init" } })',
    'root = Card("Cross", Stack([Text("Self: " + selfFm.frontmatter.label), Text("Other: " + otherFm.frontmatter.label)]))',
   ].join('\n');

   bus = new PageDataWatchBus();
   let otherCalls = 0;
   getFrontmatterStub = stub().callsFake((req: { page: string }) => {
    if (req.page === 'other_page') {
     otherCalls += 1;
     return Promise.resolve(create(GetFrontmatterResponseSchema, {
      frontmatter: { label: otherCalls === 1 ? 'other-v1' : 'other-v2' },
     }));
    }
    return Promise.resolve(create(GetFrontmatterResponseSchema, {
     frontmatter: { label: 'self-v1' },
    }));
   });

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => (async function* () {
    yield create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.INITIAL,
     source: program,
     dataVersionHash: 'h-1',
    });
    await new Promise<void>((resolve) => {
     opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
    });
   })());
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 'state-1'));
   internal.frontmatterClient['getFrontmatter'] = getFrontmatterStub;

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;

   // Publish a change ONLY for other_page.
   bus.publish('other_page', 'other-hash-2');
   await clock.tickAsync(150);
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
   clock.restore();
  });

  it('refetches only the query targeting the changed cross-page', () => {
   const selfCalls = getFrontmatterStub.getCalls().filter((c) => (c.args[0] as { page: string }).page === 'pantry_inventory');
   const otherPageCalls = getFrontmatterStub.getCalls().filter((c) => (c.args[0] as { page: string }).page === 'other_page');
   expect(selfCalls).to.have.lengthOf(1);
   expect(otherPageCalls).to.have.lengthOf(2);
  });

  it('updates the cross-page binding in place', () => {
   expect(el.shadowRoot?.textContent).to.include('Other: other-v2');
  });
 });

 describe('when an inline host has an active Query() on a page without a top-level app', () => {
  let clock: SinonFakeTimers;
  let inlineEl: WikiPageAppHost;
  let watchPageAppStub: SinonStub;
  let getFrontmatterStub: SinonStub;
  let bus: PageDataWatchBus;

  function toBase64Utf8(source: string): string {
   const bytes = new TextEncoder().encode(source);
   let binary = '';
   for (const b of bytes) binary += String.fromCharCode(b);
   return btoa(binary);
  }

  beforeEach(async () => {
   clock = useFakeTimers();
   const program = [
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { stock: "pending" } })',
    'root = Card("Inline Stock", Text("Stock: " + fm.frontmatter.stock))',
   ].join('\n');

   bus = new PageDataWatchBus();
   let calls = 0;
   getFrontmatterStub = stub().callsFake(() => {
    calls += 1;
    return Promise.resolve(create(GetFrontmatterResponseSchema, {
     frontmatter: { stock: calls === 1 ? 'full' : 'empty' },
    }));
   });

   const inlineEmitter: { push: ((evt: WatchPageAppResponse) => void) | null } = { push: null };
   watchPageAppStub = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => {
    const queue: WatchPageAppResponse[] = [];
    let wake: (() => void) | null = null;
    inlineEmitter.push = (evt: WatchPageAppResponse) => {
     queue.push(evt);
     wake?.();
     wake = null;
    };
    return (async function* () {
     while (!opts?.signal?.aborted) {
      while (queue.length > 0) {
       const next = queue.shift();
       if (next !== undefined) yield next;
      }
      await new Promise<void>((resolve) => {
       wake = resolve;
       opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
      });
     }
    })();
   });

   inlineEl = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   inlineEl.setAttribute('page', 'inline_pantry');
   inlineEl.setAttribute('inline', 'true');
   inlineEl.setAttribute('data-source-b64', toBase64Utf8(program));
   const internal = inlineEl as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['watchPageApp'] = watchPageAppStub;
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 'h1'));
   internal.frontmatterClient['getFrontmatter'] = getFrontmatterStub;

   document.body.appendChild(inlineEl);
   await flushAsyncMicrotasks();
   await inlineEl.updateComplete;

   inlineEmitter.push?.(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.DATA_CHANGED,
    dataVersionHash: 'inline-hash-2',
   }));
   await flushAsyncMicrotasks();
   await clock.tickAsync(150);
   await flushAsyncMicrotasks();
   await inlineEl.updateComplete;
  });

  afterEach(() => {
   inlineEl.remove();
   bus.reset();
   clock.restore();
  });

  it('opens one shared watch stream through the watch bus', () => {
   expect(watchPageAppStub.callCount).to.equal(1);
  });

  it('refetches the inline Query binding automatically', () => {
   expect(getFrontmatterStub.callCount).to.equal(2);
   expect(inlineEl.shadowRoot?.textContent).to.include('Stock: empty');
  });
 });

 describe('when using $value inside @Call, @Notify, and @Navigate actions', () => {
  let el: WikiPageAppHost;
  let patchStub: SinonStub;
  let navigatedPaths: string[];
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   bus = new PageDataWatchBus();
   navigatedPaths = [];
   patchStub = stub().resolves(create(PatchFrontmatterResponseSchema, { frontmatter: {} }));

   const program = [
    'root = Card("Controls", Stack([',
    '  Select("Status", "in_stock", Action([@Call("PatchFrontmatter", { path: "pantry.items[0].status", value: $value }), @Notify("Set to " + $value, "success")]), ["in_stock", "low", "out"]),',
    '  Button("Go View", @Navigate("grocery_list")),',
    '  Button("Go Bare", @Navigate("pomodoro", true)),',
    '  Button("Bad Nav", @Navigate("../etc/passwd")),',
    ']))',
   ].join('\n');

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
    navigateToPath: (path: string) => void;
   };
   internal.dataWatchBus = bus;
   internal.navigateToPath = (path: string) => { navigatedPaths.push(path); };
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().returns(openWatchStream({
    kind: WatchPageAppResponse_Kind.INITIAL,
    source: program,
   }));
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 's-1'));
   internal.frontmatterClient['patchFrontmatter'] = patchStub;

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
  });

  describe('when Select changes value', () => {
   beforeEach(async () => {
    const select = el.shadowRoot?.querySelector<HTMLSelectElement>('select.wiki-page-app-select');
    if (select) {
     select.value = 'out';
     select.dispatchEvent(new Event('change'));
    }
    await flushAsyncMicrotasks();
    await el.updateComplete;
   });

   it('passes the live selected $value into @Call PatchFrontmatter', () => {
    expect(patchStub.callCount).to.equal(1);
    const req = patchStub.firstCall.args[0] as { page: string; path: string; value?: { kind?: { case?: string; value?: unknown } } };
    expect(req.page).to.equal('pantry_inventory');
    expect(req.path).to.equal('pantry.items[0].status');
    expect(req.value?.kind?.value).to.equal('out');
   });

   it('interpolates $value into @Notify toast message', () => {
    expect(el.shadowRoot?.querySelector('.wiki-page-app-toast-message')?.textContent).to.equal('Set to out');
   });
  });

  describe('when @Navigate buttons are clicked', () => {
   beforeEach(async () => {
    const buttons = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('button.wiki-page-app-button') ?? []);
    buttons[0]?.click();
    buttons[1]?.click();
    await el.updateComplete;
   });

   it('navigates to /view and /bare routes safely', () => {
    expect(navigatedPaths).to.deep.equal(['/grocery_list/view', '/pomodoro/bare']);
   });
  });

  describe('when @Navigate receives an unsafe page identifier', () => {
   beforeEach(async () => {
    const buttons = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('button.wiki-page-app-button') ?? []);
    buttons[2]?.click();
    await el.updateComplete;
   });

   it('surfaces an action error without navigating', () => {
    expect(navigatedPaths).to.deep.equal([]);
    expect(el.shadowRoot?.querySelector('error-display')).to.exist;
   });
  });
 });

 describe('when WatchPageApp delivers remote STATE_CHANGED events', () => {
  let el: WikiPageAppHost;
  let pushEvent: (evt: WatchPageAppResponse) => void;
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   bus = new PageDataWatchBus();
   const program = [
    '$tab = "All"',
    'root = Card("Synced", Text("Active Tab: " + $tab))',
   ].join('\n');

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => {
    const queue: WatchPageAppResponse[] = [];
    let wake: (() => void) | null = null;
    pushEvent = (evt: WatchPageAppResponse) => {
     queue.push(evt);
     wake?.();
     wake = null;
    };
    return (async function* () {
     yield create(WatchPageAppResponseSchema, {
      kind: WatchPageAppResponse_Kind.INITIAL,
      source: program,
      dataVersionHash: 'd-1',
      stateVersionHash: 's-1',
     });
     while (!opts?.signal?.aborted) {
      while (queue.length > 0) {
       const next = queue.shift();
       if (next !== undefined) yield next;
      }
      await new Promise<void>((resolve) => {
       wake = resolve;
       opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
      });
     }
    })();
   });
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({ $tab: 'All' }, 's-1'));

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;

   pushEvent(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.STATE_CHANGED,
    stateVersionHash: 's-2',
    state: { $tab: 'Proteins' },
   }));
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
  });

  it('hydrates remote $state changes into the rendered DOM live', () => {
   expect(el.shadowRoot?.textContent).to.include('Active Tab: Proteins');
  });

  describe('when DeletePageAppState broadcasts an empty STATE_CHANGED', () => {
   beforeEach(async () => {
    pushEvent(create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.STATE_CHANGED,
     stateVersionHash: 's-empty',
     state: {},
    }));
    await flushAsyncMicrotasks();
    await el.updateComplete;
   });

   it('resets $variables back to declared defaults', () => {
    expect(el.shadowRoot?.textContent).to.include('Active Tab: All');
   });
  });
 });

 describe('when a host runs a site-wide ListPagesByFrontmatter Query()', () => {
  let clock: SinonFakeTimers;
  let el: WikiPageAppHost;
  let listPagesStub: SinonStub;
  let watchSiteStub: SinonStub;
  let pushSiteEvent: (evt: WatchSiteChangesResponse) => void;
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   clock = useFakeTimers();
   bus = new PageDataWatchBus();
   let calls = 0;
   listPagesStub = stub().callsFake(() => {
    calls += 1;
    return Promise.resolve(create(ListPagesByFrontmatterResponseSchema, {
     results: calls === 1
      ? [{ identifier: 'pasta', frontmatterValues: { title: 'Pasta' }, contentExcerpt: '' }]
      : [
       { identifier: 'pasta', frontmatterValues: { title: 'Pasta' }, contentExcerpt: '' },
       { identifier: 'tacos', frontmatterValues: { title: 'Tacos' }, contentExcerpt: '' },
      ],
    }));
   });

   watchSiteStub = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => {
    const queue: WatchSiteChangesResponse[] = [];
    let wake: (() => void) | null = null;
    pushSiteEvent = (evt: WatchSiteChangesResponse) => {
     queue.push(evt);
     wake?.();
     wake = null;
    };
    return (async function* () {
     yield create(WatchSiteChangesResponseSchema, { page: '', sequence: 0n });
     while (!opts?.signal?.aborted) {
      while (queue.length > 0) {
       const next = queue.shift();
       if (next !== undefined) yield next;
      }
      await new Promise<void>((resolve) => {
       wake = resolve;
       opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
      });
     }
    })();
   });

   const program = [
    'recipes = Query("ListPagesByFrontmatter", { matchKey: "type", matchValue: "recipe" }, { results: [] })',
    'root = Card("Recipes", Text("Count: " + @Count(recipes.results)))',
   ].join('\n');

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'recipe_dashboard';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    searchClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().returns(openWatchStream({
    kind: WatchPageAppResponse_Kind.INITIAL,
    source: program,
   }));
   internal.pageAppClient['watchSiteChanges'] = watchSiteStub;
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 's-1'));
   internal.searchClient['listPagesByFrontmatter'] = listPagesStub;

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;

   pushSiteEvent(create(WatchSiteChangesResponseSchema, { page: 'tacos', sequence: 1n }));
   await flushAsyncMicrotasks();
   await clock.tickAsync(350);
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
   clock.restore();
  });

  it('subscribes to WatchSiteChanges once and refetches the index query automatically', () => {
   expect(watchSiteStub.callCount).to.equal(1);
   expect(listPagesStub.callCount).to.equal(2);
   expect(el.shadowRoot?.textContent).to.include('Count: 2');
  });
 });

 describe('when a local @Call(PatchFrontmatter) mutates a page with an active Query()', () => {
  let clock: SinonFakeTimers;
  let el: WikiPageAppHost;
  let getFrontmatterStub: SinonStub;
  let patchFrontmatterStub: SinonStub;
  let bus: PageDataWatchBus;

  beforeEach(async () => {
   clock = useFakeTimers();
   const program = [
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", {}, { frontmatter: { qty: 0 } })',
    'btn = Button("+1", @Call("api_v1_Frontmatter_PatchFrontmatter", { path: "qty", increment: 1 }))',
    'root = Card("Counter", Stack([Text("Qty: " + fm.frontmatter.qty), btn]))',
   ].join('\n');

   bus = new PageDataWatchBus();
   let calls = 0;
   getFrontmatterStub = stub().callsFake(() => {
    calls += 1;
    return Promise.resolve(create(GetFrontmatterResponseSchema, {
     frontmatter: { qty: calls === 1 ? 1 : 2 },
    }));
   });
   patchFrontmatterStub = stub().resolves(create(PatchFrontmatterResponseSchema, {
    frontmatter: { qty: 2 },
   }));

   el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
   el.page = 'pantry_inventory';
   const internal = el as unknown as {
    pageAppClient: Record<string, unknown>;
    stateClient: Record<string, unknown>;
    frontmatterClient: Record<string, unknown>;
    dataWatchBus: PageDataWatchBus;
   };
   internal.dataWatchBus = bus;
   internal.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(program));
   internal.pageAppClient['watchPageApp'] = stub().callsFake((_req: unknown, opts?: { signal?: AbortSignal }) => (async function* () {
    yield create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.INITIAL,
     source: program,
     dataVersionHash: 'h-1',
    });
    await new Promise<void>((resolve) => {
     opts?.signal?.addEventListener('abort', () => resolve(), { once: true });
    });
   })());
   internal.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 's-1'));
   internal.frontmatterClient['getFrontmatter'] = getFrontmatterStub;
   internal.frontmatterClient['patchFrontmatter'] = patchFrontmatterStub;

   document.body.appendChild(el);
   await flushAsyncMicrotasks();
   await el.updateComplete;

   const btn = el.shadowRoot?.querySelector<HTMLButtonElement>('button.wiki-page-app-button');
   btn?.click();
   // Flush microtasks WITHOUT advancing fake timers — local mutation should
   // trigger the Query refetch immediately rather than waiting 100ms.
   await flushAsyncMicrotasks();
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
   bus.reset();
   clock.restore();
  });

  it('refetches the active Query immediately without waiting for the debounce timer', () => {
   expect(getFrontmatterStub.callCount).to.equal(2);
  });

  it('renders the refreshed value immediately', () => {
   expect(el.shadowRoot?.textContent).to.include('Qty: 2');
  });
 });
});

describe('WikiPageAppHost bare mode', () => {
 let host: WikiPageAppHost;

 async function mountBareHost(programSource = 'root = Card("Bare App", [t])\nt = Text("hello")'): Promise<WikiPageAppHost> {
  const el = document.createElement('wiki-page-app-host') as WikiPageAppHost;
  await customElements.whenDefined('wiki-page-app-host');
  el.page = 'bare-page';
  el.setAttribute('bare', '');
  const clients = el as unknown as {
   pageAppClient: Record<string, unknown>;
   stateClient: Record<string, unknown>;
  };
  clients.pageAppClient['getPageApp'] = stub().resolves(pageAppResponse(programSource));
  clients.pageAppClient['clearPageApp'] = stub().resolves({});
  clients.pageAppClient['watchPageApp'] = stub().returns(openWatchStream({
   kind: WatchPageAppResponse_Kind.INITIAL,
   source: programSource,
  }));
  clients.stateClient['getPageAppState'] = stub().resolves(stateResponse({}, 'state-hash-1'));
  clients.stateClient['mergePageAppState'] = stub().resolves(
   create(MergePageAppStateResponseSchema, { state: {} as never, stateVersionHash: 'state-hash-2' }),
  );
  document.body.appendChild(el);
  await new Promise((resolve) => setTimeout(resolve, 20));
  await el.updateComplete;
  return el;
 }

 describe('when mounted with the bare attribute', () => {
  beforeEach(async () => {
   host = await mountBareHost();
  });

  afterEach(() => {
   host?.remove();
  });

  it('should render the app content', () => {
   expect(host.shadowRoot?.querySelector('.wiki-page-app-card-title')?.textContent).to.equal('Bare App');
  });

  it('should omit the Remove the app button', () => {
   expect(host.shadowRoot?.querySelector('.wiki-page-app-remove')).to.be.null;
  });

  it('should omit the wiki-chrome wiki-pwa-install element', () => {
   expect(host.shadowRoot?.querySelector('wiki-pwa-install')).to.be.null;
  });

  describe('when an iOS Safari gesturestart event fires', () => {
   let gestureEvent: Event;

   beforeEach(() => {
    gestureEvent = new Event('gesturestart', { cancelable: true, bubbles: true });
    document.dispatchEvent(gestureEvent);
   });

   it('should prevent default to block pinch-to-zoom', () => {
    expect(gestureEvent.defaultPrevented).to.be.true;
   });
  });

  describe('when an iOS Safari gesturechange event fires', () => {
   let gestureEvent: Event;

   beforeEach(() => {
    gestureEvent = new Event('gesturechange', { cancelable: true, bubbles: true });
    document.dispatchEvent(gestureEvent);
   });

   it('should prevent default to block pinch scaling', () => {
    expect(gestureEvent.defaultPrevented).to.be.true;
   });
  });

  describe('when a multi-touch touchmove event fires', () => {
   let moveEvent: Event;

   beforeEach(() => {
    moveEvent = new Event('touchmove', { cancelable: true, bubbles: true });
    Object.defineProperty(moveEvent, 'touches', { value: [{ identifier: 1 }, { identifier: 2 }] });
    document.dispatchEvent(moveEvent);
   });

   it('should prevent default to block multi-finger pinch zoom', () => {
    expect(moveEvent.defaultPrevented).to.be.true;
   });
  });

  describe('when a single-touch touchmove event fires', () => {
   let moveEvent: Event;

   beforeEach(() => {
    moveEvent = new Event('touchmove', { cancelable: true, bubbles: true });
    Object.defineProperty(moveEvent, 'touches', { value: [{ identifier: 1 }] });
    document.dispatchEvent(moveEvent);
   });

   it('should allow normal single-finger scrolling', () => {
    expect(moveEvent.defaultPrevented).to.be.false;
   });
  });

  describe('when disconnected from the DOM', () => {
   let gestureEvent: Event;

   beforeEach(() => {
    host.remove();
    gestureEvent = new Event('gesturestart', { cancelable: true, bubbles: true });
    document.dispatchEvent(gestureEvent);
   });

   it('should remove gesture listeners and not prevent default', () => {
    expect(gestureEvent.defaultPrevented).to.be.false;
   });
  });
 });
});
