import { describe, it, expect, beforeEach, vi, type Mock } from 'vitest';

// Mock wiki-client module (hoisted by vitest before any imports)
const mockReadPage = vi.fn();
const mockUpdatePageContent = vi.fn();
const mockCreatePage = vi.fn();

vi.mock('./wiki-client.js', () => ({
  readPage: mockReadPage,
  updatePageContent: mockUpdatePageContent,
  createPage: mockCreatePage,
}));

// Mock Chrome MV3 storage (local + session)
let localStorageData: Record<string, unknown> = {};
let sessionStorageData: Record<string, unknown> = {};

function makeStorageMock(getBacking: () => Record<string, unknown>) {
  return {
    get: vi.fn(async (keys?: string | string[]) => {
      const backing = getBacking();
      if (!keys) return { ...backing };
      const keyList = Array.isArray(keys) ? keys : [keys];
      const result: Record<string, unknown> = {};
      for (const key of keyList) {
        if (key in backing) {
          result[key] = backing[key];
        }
      }
      return result;
    }),
    set: vi.fn(async (items: Record<string, unknown>) => {
      Object.assign(getBacking(), items);
    }),
    remove: vi.fn(async (keys: string | string[]) => {
      const backing = getBacking();
      const keyList = Array.isArray(keys) ? keys : [keys];
      for (const key of keyList) {
        delete backing[key];
      }
    }),
  };
}

const mockChrome = {
  storage: {
    local: makeStorageMock(() => localStorageData),
    session: makeStorageMock(() => sessionStorageData),
    onChanged: {
      addListener: vi.fn(),
      removeListener: vi.fn(),
    },
  },
  runtime: {
    onMessage: {
      addListener: vi.fn(),
    },
    sendMessage: vi.fn(),
  },
  action: {
    setBadgeText: vi.fn().mockResolvedValue(undefined),
    setBadgeBackgroundColor: vi.fn().mockResolvedValue(undefined),
  },
};

// Assign Chrome MV3 mock to global before importing (verifies Chrome MV3 global works without `browser`)
delete (globalThis as Record<string, unknown>)['browser'];
(globalThis as Record<string, unknown>)['chrome'] = mockChrome;

// Import triggers the module which calls chrome.runtime.onMessage.addListener
await import('./background.js');

// Grab the listener that was registered
const messageListener = mockChrome.runtime.onMessage.addListener.mock.calls[0]![0] as (
  message: unknown,
  sender: unknown,
  sendResponse: (response: unknown) => void
) => true | undefined;

function resetStorageMocks(): void {
  const freshLocal = makeStorageMock(() => localStorageData);
  const freshSession = makeStorageMock(() => sessionStorageData);
  mockChrome.storage.local.get.mockImplementation(freshLocal.get);
  mockChrome.storage.local.set.mockImplementation(freshLocal.set);
  mockChrome.storage.local.remove.mockImplementation(freshLocal.remove);
  mockChrome.storage.session.get.mockImplementation(freshSession.get);
  mockChrome.storage.session.set.mockImplementation(freshSession.set);
  mockChrome.storage.session.remove.mockImplementation(freshSession.remove);
  mockChrome.action.setBadgeText.mockResolvedValue(undefined);
  mockChrome.action.setBadgeBackgroundColor.mockResolvedValue(undefined);
}

const sampleOrders = [
  {
    merchant: 'Amazon',
    orderNumber: '111-1234567-8901234',
    orderDate: '2026-03-01',
    totalCents: 2999,
    deliveryStatus: 'Delivered',
    items: [{ name: 'Widget', quantity: 1, priceCents: 2999 }],
  },
  {
    merchant: 'Amazon',
    orderNumber: '222-2345678-9012345',
    orderDate: '2026-03-05',
    totalCents: 1599,
    deliveryStatus: 'Arriving',
    items: [{ name: 'Gadget', quantity: 2, priceCents: 799 }],
  },
];

describe('handleWikiUrlDetected (via message listener)', () => {
  beforeEach(() => {
    localStorageData = {};
    sessionStorageData = {};
    vi.clearAllMocks();
    resetStorageMocks();
  });

  describe('when storage throws during URL persistence', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockChrome.storage.local.get.mockRejectedValue(new Error('Storage unavailable'));
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'WIKI_URL_DETECTED', wikiUrl: 'https://wiki.local:8050' },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should set badge text to ! to signal the error', () => {
      expect(mockChrome.action.setBadgeText).toHaveBeenCalledWith({ text: '!' });
    });

    it('should set badge background color to red', () => {
      expect(mockChrome.action.setBadgeBackgroundColor).toHaveBeenCalledWith({ color: '#c62828' });
    });

    it('should respond with ok false', () => {
      expect(sendResponse).toHaveBeenCalledWith({ ok: false });
    });
  });

  describe('when no URL is stored', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'WIKI_URL_DETECTED', wikiUrl: 'https://wiki.local:8050' },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should save the detected URL', () => {
      expect(localStorageData['wikiUrl']).to.equal('https://wiki.local:8050');
    });

    it('should respond with ok true', () => {
      expect(sendResponse).toHaveBeenCalledWith({ ok: true });
    });
  });

  describe('when the same URL is already stored', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      localStorageData = { wikiUrl: 'https://wiki.local:8050' };
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'WIKI_URL_DETECTED', wikiUrl: 'https://wiki.local:8050' },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should not call set again', () => {
      expect(mockChrome.storage.local.set).not.toHaveBeenCalled();
    });
  });

  describe('when a different URL is stored but not manually set', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      localStorageData = { wikiUrl: 'https://old-wiki:8050' };
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'WIKI_URL_DETECTED', wikiUrl: 'https://new-wiki:8050' },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should update to the new URL', () => {
      expect(localStorageData['wikiUrl']).to.equal('https://new-wiki:8050');
    });
  });

  describe('when wikiUrlManuallySet is true', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      localStorageData = { wikiUrl: 'https://manual-wiki:8050', wikiUrlManuallySet: true };
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'WIKI_URL_DETECTED', wikiUrl: 'https://auto-wiki:8050' },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should not update the URL', () => {
      expect(localStorageData['wikiUrl']).to.equal('https://manual-wiki:8050');
    });

    it('should not call set', () => {
      expect(mockChrome.storage.local.set).not.toHaveBeenCalled();
    });
  });
});

describe('ORDERS_DETECTED handler', () => {
  beforeEach(() => {
    localStorageData = {};
    sessionStorageData = {};
    vi.clearAllMocks();
    resetStorageMocks();
  });

  describe('when orders are detected', () => {
    let returnVal: true | undefined;
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      sendResponse = vi.fn<(response: unknown) => void>();
      returnVal = messageListener(
        { type: 'ORDERS_DETECTED', orders: sampleOrders },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should return true to keep MV3 service worker channel open', () => {
      expect(returnVal).toBe(true);
    });

    it('should persist pending orders in session storage', () => {
      expect(sessionStorageData['pendingOrders']).toStrictEqual(sampleOrders);
    });

    it('should set badge text to order count', () => {
      expect(mockChrome.action.setBadgeText).toHaveBeenCalledWith({ text: '2' });
    });

    it('should set badge background to green', () => {
      expect(mockChrome.action.setBadgeBackgroundColor).toHaveBeenCalledWith({ color: '#43a047' });
    });
  });

  describe('when session storage fails to persist orders', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockChrome.storage.session.set.mockRejectedValue(new Error('Quota exceeded'));
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'ORDERS_DETECTED', orders: sampleOrders },
        {},
        sendResponse
      );
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with failure and error message', () => {
      expect(sendResponse).toHaveBeenCalledWith({ ok: false, error: 'Quota exceeded' });
    });
  });
});

describe('GET_PENDING handler', () => {
  beforeEach(() => {
    localStorageData = {};
    sessionStorageData = {};
    vi.clearAllMocks();
    resetStorageMocks();
  });

  describe('when orders are stored in session storage (survives SW restart)', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      sessionStorageData = { pendingOrders: sampleOrders };
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener({ type: 'GET_PENDING' }, {}, sendResponse);
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with pending orders from session storage', () => {
      expect(sendResponse).toHaveBeenCalledWith({ orders: sampleOrders });
    });
  });

  describe('when no orders were detected', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener({ type: 'GET_PENDING' }, {}, sendResponse);
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with empty array', () => {
      expect(sendResponse).toHaveBeenCalledWith({ orders: [] });
    });
  });

  describe('when session storage read fails', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockChrome.storage.session.get.mockRejectedValue(new Error('Storage error'));
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener({ type: 'GET_PENDING' }, {}, sendResponse);
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with empty array', () => {
      expect(sendResponse).toHaveBeenCalledWith({ orders: [] });
    });
  });
});

describe('DISMISS handler', () => {
  beforeEach(() => {
    localStorageData = {};
    sessionStorageData = {};
    vi.clearAllMocks();
    resetStorageMocks();
  });

  describe('when dismissing pending orders', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      sessionStorageData = { pendingOrders: sampleOrders };
      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener({ type: 'DISMISS' }, {}, sendResponse);
      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should clear badge text', () => {
      expect(mockChrome.action.setBadgeText).toHaveBeenCalledWith({ text: '' });
    });

    it('should remove pendingOrders from session storage', () => {
      expect(sessionStorageData['pendingOrders']).toBeUndefined();
    });
  });
});

describe('SAVE_ORDERS handler', () => {
  beforeEach(() => {
    localStorageData = { wikiUrl: 'https://wiki.test' };
    sessionStorageData = {};
    vi.clearAllMocks();
    resetStorageMocks();
  });

  describe('when saving to a new page (page does not exist)', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockReadPage.mockRejectedValue(new Error('not found'));
      mockCreatePage.mockResolvedValue({});

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with success', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ success: true })
      );
    });

    it('should report saved count', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ savedCount: 2 })
      );
    });

    it('should report zero skipped', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ skippedCount: 0 })
      );
    });

    it('should call createPage', () => {
      expect(mockCreatePage).toHaveBeenCalledOnce();
    });

    it('should not call updatePageContent', () => {
      expect(mockUpdatePageContent).not.toHaveBeenCalled();
    });
  });

  describe('when saving to an existing page', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockReadPage.mockResolvedValue({
        contentMarkdown: '| Date | Merchant | Order # | Items | Prices | Total | Status |\n|------|----------|---------|-------|--------|-------|--------|\n',
        versionHash: 'hash123',
      });
      mockUpdatePageContent.mockResolvedValue({});

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with success', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ success: true })
      );
    });

    it('should call updatePageContent', () => {
      expect(mockUpdatePageContent).toHaveBeenCalledOnce();
    });

    it('should not call createPage', () => {
      expect(mockCreatePage).not.toHaveBeenCalled();
    });

    it('should pass version hash for optimistic locking', () => {
      expect(mockUpdatePageContent).toHaveBeenCalledWith(
        'https://wiki.test',
        'online_orders',
        expect.any(String),
        'hash123'
      );
    });
  });

  describe('when all orders are duplicates', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockReadPage.mockResolvedValue({
        contentMarkdown: '| stuff | 111-1234567-8901234 | 222-2345678-9012345 |',
        versionHash: 'hash456',
      });

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with success', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ success: true })
      );
    });

    it('should report zero saved', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ savedCount: 0 })
      );
    });

    it('should report all skipped', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ skippedCount: 2 })
      );
    });

    it('should not call updatePageContent', () => {
      expect(mockUpdatePageContent).not.toHaveBeenCalled();
    });

    it('should not call createPage', () => {
      expect(mockCreatePage).not.toHaveBeenCalled();
    });
  });

  describe('when some orders are duplicates', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockReadPage.mockResolvedValue({
        contentMarkdown: '| stuff | 111-1234567-8901234 |',
        versionHash: 'hash789',
      });
      mockUpdatePageContent.mockResolvedValue({});

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should report one saved', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ savedCount: 1 })
      );
    });

    it('should report one skipped', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ skippedCount: 1 })
      );
    });
  });

  describe('when wiki client throws during save', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      mockReadPage.mockResolvedValue({
        contentMarkdown: '',
        versionHash: 'hash000',
      });
      mockUpdatePageContent.mockRejectedValue(new Error('version mismatch'));

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should respond with failure', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ success: false })
      );
    });

    it('should include error message', () => {
      expect(sendResponse).toHaveBeenCalledWith(
        expect.objectContaining({ error: 'version mismatch' })
      );
    });
  });

  describe('when wiki URL is not configured', () => {
    let sendResponse: Mock<(response: unknown) => void>;

    beforeEach(async () => {
      localStorageData = {};
      mockReadPage.mockRejectedValue(new Error('not found'));
      mockCreatePage.mockResolvedValue({});

      sendResponse = vi.fn<(response: unknown) => void>();
      messageListener(
        { type: 'SAVE_ORDERS', orders: sampleOrders },
        {},
        sendResponse
      );

      await vi.waitFor(() => {
        expect(sendResponse).toHaveBeenCalled();
      });
    });

    it('should use default wiki URL', () => {
      expect(mockReadPage).toHaveBeenCalledWith(
        'http://localhost:8050',
        'online_orders'
      );
    });
  });
});
