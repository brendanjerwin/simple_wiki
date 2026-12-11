/**
 * Manifest-only install (docs/proj-pwa.md: no service worker).
 * Network-free by construction: beforeinstallprompt, matchMedia,
 * navigator.standalone, userActivation, and location/history are injected or
 * stubbed. Timers use injectable ms properties (0 = immediate), never real waits.
 */
import { expect, fixture, html } from '@open-wc/testing';
import sinon, { type SinonStub } from 'sinon';
// Side-effect import: runs customElements.define before any fixture mounts.
import './wiki-pwa-install.js';
import type {
  WikiPwaInstall,
  BeforeInstallPromptEvent,
  LocationHistoryAdapter,
} from './wiki-pwa-install.js';
import type { PlatformSignals } from './pwa-install-guidance.js';

const PAGE = 'recipes';
const APP_TITLE = 'Family Recipes';

const IOS_SAFARI_SIGNALS: PlatformSignals = {
  userAgent:
    'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
  maxTouchPoints: 5,
};

const IOS_WEBVIEW_SIGNALS: PlatformSignals = {
  userAgent:
    'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148',
  maxTouchPoints: 5,
};

const MACOS_SAFARI_SIGNALS: PlatformSignals = {
  userAgent:
    'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15',
  maxTouchPoints: 0,
};

const ANDROID_CHROME_SIGNALS: PlatformSignals = {
  userAgent:
    'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Mobile Safari/537.36',
  maxTouchPoints: 5,
};

const DESKTOP_CHROME_SIGNALS: PlatformSignals = {
  userAgent:
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36',
  maxTouchPoints: 0,
};

const ownStandaloneDescriptor = Object.getOwnPropertyDescriptor(navigator, 'standalone');

function stubMatchMedia(standalone: boolean): void {
  sinon.stub(window, 'matchMedia').returns({
    matches: standalone,
    addEventListener: sinon.stub(),
    removeEventListener: sinon.stub(),
  } as unknown as MediaQueryList);
}

function stubNavigatorStandalone(standalone: boolean | undefined): void {
  if (standalone === undefined) {
    restoreNavigatorStandalone();
    return;
  }
  Object.defineProperty(navigator, 'standalone', {
    value: standalone,
    configurable: true,
    writable: true,
  });
}

function restoreNavigatorStandalone(): void {
  if (ownStandaloneDescriptor !== undefined) {
    Object.defineProperty(navigator, 'standalone', ownStandaloneDescriptor);
    return;
  }
  delete (navigator as unknown as Record<string, unknown>)['standalone'];
}

interface FakeLocationHarness {
  adapter: LocationHistoryAdapter;
  replacedUrls: string[];
}

function createFakeLocation(href: string): FakeLocationHarness {
  let currentHref = href;
  const replacedUrls: string[] = [];
  const adapter: LocationHistoryAdapter = {
    getHref: () => currentHref,
    getSearch: () => new URL(currentHref).search,
    replaceUrl: (nextUrl: string) => {
      replacedUrls.push(nextUrl);
      currentHref = new URL(nextUrl, currentHref).href;
    },
  };
  return { adapter, replacedUrls };
}

type PromptEventHarness = {
  event: BeforeInstallPromptEvent;
  prompt: SinonStub;
};

function createPromptEvent(outcome: 'accepted' | 'dismissed' = 'accepted'): PromptEventHarness {
  // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- browser install-prompt event type is not in lib.dom
  const event = new Event('beforeinstallprompt', { cancelable: true }) as BeforeInstallPromptEvent;
  const prompt = sinon.stub().resolves();
  event.prompt = prompt;
  event.userChoice = Promise.resolve({ outcome, platform: 'test' });
  return { event, prompt };
}

async function settle(el: WikiPwaInstall): Promise<void> {
  await el.updateComplete;
  await Promise.resolve();
}

/** Mount the element with stubbed platform APIs; returns after it settles. */
async function mountPwaInstall(options: {
  bare: boolean;
  page?: string;
  appTitle?: string;
  standalone?: boolean;
  navigatorStandalone?: boolean;
  confirmationMs?: number;
  promptWaitMs?: number;
  hasUserActivation?: () => boolean;
  platformSignals?: PlatformSignals;
  locationAdapter?: LocationHistoryAdapter;
}): Promise<WikiPwaInstall> {
  stubMatchMedia(options.standalone ?? false);
  stubNavigatorStandalone(options.navigatorStandalone);
  const locationAdapter =
    options.locationAdapter ?? createFakeLocation(`https://wiki.example.com/${options.page ?? PAGE}/bare`).adapter;
  const mounted = await fixture<WikiPwaInstall>(html`
    <wiki-pwa-install
      .bare=${options.bare}
      .confirmationMs=${options.confirmationMs ?? 3000}
      .promptWaitMs=${options.promptWaitMs ?? 400}
      .hasUserActivation=${options.hasUserActivation ?? (() => false)}
      .platformSignals=${options.platformSignals}
      .locationAdapter=${locationAdapter}
      page=${options.page ?? PAGE}
      app-title=${options.appTitle ?? ''}
    ></wiki-pwa-install>
  `);
  await settle(mounted);
  return mounted;
}

function findButton(root: ShadowRoot | null, selector: string): HTMLButtonElement {
  const button = root?.querySelector<HTMLButtonElement>(selector);
  if (!button) throw new Error(`expected a ${selector} in the shadow root`);
  return button;
}

function findLink(root: ShadowRoot | null, selector: string): HTMLAnchorElement {
  const link = root?.querySelector<HTMLAnchorElement>(selector);
  if (!link) throw new Error(`expected a ${selector} in the shadow root`);
  return link;
}

function findDialog(root: ShadowRoot | null): HTMLDialogElement {
  const dialog = root?.querySelector<HTMLDialogElement>('dialog.guidance-dialog');
  if (!dialog) throw new Error('expected dialog.guidance-dialog in the shadow root');
  return dialog;
}

function labelOf(element: Element): string {
  return element.textContent?.trim() ?? '';
}

function shadowText(el: WikiPwaInstall): string {
  return el.shadowRoot?.textContent ?? '';
}

describe('WikiPwaInstall', () => {
  let el: WikiPwaInstall;

  afterEach(() => {
    el?.remove();
    sinon.restore();
    restoreNavigatorStandalone();
  });

  describe('when in wiki chrome mode on iOS Safari', () => {
    beforeEach(async () => {
      el = await mountPwaInstall({ bare: false, platformSignals: IOS_SAFARI_SIGNALS });
    });

    it('does not render an Open App link', () => {
      expect(el.shadowRoot?.querySelector('.open-app-link')).to.be.null;
    });

    it('labels the install link Add to Home Screen', () => {
      expect(labelOf(findLink(el.shadowRoot, '.a2hs-link'))).to.equal('Add to Home Screen');
    });

    it('points the install link at /<page>/bare?install=1', () => {
      expect(findLink(el.shadowRoot, '.a2hs-link').getAttribute('href')).to.equal(`/${PAGE}/bare?install=1`);
    });
  });

  describe('when in wiki chrome mode on Chrome', () => {
    beforeEach(async () => {
      el = await mountPwaInstall({ bare: false, platformSignals: DESKTOP_CHROME_SIGNALS });
    });

    it('does not render an Open App link', () => {
      expect(el.shadowRoot?.querySelector('.open-app-link')).to.be.null;
    });

    it('labels the install link Install App', () => {
      expect(labelOf(findLink(el.shadowRoot, '.a2hs-link'))).to.equal('Install App');
    });

    it('points the install link at /<page>/bare?install=1', () => {
      expect(findLink(el.shadowRoot, '.a2hs-link').getAttribute('href')).to.equal(`/${PAGE}/bare?install=1`);
    });

    describe('when beforeinstallprompt fires on the wiki page', () => {
      let promptEvent: BeforeInstallPromptEvent;

      beforeEach(async () => {
        promptEvent = createPromptEvent().event;
        window.dispatchEvent(promptEvent);
        await settle(el);
      });

      it('does not intercept the wiki-wide install prompt', () => {
        expect(promptEvent.defaultPrevented).to.be.false;
      });
    });
  });

  describe('when in bare mode opened directly without ?install=1', () => {
    beforeEach(async () => {
      el = await mountPwaInstall({ bare: true, platformSignals: DESKTOP_CHROME_SIGNALS });
    });

    it('does not render an Add to Home Screen button', () => {
      expect(el.shadowRoot?.querySelector('.a2hs-button')).to.be.null;
    });

    it('does not render an Open App link', () => {
      expect(el.shadowRoot?.querySelector('.open-app-link')).to.be.null;
    });

    it('renders no visible chrome', () => {
      expect(shadowText(el).trim()).to.equal('');
    });

    describe('when beforeinstallprompt fires on normal /bare without ?install=1', () => {
      let promptEvent: BeforeInstallPromptEvent;

      beforeEach(async () => {
        promptEvent = createPromptEvent().event;
        window.dispatchEvent(promptEvent);
        await settle(el);
      });

      it('does not suppress the browser native install affordance', () => {
        expect(promptEvent.defaultPrevented).to.be.false;
      });

      it('renders no floating Install button inside the bare app', () => {
        expect(el.shadowRoot?.querySelector('.install-button')).to.be.null;
      });
    });
  });

  describe('when bare mode opens with ?install=1 on Chrome', () => {
    let locationHarness: FakeLocationHarness;

    describe('before beforeinstallprompt arrives (while waiting)', () => {
      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 5000,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
      });

      it('opens the modal dialog immediately', () => {
        expect(findDialog(el.shadowRoot).open).to.be.true;
      });

      it('strips ?install=1 from the URL', () => {
        expect(locationHarness.replacedUrls).to.deep.equal([`/${PAGE}/bare`]);
      });

      it('shows a brief preparing state instead of flashing manual steps', () => {
        expect(shadowText(el)).to.include('Preparing installer');
        expect(el.shadowRoot?.querySelector('.guidance-steps')).to.be.null;
      });
    });

    describe('when beforeinstallprompt fires without active user gesture', () => {
      let promptEvent: BeforeInstallPromptEvent;
      let promptStub: SinonStub;

      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 5000,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
        const harness = createPromptEvent('accepted');
        promptEvent = harness.event;
        promptStub = harness.prompt;
        window.dispatchEvent(promptEvent);
        await settle(el);
      });

      it('suppresses the browser mini-infobar', () => {
        expect(promptEvent.defaultPrevented).to.be.true;
      });

      it('renders a focused native Install App button inside the modal', () => {
        expect(labelOf(findButton(el.shadowRoot, '.dialog-install-button'))).to.equal('Install App');
      });

      it('hides the manual step list while the native install button is available', () => {
        expect(el.shadowRoot?.querySelector('.guidance-steps')).to.be.null;
      });

      it('does not invoke prompt() prematurely without a user gesture', () => {
        expect(promptStub).to.not.have.been.called;
      });

      describe('when the user clicks Install App and accepts', () => {
        beforeEach(async () => {
          findButton(el.shadowRoot, '.dialog-install-button').click();
          await settle(el);
        });

        it('calls prompt() to open Chrome native install dialog', () => {
          expect(promptStub).to.have.been.calledOnce;
        });

        it('closes the modal dialog', () => {
          expect(findDialog(el.shadowRoot).open).to.be.false;
        });

        it('shows the Installed confirmation', () => {
          expect(shadowText(el)).to.include('Installed');
        });
      });
    });

    describe('when beforeinstallprompt fires and user dismisses Chrome native install dialog', () => {
      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 5000,
          platformSignals: ANDROID_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
        const harness = createPromptEvent('dismissed');
        window.dispatchEvent(harness.event);
        await settle(el);
        findButton(el.shadowRoot, '.dialog-install-button').click();
        await settle(el);
      });

      it('closes the modal dialog cleanly', () => {
        expect(findDialog(el.shadowRoot).open).to.be.false;
      });

      it('leaves bare mode free of install buttons', () => {
        expect(el.shadowRoot?.querySelector('.install-button')).to.be.null;
        expect(el.shadowRoot?.querySelector('.a2hs-button')).to.be.null;
      });
    });

    describe('when beforeinstallprompt fires while user activation is active', () => {
      let promptStub: SinonStub;

      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 5000,
          hasUserActivation: () => true,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
        const harness = createPromptEvent('accepted');
        promptStub = harness.prompt;
        window.dispatchEvent(harness.event);
        await settle(el);
      });

      it('triggers Chrome native prompt() automatically', () => {
        expect(promptStub).to.have.been.calledOnce;
      });
    });

    describe('when automatic prompt() rejects with NotAllowedError', () => {
      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 5000,
          hasUserActivation: () => true,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
        const harness = createPromptEvent('accepted');
        harness.prompt.rejects(new DOMException('Requires user gesture', 'NotAllowedError'));
        window.dispatchEvent(harness.event);
        await settle(el);
      });

      it('retains the Install App button in the modal without surfacing an error', () => {
        expect(labelOf(findButton(el.shadowRoot, '.dialog-install-button'))).to.equal('Install App');
        expect(el.shadowRoot?.querySelector('.install-error-note')).to.be.null;
      });
    });

    describe('when beforeinstallprompt does not arrive before the wait elapses', () => {
      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          appTitle: APP_TITLE,
          promptWaitMs: 0,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
      });

      it('falls back to Chrome manual install steps inside the dialog', () => {
        expect(el.shadowRoot?.querySelector('.guidance-steps')).to.exist;
        expect(shadowText(el)).to.include('Install');
      });
    });

    describe('when the brief Installed confirmation elapses', () => {
      beforeEach(async () => {
        locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
        el = await mountPwaInstall({
          bare: true,
          confirmationMs: 0,
          platformSignals: DESKTOP_CHROME_SIGNALS,
          locationAdapter: locationHarness.adapter,
        });
        window.dispatchEvent(new Event('appinstalled'));
        await settle(el);
      });

      it('hides itself completely', () => {
        expect(shadowText(el).trim()).to.equal('');
      });
    });
  });

  describe('when bare mode opens with ?install=1 on iOS Safari', () => {
    let locationHarness: FakeLocationHarness;

    beforeEach(async () => {
      locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
      el = await mountPwaInstall({
        bare: true,
        appTitle: APP_TITLE,
        platformSignals: IOS_SAFARI_SIGNALS,
        locationAdapter: locationHarness.adapter,
      });
    });

    it('opens the guidance modal dialog immediately without waiting', () => {
      expect(findDialog(el.shadowRoot).open).to.be.true;
      expect(el.shadowRoot?.querySelector('.guidance-steps')).to.exist;
    });

    it('cleans the install query parameter from the browser URL', () => {
      expect(locationHarness.replacedUrls).to.deep.equal([`/${PAGE}/bare`]);
    });

    it('includes the app title in the dialog heading', () => {
      expect(shadowText(el)).to.include(APP_TITLE);
    });

    it('shows the iOS Safari Share and Add to Home Screen steps', () => {
      expect(shadowText(el)).to.include('Share');
      expect(shadowText(el)).to.include('Add to Home Screen');
    });

    it('renders an inline SVG icon for the Share step', () => {
      expect(el.shadowRoot?.querySelector('.guidance-step-icon svg')).to.exist;
    });

    describe('when the Got it button is clicked', () => {
      beforeEach(async () => {
        findButton(el.shadowRoot, '.guidance-done-button').click();
        await settle(el);
      });

      it('closes the guidance modal dialog', () => {
        expect(findDialog(el.shadowRoot).open).to.be.false;
      });
    });

    describe('when the close icon button is clicked', () => {
      beforeEach(async () => {
        findButton(el.shadowRoot, '.guidance-close-button').click();
        await settle(el);
      });

      it('closes the guidance modal dialog', () => {
        expect(findDialog(el.shadowRoot).open).to.be.false;
      });
    });

    describe('when Escape cancels the dialog', () => {
      beforeEach(async () => {
        findDialog(el.shadowRoot).dispatchEvent(new Event('cancel', { cancelable: true }));
        await settle(el);
      });

      it('closes the guidance modal dialog', () => {
        expect(findDialog(el.shadowRoot).open).to.be.false;
      });
    });

    describe('when the dialog backdrop is clicked', () => {
      beforeEach(async () => {
        findDialog(el.shadowRoot).dispatchEvent(new MouseEvent('click', { bubbles: true }));
        await settle(el);
      });

      it('closes the guidance modal dialog', () => {
        expect(findDialog(el.shadowRoot).open).to.be.false;
      });
    });
  });

  describe('when bare mode opens with ?install=1 inside an iOS WebView', () => {
    beforeEach(async () => {
      const locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
      el = await mountPwaInstall({
        bare: true,
        platformSignals: IOS_WEBVIEW_SIGNALS,
        locationAdapter: locationHarness.adapter,
      });
    });

    it('instructs the user to open in Safari', () => {
      expect(shadowText(el)).to.include('Open in Safari');
    });

    it('renders a Copy app link button', () => {
      expect(labelOf(findButton(el.shadowRoot, '.guidance-copy-button'))).to.equal('Copy app link');
    });
  });

  describe('when bare mode opens with ?install=1 on macOS Safari', () => {
    beforeEach(async () => {
      const locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
      el = await mountPwaInstall({
        bare: true,
        platformSignals: MACOS_SAFARI_SIGNALS,
        locationAdapter: locationHarness.adapter,
      });
    });

    it('shows Add to Dock instructions', () => {
      expect(shadowText(el)).to.include('Add to Dock');
    });
  });

  describe('when display-mode is standalone in bare mode with ?install=1', () => {
    beforeEach(async () => {
      const locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
      el = await mountPwaInstall({
        bare: true,
        standalone: true,
        platformSignals: IOS_SAFARI_SIGNALS,
        locationAdapter: locationHarness.adapter,
      });
    });

    it('renders nothing because the app is already installed', () => {
      expect(shadowText(el).trim()).to.equal('');
    });

    it('does not open a guidance dialog', () => {
      expect(el.shadowRoot?.querySelector('dialog[open]')).to.be.null;
    });
  });

  describe('when iOS navigator.standalone is true in bare mode with ?install=1', () => {
    beforeEach(async () => {
      const locationHarness = createFakeLocation(`https://wiki.example.com/${PAGE}/bare?install=1`);
      el = await mountPwaInstall({
        bare: true,
        navigatorStandalone: true,
        platformSignals: IOS_SAFARI_SIGNALS,
        locationAdapter: locationHarness.adapter,
      });
    });

    it('renders nothing because the app is already installed on iOS', () => {
      expect(shadowText(el).trim()).to.equal('');
    });
  });
});
