import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { getExtensionApi, getActionApi, getSessionStorage } from './browser-api.js';

function makeMockStorageArea(): ExtensionStorageArea {
  return {
    get: vi.fn().mockResolvedValue({}),
    set: vi.fn().mockResolvedValue(undefined),
    remove: vi.fn().mockResolvedValue(undefined),
  };
}

function makeMockAction(): ExtensionAction {
  return {
    setBadgeText: vi.fn().mockResolvedValue(undefined),
    setBadgeBackgroundColor: vi.fn().mockResolvedValue(undefined),
  };
}

function makeMockApi(overrides: Partial<ExtensionApi> = {}): ExtensionApi {
  return {
    runtime: {
      sendMessage: vi.fn().mockResolvedValue(undefined),
      onMessage: { addListener: vi.fn() },
    },
    action: makeMockAction(),
    storage: {
      local: makeMockStorageArea(),
      session: makeMockStorageArea(),
      onChanged: {
        addListener: vi.fn(),
        removeListener: vi.fn(),
      },
    },
    ...overrides,
  };
}

describe('browser-api', () => {
  const globals = globalThis as Record<string, unknown>;
  let origBrowser: unknown;
  let origChrome: unknown;

  beforeEach(() => {
    origBrowser = globals['browser'];
    origChrome = globals['chrome'];
    delete globals['browser'];
    delete globals['chrome'];
  });

  afterEach(() => {
    if (origBrowser !== undefined) {
      globals['browser'] = origBrowser;
    } else {
      delete globals['browser'];
    }
    if (origChrome !== undefined) {
      globals['chrome'] = origChrome;
    } else {
      delete globals['chrome'];
    }
  });

  describe('getExtensionApi', () => {
    describe('when browser global is defined', () => {
      let mockBrowser: ExtensionApi;
      let result: ExtensionApi;

      beforeEach(() => {
        mockBrowser = makeMockApi();
        globals['browser'] = mockBrowser;
        globals['chrome'] = makeMockApi();
        result = getExtensionApi();
      });

      it('should return browser global', () => {
        expect(result).toBe(mockBrowser);
      });
    });

    describe('when only chrome global is defined', () => {
      let mockChrome: ExtensionApi;
      let result: ExtensionApi;

      beforeEach(() => {
        mockChrome = makeMockApi();
        globals['chrome'] = mockChrome;
        result = getExtensionApi();
      });

      it('should return chrome global', () => {
        expect(result).toBe(mockChrome);
      });
    });

    describe('when neither browser nor chrome global is defined', () => {
      it('should throw a descriptive error', () => {
        expect(() => getExtensionApi()).toThrow('WebExtension API unavailable');
      });
    });
  });

  describe('getActionApi', () => {
    describe('when MV3 action API is present', () => {
      let mockAction: ExtensionAction;
      let result: ExtensionAction;

      beforeEach(() => {
        mockAction = makeMockAction();
        globals['chrome'] = makeMockApi({ action: mockAction });
        result = getActionApi();
      });

      it('should return action API', () => {
        expect(result).toBe(mockAction);
      });
    });

    describe('when only legacy browserAction API is present', () => {
      let mockBrowserAction: ExtensionAction;
      let result: ExtensionAction;

      beforeEach(() => {
        mockBrowserAction = makeMockAction();
        globals['browser'] = {
          runtime: {
            sendMessage: vi.fn().mockResolvedValue(undefined),
            onMessage: { addListener: vi.fn() },
          },
          browserAction: mockBrowserAction,
          storage: {
            local: makeMockStorageArea(),
            onChanged: {
              addListener: vi.fn(),
              removeListener: vi.fn(),
            },
          },
        };
        result = getActionApi();
      });

      it('should fall back to browserAction API', () => {
        expect(result).toBe(mockBrowserAction);
      });
    });

    describe('when neither action nor browserAction is present', () => {
      beforeEach(() => {
        globals['chrome'] = {
          runtime: {
            sendMessage: vi.fn().mockResolvedValue(undefined),
            onMessage: { addListener: vi.fn() },
          },
          storage: {
            local: makeMockStorageArea(),
            onChanged: {
              addListener: vi.fn(),
              removeListener: vi.fn(),
            },
          },
        };
      });

      it('should throw a descriptive error', () => {
        expect(() => getActionApi()).toThrow('WebExtension action API unavailable');
      });
    });
  });

  describe('getSessionStorage', () => {
    describe('when storage.session is available', () => {
      let mockSession: ExtensionStorageArea;
      let result: ExtensionStorageArea;

      beforeEach(() => {
        mockSession = makeMockStorageArea();
        globals['chrome'] = makeMockApi({
          storage: {
            local: makeMockStorageArea(),
            session: mockSession,
            onChanged: {
              addListener: vi.fn(),
              removeListener: vi.fn(),
            },
          },
        });
        result = getSessionStorage();
      });

      it('should return storage.session', () => {
        expect(result).toBe(mockSession);
      });
    });

    describe('when storage.session is not available', () => {
      let mockLocal: ExtensionStorageArea;
      let result: ExtensionStorageArea;

      beforeEach(() => {
        mockLocal = makeMockStorageArea();
        globals['browser'] = {
          runtime: {
            sendMessage: vi.fn().mockResolvedValue(undefined),
            onMessage: { addListener: vi.fn() },
          },
          action: makeMockAction(),
          storage: {
            local: mockLocal,
            onChanged: {
              addListener: vi.fn(),
              removeListener: vi.fn(),
            },
          },
        };
        result = getSessionStorage();
      });

      it('should fall back to storage.local', () => {
        expect(result).toBe(mockLocal);
      });
    });
  });
});
