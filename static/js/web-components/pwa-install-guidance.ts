/**
 * Platform detection and platform-specific PWA install guidance.
 *
 * Pure functions taking explicit signal inputs so every platform branch
 * can be unit-tested without mutating browser globals.
 */

export type InstallPlatform =
  | 'ios-safari'
  | 'ios-chrome'
  | 'ios-other'
  | 'android-chromium'
  | 'android-firefox'
  | 'macos-safari'
  | 'desktop-chromium'
  | 'generic';

export interface PlatformSignals {
  userAgent: string;
  maxTouchPoints: number;
}

export interface StandaloneSignals {
  matchMediaStandalone: boolean;
  navigatorStandalone: boolean;
}

export type GuidanceIcon =
  | 'ios-share'
  | 'plus-square'
  | 'menu-vertical'
  | 'install-desktop'
  | 'browser-safari';

export interface InstallGuidanceStep {
  text: string;
  icon?: GuidanceIcon;
}

export interface InstallGuidance {
  platform: InstallPlatform;
  platformLabel: string;
  actionLabel: string;
  supportsNativePrompt: boolean;
  heading: string;
  summary: string;
  steps: readonly InstallGuidanceStep[];
  note?: string;
  offerCopyLink?: boolean;
}

/** Query parameter that signals bare app view to open install guidance on load. */
export const INSTALL_QUERY_PARAM = 'install';

const STANDALONE_DISPLAY_QUERY = '(display-mode: standalone)';

const IOS_NON_SAFARI_UA = /FxiOS|EdgiOS|OPiOS|DuckDuckGo|GSA\/|FBAN|FBAV|Instagram|Line\//i;

/** Read platform signals from the current browser navigator. */
export function readBrowserPlatformSignals(): PlatformSignals {
  return {
    userAgent: window.navigator.userAgent ?? '',
    maxTouchPoints: window.navigator.maxTouchPoints ?? 0,
  };
}

/** Read standalone display signals from window.matchMedia and iOS navigator.standalone. */
export function readBrowserStandaloneSignals(): StandaloneSignals {
  const nav = window.navigator as Navigator & { standalone?: boolean };
  return {
    matchMediaStandalone: window.matchMedia(STANDALONE_DISPLAY_QUERY).matches,
    navigatorStandalone: nav.standalone === true,
  };
}

/** Returns true when the page is already running as an installed standalone app. */
export function isStandaloneDisplayMode(signals: StandaloneSignals): boolean {
  return signals.matchMediaStandalone || signals.navigatorStandalone;
}

function isIOSDevice(signals: PlatformSignals): boolean {
  return (
    /iPhone|iPad|iPod/i.test(signals.userAgent) ||
    (/Macintosh/i.test(signals.userAgent) && signals.maxTouchPoints > 1)
  );
}

function detectIOSPlatform(ua: string): InstallPlatform {
  if (/CriOS/i.test(ua)) return 'ios-chrome';
  if (IOS_NON_SAFARI_UA.test(ua)) return 'ios-other';
  if (/Safari/i.test(ua) && /AppleWebKit/i.test(ua)) return 'ios-safari';
  return 'ios-other';
}

function isMacOSSafari(ua: string): boolean {
  return /Macintosh/i.test(ua) && /Safari/i.test(ua) && !/Chrome|Chromium|Edg|OPR|Firefox/i.test(ua);
}

/** Classify the browser/OS into the install guidance flow the platform expects. */
export function detectInstallPlatform(signals: PlatformSignals): InstallPlatform {
  const ua = signals.userAgent;

  if (isIOSDevice(signals)) {
    return detectIOSPlatform(ua);
  }
  if (/Android/i.test(ua)) {
    return /Firefox/i.test(ua) ? 'android-firefox' : 'android-chromium';
  }
  if (isMacOSSafari(ua)) {
    return 'macos-safari';
  }
  if (/Chrome|Chromium|Edg\//i.test(ua) && !/Firefox/i.test(ua)) {
    return 'desktop-chromium';
  }
  return 'generic';
}

type StepSpec = string | readonly [text: string, icon: GuidanceIcon];

interface GuidanceDefinition {
  platformLabel: string;
  actionLabel?: string;
  supportsNativePrompt?: boolean;
  heading: string;
  summary: string;
  steps: readonly StepSpec[];
  note?: string;
  offerCopyLink?: boolean;
}

function toInstallGuidance(
  platform: InstallPlatform,
  def: GuidanceDefinition,
): InstallGuidance {
  const steps: InstallGuidanceStep[] = def.steps.map(spec =>
    typeof spec === 'string' ? { text: spec } : { text: spec[0], icon: spec[1] },
  );
  const entry: InstallGuidance = {
    platform,
    platformLabel: def.platformLabel,
    actionLabel: def.actionLabel ?? def.heading,
    supportsNativePrompt: def.supportsNativePrompt ?? false,
    heading: def.heading,
    summary: def.summary,
    steps,
  };
  if (def.note !== undefined) {
    entry.note = def.note;
  }
  if (def.offerCopyLink === true) {
    entry.offerCopyLink = true;
  }
  return entry;
}

const GUIDANCE_DEFINITIONS: Record<InstallPlatform, GuidanceDefinition> = {
  'ios-safari': {
    platformLabel: 'iPhone & iPad (Safari)',
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Follow these steps in Safari to install it:',
    steps: [
      ['Tap the Share button in Safari’s toolbar (or tap •••, then Share).', 'ios-share'],
      ['Scroll down and tap “Add to Home Screen”.', 'plus-square'],
      'Tap “Add” in the top-right corner.',
    ],
    note: 'The Home Screen icon opens directly in full-screen app mode.',
  },
  'ios-other': {
    platformLabel: 'iPhone & iPad',
    actionLabel: 'Add to Home Screen',
    heading: 'Open in Safari to Install',
    summary: 'This browser does not support installing apps directly to the iOS Home Screen.',
    steps: [
      ['Open this app-only page in Safari (copy the link below or choose Share → Open in Safari).', 'browser-safari'],
      ['In Safari, tap the Share button in the toolbar.', 'ios-share'],
      ['Scroll down, tap “Add to Home Screen”, then tap “Add”.', 'plus-square'],
    ],
    offerCopyLink: true,
  },
  'android-chromium': {
    platformLabel: 'Android',
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app to your Home Screen:',
    steps: [
      ['Tap the browser menu (⋮) in the top-right corner.', 'menu-vertical'],
      'Tap “Install app” or “Add to Home screen”.',
      'Tap “Install” (or “Add”) to confirm.',
    ],
    supportsNativePrompt: true,
  },
  'ios-chrome': {
    platformLabel: 'iPhone & iPad (Chrome)',
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Follow these steps in Chrome on iOS:',
    steps: [
      ['Tap the Share button in Chrome’s address bar (top right).', 'ios-share'],
      ['Scroll down and tap “Add to Home Screen”.', 'plus-square'],
      'Tap “Add” to confirm.',
    ],
    note: 'If “Add to Home Screen” is not listed, open this page in Safari instead.',
  },
  'macos-safari': {
    platformLabel: 'Mac (Safari)',
    heading: 'Add to Dock',
    summary: 'You are in app-only view. Add this app to your Mac Dock:',
    steps: [
      ['Click the Share button in Safari’s toolbar (or open the File menu).', 'ios-share'],
      'Choose “Add to Dock”.',
      'Click “Add” to save the app.',
    ],
  },
  'desktop-chromium': {
    platformLabel: 'Desktop Browser',
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app on your computer:',
    steps: [
      ['Click the Install icon in the address bar, or open the browser menu (⋮).', 'install-desktop'],
      'Choose “Install app” (or “Save and share → Install page as app”).',
      'Click “Install” to confirm.',
    ],
    supportsNativePrompt: true,
  },
  'android-firefox': {
    platformLabel: 'Android (Firefox)',
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app from Firefox:',
    steps: [
      ['Tap the Firefox menu (⋮) in the toolbar.', 'menu-vertical'],
      'Tap “Install” (or “Add app to Home screen”).',
      'Confirm to place the app on your Home Screen.',
    ],
  },
  generic: {
    platformLabel: 'Your Browser',
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Use your browser’s install or Home Screen option:',
    steps: [
      ['On iPhone & iPad (Safari): tap Share → Add to Home Screen.', 'ios-share'],
      'On Mac (Safari): click File → Add to Dock.',
      ['On Android & desktop (Chrome/Edge): open the browser menu (⋮) → Install app / Add to Home screen.', 'menu-vertical'],
    ],
  },
};

/** Return step-by-step installation guidance tailored for the detected platform. */
export function getInstallGuidance(platform: InstallPlatform): InstallGuidance {
  return toInstallGuidance(platform, GUIDANCE_DEFINITIONS[platform]);
}

/** Build the app-only bare URL for a page, optionally flagging install guidance. */
export function buildBareAppUrl(page: string, options?: { openInstallGuidance?: boolean }): string {
  const basePath = `/${encodeURIComponent(page)}/bare`;
  if (options?.openInstallGuidance === true) {
    return `${basePath}?${INSTALL_QUERY_PARAM}=1`;
  }
  return basePath;
}

/** Returns true when a URL search string requests automatic install guidance. */
export function hasInstallGuidanceParam(search: string): boolean {
  const value = new URLSearchParams(search).get(INSTALL_QUERY_PARAM);
  return value === '1' || value === 'true';
}

/** Remove the install guidance query parameter while preserving path, other params, and hash. */
export function stripInstallGuidanceParam(urlString: string): string {
  const parsed = new URL(urlString);
  parsed.searchParams.delete(INSTALL_QUERY_PARAM);
  return `${parsed.pathname}${parsed.search}${parsed.hash}`;
}
