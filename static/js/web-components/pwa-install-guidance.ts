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

/** Classify the browser/OS into the install guidance flow the platform expects. */
export function detectInstallPlatform(signals: PlatformSignals): InstallPlatform {
  const ua = signals.userAgent;

  const isIOSDevice =
    /iPhone|iPad|iPod/i.test(ua) || (/Macintosh/i.test(ua) && signals.maxTouchPoints > 1);
  if (isIOSDevice) {
    if (/CriOS/i.test(ua)) {
      return 'ios-chrome';
    }
    if (IOS_NON_SAFARI_UA.test(ua)) {
      return 'ios-other';
    }
    if (/Safari/i.test(ua) && /AppleWebKit/i.test(ua)) {
      return 'ios-safari';
    }
    return 'ios-other';
  }

  if (/Android/i.test(ua)) {
    return /Firefox/i.test(ua) ? 'android-firefox' : 'android-chromium';
  }

  if (/Macintosh/i.test(ua) && /Safari/i.test(ua) && !/Chrome|Chromium|Edg|OPR|Firefox/i.test(ua)) {
    return 'macos-safari';
  }

  if (/Chrome|Chromium|Edg\//i.test(ua) && !/Firefox/i.test(ua)) {
    return 'desktop-chromium';
  }

  return 'generic';
}

const GUIDANCE_BY_PLATFORM: Record<InstallPlatform, InstallGuidance> = {
  'ios-safari': {
    platform: 'ios-safari',
    platformLabel: 'iPhone & iPad (Safari)',
    actionLabel: 'Add to Home Screen',
    supportsNativePrompt: false,
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Follow these steps in Safari to install it:',
    steps: [
      {
        text: 'Tap the Share button in Safari’s toolbar (or tap •••, then Share).',
        icon: 'ios-share',
      },
      {
        text: 'Scroll down and tap “Add to Home Screen”.',
        icon: 'plus-square',
      },
      {
        text: 'Tap “Add” in the top-right corner.',
      },
    ],
    note: 'The Home Screen icon opens directly in full-screen app mode.',
  },
  'ios-chrome': {
    platform: 'ios-chrome',
    platformLabel: 'iPhone & iPad (Chrome)',
    actionLabel: 'Add to Home Screen',
    supportsNativePrompt: false,
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Follow these steps in Chrome on iOS:',
    steps: [
      {
        text: 'Tap the Share button in Chrome’s address bar (top right).',
        icon: 'ios-share',
      },
      {
        text: 'Scroll down and tap “Add to Home Screen”.',
        icon: 'plus-square',
      },
      {
        text: 'Tap “Add” to confirm.',
      },
    ],
    note: 'If “Add to Home Screen” is not listed, open this page in Safari instead.',
  },
  'ios-other': {
    platform: 'ios-other',
    platformLabel: 'iPhone & iPad',
    actionLabel: 'Add to Home Screen',
    supportsNativePrompt: false,
    heading: 'Open in Safari to Install',
    summary: 'This browser does not support installing apps directly to the iOS Home Screen.',
    steps: [
      {
        text: 'Open this app-only page in Safari (copy the link below or choose Share → Open in Safari).',
        icon: 'browser-safari',
      },
      {
        text: 'In Safari, tap the Share button in the toolbar.',
        icon: 'ios-share',
      },
      {
        text: 'Scroll down, tap “Add to Home Screen”, then tap “Add”.',
        icon: 'plus-square',
      },
    ],
    offerCopyLink: true,
  },
  'android-chromium': {
    platform: 'android-chromium',
    platformLabel: 'Android',
    actionLabel: 'Install App',
    supportsNativePrompt: true,
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app to your Home Screen:',
    steps: [
      {
        text: 'Tap the browser menu (⋮) in the top-right corner.',
        icon: 'menu-vertical',
      },
      {
        text: 'Tap “Install app” or “Add to Home screen”.',
      },
      {
        text: 'Tap “Install” (or “Add”) to confirm.',
      },
    ],
  },
  'android-firefox': {
    platform: 'android-firefox',
    platformLabel: 'Android (Firefox)',
    actionLabel: 'Install App',
    supportsNativePrompt: false,
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app from Firefox:',
    steps: [
      {
        text: 'Tap the Firefox menu (⋮) in the toolbar.',
        icon: 'menu-vertical',
      },
      {
        text: 'Tap “Install” (or “Add app to Home screen”).',
      },
      {
        text: 'Confirm to place the app on your Home Screen.',
      },
    ],
  },
  'macos-safari': {
    platform: 'macos-safari',
    platformLabel: 'Mac (Safari)',
    actionLabel: 'Add to Dock',
    supportsNativePrompt: false,
    heading: 'Add to Dock',
    summary: 'You are in app-only view. Add this app to your Mac Dock:',
    steps: [
      {
        text: 'Click the Share button in Safari’s toolbar (or open the File menu).',
        icon: 'ios-share',
      },
      {
        text: 'Choose “Add to Dock”.',
      },
      {
        text: 'Click “Add” to save the app.',
      },
    ],
  },
  'desktop-chromium': {
    platform: 'desktop-chromium',
    platformLabel: 'Desktop Browser',
    actionLabel: 'Install App',
    supportsNativePrompt: true,
    heading: 'Install App',
    summary: 'You are in app-only view. Install this app on your computer:',
    steps: [
      {
        text: 'Click the Install icon in the address bar, or open the browser menu (⋮).',
        icon: 'install-desktop',
      },
      {
        text: 'Choose “Install app” (or “Save and share → Install page as app”).',
      },
      {
        text: 'Click “Install” to confirm.',
      },
    ],
  },
  generic: {
    platform: 'generic',
    platformLabel: 'Your Browser',
    actionLabel: 'Add to Home Screen',
    supportsNativePrompt: false,
    heading: 'Add to Home Screen',
    summary: 'You are in app-only view. Use your browser’s install or Home Screen option:',
    steps: [
      {
        text: 'On iPhone & iPad (Safari): tap Share → Add to Home Screen.',
        icon: 'ios-share',
      },
      {
        text: 'On Mac (Safari): click File → Add to Dock.',
      },
      {
        text: 'On Android & desktop (Chrome/Edge): open the browser menu (⋮) → Install app / Add to Home screen.',
        icon: 'menu-vertical',
      },
    ],
  },
};

/** Return step-by-step installation guidance tailored for the detected platform. */
export function getInstallGuidance(platform: InstallPlatform): InstallGuidance {
  return GUIDANCE_BY_PLATFORM[platform];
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
