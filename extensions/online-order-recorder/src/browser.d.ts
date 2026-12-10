// Minimal type declarations for cross-browser Manifest V3 WebExtension APIs
// (Chrome `chrome.*` and Firefox `browser.*`).

interface ExtensionMessageSender {
  tab?: { id?: number; url?: string };
  frameId?: number;
  id?: string;
  url?: string;
}

interface ExtensionMessageEvent {
  addListener(
    callback: (
      message: unknown,
      sender: ExtensionMessageSender,
      sendResponse: (response: unknown) => void
    ) => true | undefined
  ): void;
}

interface ExtensionRuntime {
  sendMessage(message: unknown): Promise<unknown>;
  readonly onMessage: ExtensionMessageEvent;
}

interface ExtensionAction {
  setBadgeText(details: { text: string; tabId?: number }): Promise<void>;
  setBadgeBackgroundColor(details: { color: string; tabId?: number }): Promise<void>;
}

interface ExtensionStorageChange {
  oldValue?: unknown;
  newValue?: unknown;
}

interface ExtensionStorageChangedEvent {
  addListener(
    callback: (
      changes: Record<string, ExtensionStorageChange>,
      areaName: string
    ) => void
  ): void;
  removeListener(
    callback: (
      changes: Record<string, ExtensionStorageChange>,
      areaName: string
    ) => void
  ): void;
}

interface ExtensionStorageArea {
  get(keys?: string | string[]): Promise<Record<string, unknown>>;
  set(items: Record<string, unknown>): Promise<void>;
  remove(keys: string | string[]): Promise<void>;
}

interface ExtensionStorage {
  readonly onChanged: ExtensionStorageChangedEvent;
  readonly local: ExtensionStorageArea;
  readonly session?: ExtensionStorageArea;
}

interface ExtensionApi {
  readonly runtime: ExtensionRuntime;
  readonly action?: ExtensionAction;
  readonly browserAction?: ExtensionAction;
  readonly storage: ExtensionStorage;
}

declare var browser: ExtensionApi | undefined;
declare var chrome: ExtensionApi | undefined;
