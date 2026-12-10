import { Order } from './merchants/types.js';
import { readPage, updatePageContent, createPage } from './wiki-client.js';
import { formatOrderRow, isDuplicate, appendRowsToTable } from './table-formatter.js';
import { getExtensionApi, getActionApi, getSessionStorage } from './browser-api.js';

const WIKI_PAGE = 'online_orders';
const DEFAULT_WIKI_URL = 'http://localhost:8050';
const PENDING_ORDERS_KEY = 'pendingOrders';

interface OrdersDetectedMessage {
  type: 'ORDERS_DETECTED';
  orders: Order[];
}

interface SaveOrdersMessage {
  type: 'SAVE_ORDERS';
  orders: Order[];
}

interface GetPendingMessage {
  type: 'GET_PENDING';
}

interface DismissMessage {
  type: 'DISMISS';
}

interface WikiUrlDetectedMessage {
  type: 'WIKI_URL_DETECTED';
  wikiUrl: string;
}

type ExtensionMessage =
  | OrdersDetectedMessage
  | SaveOrdersMessage
  | GetPendingMessage
  | DismissMessage
  | WikiUrlDetectedMessage;

async function getWikiUrl(): Promise<string> {
  const stored = await getExtensionApi().storage.local.get('wikiUrl');
  return (stored['wikiUrl'] as string | undefined) ?? DEFAULT_WIKI_URL;
}

async function getPendingOrders(): Promise<Order[]> {
  const stored = await getSessionStorage().get(PENDING_ORDERS_KEY);
  const orders = stored[PENDING_ORDERS_KEY];
  return Array.isArray(orders) ? (orders as Order[]) : [];
}

async function handleOrdersDetected(orders: Order[]): Promise<void> {
  await getSessionStorage().set({ [PENDING_ORDERS_KEY]: orders });
  const action = getActionApi();
  await Promise.all([
    action.setBadgeText({ text: String(orders.length) }),
    action.setBadgeBackgroundColor({ color: '#43a047' }),
  ]);
}

async function handleDismiss(): Promise<void> {
  await getSessionStorage().remove(PENDING_ORDERS_KEY);
  await getActionApi().setBadgeText({ text: '' });
}

async function handleWikiUrlDetected(wikiUrl: string): Promise<void> {
  const storageLocal = getExtensionApi().storage.local;
  const stored = await storageLocal.get(['wikiUrl', 'wikiUrlManuallySet']);
  if (stored['wikiUrlManuallySet'] === true) {
    console.debug('[Simple Wiki Companion] Wiki URL manually set, ignoring auto-detected URL:', wikiUrl);
    return;
  }
  const currentUrl = stored['wikiUrl'] as string | undefined;
  if (currentUrl === wikiUrl) {
    console.debug('[Simple Wiki Companion] Wiki URL unchanged:', wikiUrl);
    return;
  }
  console.debug('[Simple Wiki Companion] Auto-configuring wiki URL:', wikiUrl);
  await storageLocal.set({ wikiUrl });
}

async function saveOrdersToWiki(orders: Order[]): Promise<{ savedCount: number; skippedCount: number }> {
  const wikiUrl = await getWikiUrl();
  let contentMarkdown: string;
  let versionHash: string;
  let pageExists = true;

  try {
    const page = await readPage(wikiUrl, WIKI_PAGE);
    contentMarkdown = page.contentMarkdown;
    versionHash = page.versionHash;
  } catch {
    contentMarkdown = '';
    versionHash = '';
    pageExists = false;
  }

  const newRows: string[] = [];
  let skippedCount = 0;

  for (const order of orders) {
    if (isDuplicate(contentMarkdown, order.orderNumber)) {
      skippedCount++;
      continue;
    }
    newRows.push(formatOrderRow(order));
  }

  if (newRows.length === 0) {
    return { savedCount: 0, skippedCount };
  }

  const updatedMarkdown = appendRowsToTable(contentMarkdown, newRows);

  if (pageExists) {
    await updatePageContent(wikiUrl, WIKI_PAGE, updatedMarkdown, versionHash);
  } else {
    await createPage(wikiUrl, WIKI_PAGE, updatedMarkdown);
  }

  return { savedCount: newRows.length, skippedCount };
}

async function setErrorBadge(): Promise<void> {
  const action = getActionApi();
  await Promise.all([
    action.setBadgeText({ text: '!' }),
    action.setBadgeBackgroundColor({ color: '#c62828' }),
  ]);
}

getExtensionApi().runtime.onMessage.addListener((
  message: unknown,
  _sender: ExtensionMessageSender,
  sendResponse: (response: unknown) => void
): true | undefined => {
  const msg = message as ExtensionMessage;

  console.debug('[Simple Wiki Companion] Received message:', msg.type);

  switch (msg.type) {
    case 'ORDERS_DETECTED':
      console.debug('[Simple Wiki Companion] Orders detected:', msg.orders.length);
      handleOrdersDetected(msg.orders)
        .then(() => {
          sendResponse({ ok: true });
        })
        .catch(err => {
          console.debug('[Simple Wiki Companion] Failed to store pending orders:', err);
          void setErrorBadge().catch(() => { /* best effort badge update */ });
          sendResponse({
            ok: false,
            error: err instanceof Error ? err.message : String(err),
          });
        });
      return true;

    case 'GET_PENDING':
      getPendingOrders()
        .then(orders => {
          console.debug('[Simple Wiki Companion] Returning', orders.length, 'pending orders');
          sendResponse({ orders });
        })
        .catch(err => {
          console.debug('[Simple Wiki Companion] Failed to load pending orders:', err);
          sendResponse({ orders: [] });
        });
      return true;

    case 'SAVE_ORDERS':
      console.debug('[Simple Wiki Companion] Saving', msg.orders.length, 'orders to wiki');
      saveOrdersToWiki(msg.orders)
        .then(result => {
          console.debug('[Simple Wiki Companion] Save result:', result);
          sendResponse({ success: true, ...result });
        })
        .catch(err => {
          console.debug('[Simple Wiki Companion] Save failed:', err);
          sendResponse({
            success: false,
            error: err instanceof Error ? err.message : String(err),
          });
        });
      return true;

    case 'DISMISS':
      console.debug('[Simple Wiki Companion] Dismissed pending orders');
      handleDismiss()
        .then(() => {
          sendResponse({ ok: true });
        })
        .catch(err => {
          console.debug('[Simple Wiki Companion] Failed to dismiss pending orders:', err);
          sendResponse({
            ok: false,
            error: err instanceof Error ? err.message : String(err),
          });
        });
      return true;

    case 'WIKI_URL_DETECTED':
      handleWikiUrlDetected(msg.wikiUrl)
        .then(() => {
          sendResponse({ ok: true });
        })
        .catch(() => {
          setErrorBadge()
            .catch(() => { /* best effort badge update */ })
            .finally(() => {
              sendResponse({ ok: false });
            });
        });
      return true;

    default:
      return undefined;
  }
});
