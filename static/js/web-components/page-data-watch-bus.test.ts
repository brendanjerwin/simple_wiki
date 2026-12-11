import { expect } from '@open-wc/testing';
import { stub, useFakeTimers, type SinonFakeTimers, type SinonStub } from 'sinon';
import { create } from '@bufbuild/protobuf';
import { ConnectError, Code } from '@connectrpc/connect';
import {
 WatchPageAppResponseSchema,
 WatchPageAppResponse_Kind,
 WatchSiteChangesResponseSchema,
 type WatchPageAppResponse,
 type WatchSiteChangesResponse,
} from '../gen/api/v1/page_app_pb.js';
import {
 PageDataWatchBus,
 canonicalizeWatchPageKey,
} from './page-data-watch-bus.js';

interface StreamController {
 push(evt: WatchPageAppResponse): void;
 close(): void;
 fail(err: unknown): void;
 aborted: boolean;
}

async function flushMicrotasks(rounds = 6): Promise<void> {
 for (let i = 0; i < rounds; i += 1) {
  await Promise.resolve();
 }
}

function makeControlledStream(): {
 factory: SinonStub;
 controllers: StreamController[];
} {
 const controllers: StreamController[] = [];
 const factory = stub().callsFake((_page: string, signal: AbortSignal) => {
  const queue: WatchPageAppResponse[] = [];
  let notify: (() => void) | null = null;
  let closed = false;
  let failure: unknown = null;

  const ctrl: StreamController = {
   aborted: signal.aborted,
   push(evt: WatchPageAppResponse) {
    queue.push(evt);
    notify?.();
    notify = null;
   },
   close() {
    closed = true;
    notify?.();
    notify = null;
   },
   fail(err: unknown) {
    failure = err;
    notify?.();
    notify = null;
   },
  };
  signal.addEventListener('abort', () => {
   ctrl.aborted = true;
   closed = true;
   notify?.();
   notify = null;
  });
  controllers.push(ctrl);

  return (async function* () {
   while (true) {
    while (queue.length > 0) {
     const next = queue.shift();
     if (next !== undefined) yield next;
    }
    if (failure !== null) throw failure;
    if (closed) return;
    await new Promise<void>((resolve) => { notify = resolve; });
   }
  })();
 });

 return { factory, controllers };
}

describe('canonicalizeWatchPageKey', () => {
 let hyphenResult: string;
 let spacesResult: string;
 let camelResult: string;
 let slashResult: string;
 let collapsedResult: string;
 let uuidResult: string;

 beforeEach(() => {
  hyphenResult = canonicalizeWatchPageKey('Pantry-Inventory');
  spacesResult = canonicalizeWatchPageKey('  Pantry Inventory  ');
  camelResult = canonicalizeWatchPageKey('PantryInventory');
  slashResult = canonicalizeWatchPageKey('/pantry_inventory/');
  collapsedResult = canonicalizeWatchPageKey('pantry_-_inventory');
  uuidResult = canonicalizeWatchPageKey('550E8400-E29B-41D4-A716-446655440000');
 });

 it('normalizes hyphenated names', () => {
  expect(hyphenResult).to.equal('pantry_inventory');
 });

 it('normalizes spaced names', () => {
  expect(spacesResult).to.equal('pantry_inventory');
 });

 it('normalizes CamelCase names like Go MungeIdentifier', () => {
  expect(camelResult).to.equal('pantry_inventory');
 });

 it('strips leading and trailing slashes', () => {
  expect(slashResult).to.equal('pantry_inventory');
 });

 it('collapses consecutive underscores and separators', () => {
  expect(collapsedResult).to.equal('pantry_inventory');
 });

 it('preserves UUID hyphens in lowercase', () => {
  expect(uuidResult).to.equal('550e8400-e29b-41d4-a716-446655440000');
 });
});

describe('PageDataWatchBus', () => {
 let bus: PageDataWatchBus;

 beforeEach(() => {
  bus = new PageDataWatchBus();
 });

 afterEach(() => {
  bus.reset();
 });

 describe('when multiple listeners subscribe to the same page using different spellings', () => {
  let receivedA: string[];
  let receivedB: string[];
  let unsubA: () => void;
  let unsubB: () => void;
  let streamMock: ReturnType<typeof makeControlledStream>;

  beforeEach(async () => {
   receivedA = [];
   receivedB = [];
   streamMock = makeControlledStream();
   unsubA = bus.subscribe('pantry_inventory', (h) => receivedA.push(h), streamMock.factory);
   unsubB = bus.subscribe('PantryInventory', (h) => receivedB.push(h), streamMock.factory);

   streamMock.controllers[0]?.push(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.INITIAL,
    dataVersionHash: 'hash-1',
   }));
   streamMock.controllers[0]?.push(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.DATA_CHANGED,
    dataVersionHash: 'hash-2',
   }));
   await flushMicrotasks();
  });

  afterEach(() => {
   unsubA();
   unsubB();
  });

  it('should open only one shared stream', () => {
   expect(streamMock.factory.callCount).to.equal(1);
  });

  it('should deliver DATA_CHANGED to every subscribed listener without spurious INITIAL broadcast', () => {
   expect(receivedA).to.deep.equal(['hash-2']);
   expect(receivedB).to.deep.equal(['hash-2']);
  });

  describe('when UPDATED arrives with a newer dataVersionHash', () => {
   beforeEach(async () => {
    streamMock.controllers[0]?.push(create(WatchPageAppResponseSchema, {
     kind: WatchPageAppResponse_Kind.UPDATED,
     source: 'root = Text("v2")',
     dataVersionHash: 'hash-3',
    }));
    await flushMicrotasks();
   });

   it('should notify subscribers of the updated dataVersionHash', () => {
    expect(receivedA).to.deep.equal(['hash-2', 'hash-3']);
   });
  });

  describe('when all listeners unsubscribe', () => {
   beforeEach(() => {
    unsubA();
    unsubB();
   });

   it('should abort the shared stream', () => {
    expect(streamMock.controllers[0]?.aborted).to.be.true;
   });
  });
 });

 describe('when a top-level host registers its own WatchPageApp stream', () => {
  let received: string[];
  let releaseHost: () => void;
  let unsubListener: () => void;
  let streamMock: ReturnType<typeof makeControlledStream>;

  beforeEach(() => {
   received = [];
   streamMock = makeControlledStream();
   releaseHost = bus.registerHostStream('pantry_inventory', Symbol('top'));
   unsubListener = bus.subscribe('pantry_inventory', (h) => received.push(h), streamMock.factory);
   bus.publish('pantry_inventory', 'hash-host');
  });

  afterEach(() => {
   unsubListener();
   releaseHost();
  });

  it('should not open a duplicate bus stream while the host stream is active', () => {
   expect(streamMock.factory.callCount).to.equal(0);
  });

  it('should deliver published events to subscribers', () => {
   expect(received).to.deep.equal(['hash-host']);
  });

  describe('when the top-level host later unregisters while a listener remains', () => {
   beforeEach(() => {
    releaseHost();
   });

   it('should spin up one fallback shared bus stream', () => {
    expect(streamMock.factory.callCount).to.equal(1);
   });
  });
 });

 describe('when a bus stream fails with a terminal ConnectError', () => {
  let streamMock: ReturnType<typeof makeControlledStream>;
  let unsubA: () => void;
  let unsubB: () => void;

  beforeEach(async () => {
   streamMock = makeControlledStream();
   unsubA = bus.subscribe('missing_page', () => {}, streamMock.factory);
   streamMock.controllers[0]?.fail(new ConnectError('not found', Code.NotFound));
   await flushMicrotasks();
   bus.wakeAll();
   unsubB = bus.subscribe('missing_page', () => {}, streamMock.factory);
   await flushMicrotasks();
  });

  afterEach(() => {
   unsubA();
   unsubB();
  });

  it('should not retry even after wakeAll or additional subscribers', () => {
   expect(streamMock.factory.callCount).to.equal(1);
  });
 });

 describe('when a bus stream drops transiently and reconnects with a newer dataVersionHash', () => {
  let clock: SinonFakeTimers;
  let streamMock: ReturnType<typeof makeControlledStream>;
  let received: string[];
  let unsub: () => void;

  beforeEach(async () => {
   clock = useFakeTimers();
   received = [];
   streamMock = makeControlledStream();
   unsub = bus.subscribe('pantry_inventory', (h) => received.push(h), streamMock.factory);

   streamMock.controllers[0]?.push(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.INITIAL,
    dataVersionHash: 'hash-before-drop',
   }));
   await flushMicrotasks();

   // Drop transiently — bus schedules a backoff retry.
   streamMock.controllers[0]?.fail(new ConnectError('unavailable', Code.Unavailable));
   await flushMicrotasks();

   // Advancing the fake clock past the first backoff window opens stream #2.
   await clock.tickAsync(1500);
   streamMock.controllers[1]?.push(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.INITIAL,
    dataVersionHash: 'hash-after-reconnect',
   }));
   await flushMicrotasks();
  });

  afterEach(() => {
   unsub();
   clock.restore();
  });

  it('should reconnect after backoff', () => {
   expect(streamMock.factory.callCount).to.equal(2);
  });

  it('should publish the advanced dataVersionHash observed on reconnect INITIAL', () => {
   expect(received).to.deep.equal(['hash-after-reconnect']);
  });
 });

 describe('when subscribing to live STATE_CHANGED events on the shared stream', () => {
  let streamMock: ReturnType<typeof makeControlledStream>;
  let stateUpdates: Array<{ snapshot: Record<string, unknown>; hash: string }>;
  let dataUpdates: string[];
  let unsubData: () => void;
  let unsubState: () => void;

  beforeEach(async () => {
   streamMock = makeControlledStream();
   stateUpdates = [];
   dataUpdates = [];
   unsubData = bus.subscribe('pantry_inventory', (h) => dataUpdates.push(h), streamMock.factory);
   unsubState = bus.subscribeState(
    'pantry_inventory',
    (snapshot, hash) => stateUpdates.push({ snapshot, hash }),
    streamMock.factory,
   );
   streamMock.controllers[0]?.push(create(WatchPageAppResponseSchema, {
    kind: WatchPageAppResponse_Kind.STATE_CHANGED,
    stateVersionHash: 'sha256:state-2',
    state: { $filter: 'Proteins' },
   }));
   await flushMicrotasks();
  });

  afterEach(() => {
   unsubData();
   unsubState();
  });

  it('should share the single WatchPageApp stream between data and state listeners', () => {
   expect(streamMock.factory.callCount).to.equal(1);
  });

  it('should deliver STATE_CHANGED to state listeners without firing data listeners', () => {
   expect(stateUpdates).to.deep.equal([{ snapshot: { $filter: 'Proteins' }, hash: 'sha256:state-2' }]);
   expect(dataUpdates).to.deep.equal([]);
  });
 });

 describe('when subscribing to site-wide changes via WatchSiteChanges', () => {
  let siteFactory: SinonStub;
  let siteEmitter: { push: ((evt: WatchSiteChangesResponse) => void) | null };
  let aborted: boolean;
  let receivedA: string[];
  let receivedB: string[];
  let unsubA: () => void;
  let unsubB: () => void;

  beforeEach(async () => {
   receivedA = [];
   receivedB = [];
   aborted = false;
   siteEmitter = { push: null };
   siteFactory = stub().callsFake((signal: AbortSignal) => {
    const queue: WatchSiteChangesResponse[] = [];
    let notify: (() => void) | null = null;
    let closed = false;
    siteEmitter.push = (evt) => {
     queue.push(evt);
     notify?.();
     notify = null;
    };
    signal.addEventListener('abort', () => {
     aborted = true;
     closed = true;
     notify?.();
     notify = null;
    });
    return (async function* () {
     while (true) {
      while (queue.length > 0) {
       const next = queue.shift();
       if (next !== undefined) yield next;
      }
      if (closed) return;
      await new Promise<void>((resolve) => { notify = resolve; });
     }
    })();
   });

   unsubA = bus.subscribeSiteChanges((p) => receivedA.push(p), siteFactory);
   unsubB = bus.subscribeSiteChanges((p) => receivedB.push(p), siteFactory);

   siteEmitter.push?.(create(WatchSiteChangesResponseSchema, { page: '', sequence: 0n }));
   siteEmitter.push?.(create(WatchSiteChangesResponseSchema, { page: 'recipes_book', sequence: 1n }));
   await flushMicrotasks();
  });

  afterEach(() => {
   unsubA();
   unsubB();
  });

  it('should open at most one shared WatchSiteChanges stream', () => {
   expect(siteFactory.callCount).to.equal(1);
  });

  it('should ignore the baseline frame and deliver subsequent page changes to all listeners', () => {
   expect(receivedA).to.deep.equal(['recipes_book']);
   expect(receivedB).to.deep.equal(['recipes_book']);
  });

  describe('when all site listeners unsubscribe', () => {
   beforeEach(() => {
    unsubA();
    unsubB();
   });

   it('should abort the shared site watch stream', () => {
    expect(aborted).to.be.true;
   });
  });

  describe('when WatchSiteChanges fails terminally and a fresh subscriber later attaches after cleanup', () => {
   let clock: SinonFakeTimers;
   let reconnectEvents: string[];
   let unsubReconnect: () => void;

   beforeEach(async () => {
    clock = useFakeTimers();
    unsubA();
    unsubB();
    reconnectEvents = [];

    let callNum = 0;
    const reconnectFactory = stub().callsFake((signal: AbortSignal) => {
     callNum += 1;
     const thisCall = callNum;
     return (async function* () {
      if (thisCall === 1) {
       throw new ConnectError('forbidden', Code.PermissionDenied);
      }
      yield create(WatchSiteChangesResponseSchema, { page: '', sequence: 0n });
      if (thisCall === 2) {
       throw new ConnectError('unavailable', Code.Unavailable);
      }
      await new Promise<void>((resolve) => {
       signal.addEventListener('abort', () => resolve(), { once: true });
      });
     })();
    });

    const u1 = bus.subscribeSiteChanges((p) => reconnectEvents.push(p), reconnectFactory);
    await flushMicrotasks();
    u1();

    // Fresh mount after all previous listeners unsubscribed should clear terminalError.
    unsubReconnect = bus.subscribeSiteChanges((p) => reconnectEvents.push(p), reconnectFactory);
    await flushMicrotasks();
    await clock.tickAsync(1500);
    await flushMicrotasks();
   });

   afterEach(() => {
    unsubReconnect();
    clock.restore();
   });

   it('should clear terminal state on unmount and emit wildcard catch-up on reconnect baseline', () => {
    expect(reconnectEvents).to.deep.equal(['*']);
   });
  });
 });

 describe('when publishing a local mutation versus a remote change', () => {
  let events: { hash: string; immediate: boolean }[];
  let unsub: () => void;

  beforeEach(() => {
   events = [];
   const streamMock = makeControlledStream();
   unsub = bus.subscribe(
    'pantry_inventory',
    (hash, immediate) => { events.push({ hash, immediate }); },
    streamMock.factory,
   );
   bus.publish('pantry_inventory', 'remote-hash');
   bus.publishLocalMutation('pantry_inventory');
  });

  afterEach(() => {
   unsub();
  });

  it('marks remote publish events as non-immediate', () => {
   expect(events[0]).to.deep.equal({ hash: 'remote-hash', immediate: false });
  });

  it('marks local mutation events as immediate', () => {
   expect(events[1]).to.deep.equal({ hash: '', immediate: true });
  });
 });
});
