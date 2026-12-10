+++
identifier = "help-browser-extension"

[wiki]
system = true
+++

#help

# Simple Wiki Companion Browser Extension

The **Simple Wiki Companion** browser extension (Manifest V3) runs in Chrome (and Chromium-based browsers like Edge, Brave, and Arc) as well as Firefox (unsigned).

## What It Does

- **Auto-configures your Wiki URL**: When you visit any page on your Simple Wiki, the extension reads the `<meta name="simple-wiki-url">` tag and automatically stores your wiki's base URL. You can override or reset it anytime in the popup's **Settings** section.
- **Records Amazon Orders**: When you view Amazon order history or order detail pages, the extension parses the orders, shows a green count badge on the toolbar icon, and lets you select which orders to append to your `online_orders` wiki page (automatically skipping duplicates by order number).
- **Survives Service Worker Restarts**: Detected pending orders are persisted in session storage so Chrome's MV3 service worker lifecycle never drops pending orders before you click the extension icon.

## Installing in Chrome (and Chromium Browsers)

1. Download the Chrome MV3 package directly from your wiki at `/extensions/simple-wiki-companion-chrome.zip` (or from the latest GitHub Release).
2. Unzip `simple-wiki-companion-chrome.zip` into a permanent folder (for example `~/extensions/simple-wiki-companion`).
3. Open `chrome://extensions` in Chrome.
4. Enable **Developer mode** (toggle in the top-right corner).
5. Click **Load unpacked** and select the unzipped folder.
6. Pin **Simple Wiki Companion** to your toolbar and visit any page on your wiki once so it auto-detects your Wiki URL.

> [!TIP]
> To update later, unzip the new `simple-wiki-companion-chrome.zip` over the same folder and click the reload icon on the extension card in `chrome://extensions`.

## Installing in Firefox (Unsigned)

Firefox packages are distributed unsigned at `/extensions/simple-wiki-companion.xpi` (and attached to each GitHub Release):

- **Temporary install (any Firefox)**: Open `about:debugging#/runtime/this-firefox`, click **Load Temporary Add-on...**, and select `simple-wiki-companion.xpi`.
- **Persistent unsigned install (Firefox Developer Edition / Nightly / ESR)**: Set `xpinstall.signatures.required` to `false` in `about:config`, then open `/extensions/simple-wiki-companion.xpi` directly in Firefox.
