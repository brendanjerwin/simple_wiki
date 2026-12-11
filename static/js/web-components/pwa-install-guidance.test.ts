import { expect } from '@open-wc/testing';
import {
  buildBareAppUrl,
  detectInstallPlatform,
  getInstallGuidance,
  hasInstallGuidanceParam,
  isStandaloneDisplayMode,
  stripInstallGuidanceParam,
  type InstallGuidance,
  type InstallPlatform,
} from './pwa-install-guidance.js';

describe('pwa-install-guidance', () => {
  describe('detectInstallPlatform', () => {
    describe('when running Safari on iPhone', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
          maxTouchPoints: 5,
        });
      });

      it('should classify as ios-safari', () => {
        expect(platform).to.equal('ios-safari');
      });
    });

    describe('when running Safari on iPadOS in desktop mode', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15',
          maxTouchPoints: 5,
        });
      });

      it('should classify as ios-safari', () => {
        expect(platform).to.equal('ios-safari');
      });
    });

    describe('when running Chrome on iPhone', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/128.0.6613.98 Mobile/15E148 Safari/604.1',
          maxTouchPoints: 5,
        });
      });

      it('should classify as ios-chrome', () => {
        expect(platform).to.equal('ios-chrome');
      });
    });

    describe('when running Firefox on iPhone', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/130.0 Mobile/15E148 Safari/605.1.15',
          maxTouchPoints: 5,
        });
      });

      it('should classify as ios-other', () => {
        expect(platform).to.equal('ios-other');
      });
    });

    describe('when running inside an iOS WebView without a Safari token', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148',
          maxTouchPoints: 5,
        });
      });

      it('should classify as ios-other', () => {
        expect(platform).to.equal('ios-other');
      });
    });

    describe('when running Chrome on Android', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Mobile Safari/537.36',
          maxTouchPoints: 5,
        });
      });

      it('should classify as android-chromium', () => {
        expect(platform).to.equal('android-chromium');
      });
    });

    describe('when running Firefox on Android', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent: 'Mozilla/5.0 (Android 14; Mobile; rv:130.0) Gecko/130.0 Firefox/130.0',
          maxTouchPoints: 5,
        });
      });

      it('should classify as android-firefox', () => {
        expect(platform).to.equal('android-firefox');
      });
    });

    describe('when running Safari on macOS', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15',
          maxTouchPoints: 0,
        });
      });

      it('should classify as macos-safari', () => {
        expect(platform).to.equal('macos-safari');
      });
    });

    describe('when running Chrome on desktop Linux', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent:
            'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36',
          maxTouchPoints: 0,
        });
      });

      it('should classify as desktop-chromium', () => {
        expect(platform).to.equal('desktop-chromium');
      });
    });

    describe('when running Firefox on desktop', () => {
      let platform: InstallPlatform;

      beforeEach(() => {
        platform = detectInstallPlatform({
          userAgent: 'Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0',
          maxTouchPoints: 0,
        });
      });

      it('should classify as generic', () => {
        expect(platform).to.equal('generic');
      });
    });
  });

  describe('getInstallGuidance', () => {
    describe('when platform is ios-safari', () => {
      let guidance: InstallGuidance;

      beforeEach(() => {
        guidance = getInstallGuidance('ios-safari');
      });

      it('should label the wiki-page link Add to Home Screen', () => {
        expect(guidance.actionLabel).to.equal('Add to Home Screen');
      });

      it('should mark native beforeinstallprompt as unsupported', () => {
        expect(guidance.supportsNativePrompt).to.be.false;
      });

      it('should mention Share in the first step', () => {
        expect(guidance.steps[0]?.text).to.include('Share');
      });

      it('should include the iOS Share icon on the first step', () => {
        expect(guidance.steps[0]?.icon).to.equal('ios-share');
      });

      it('should mention Add to Home Screen', () => {
        expect(guidance.steps.map((s) => s.text).join(' ')).to.include('Add to Home Screen');
      });
    });

    describe('when platform is ios-other', () => {
      let guidance: InstallGuidance;

      beforeEach(() => {
        guidance = getInstallGuidance('ios-other');
      });

      it('should direct the user to open the page in Safari', () => {
        expect(guidance.steps[0]?.text).to.include('Safari');
      });

      it('should offer a copy-link action', () => {
        expect(guidance.offerCopyLink).to.be.true;
      });
    });

    describe('when platform is macos-safari', () => {
      let guidance: InstallGuidance;

      beforeEach(() => {
        guidance = getInstallGuidance('macos-safari');
      });

      it('should label the wiki-page link Add to Dock', () => {
        expect(guidance.actionLabel).to.equal('Add to Dock');
      });

      it('should instruct the user to Add to Dock', () => {
        expect(guidance.steps.map((s) => s.text).join(' ')).to.include('Add to Dock');
      });
    });

    describe('when platform is android-chromium', () => {
      let guidance: InstallGuidance;

      beforeEach(() => {
        guidance = getInstallGuidance('android-chromium');
      });

      it('should label the wiki-page link Install App', () => {
        expect(guidance.actionLabel).to.equal('Install App');
      });

      it('should mark native beforeinstallprompt as supported', () => {
        expect(guidance.supportsNativePrompt).to.be.true;
      });

      it('should instruct the user to use the browser menu to install', () => {
        expect(guidance.steps.map((s) => s.text).join(' ')).to.include('Install app');
      });
    });

    describe('when platform is desktop-chromium', () => {
      let guidance: InstallGuidance;

      beforeEach(() => {
        guidance = getInstallGuidance('desktop-chromium');
      });

      it('should label the wiki-page link Install App', () => {
        expect(guidance.actionLabel).to.equal('Install App');
      });

      it('should mark native beforeinstallprompt as supported', () => {
        expect(guidance.supportsNativePrompt).to.be.true;
      });

      it('should instruct the user to install from the address bar or menu', () => {
        expect(guidance.steps.map((s) => s.text).join(' ')).to.include('Install');
      });
    });
  });

  describe('isStandaloneDisplayMode', () => {
    describe('when matchMedia standalone is true', () => {
      let result: boolean;

      beforeEach(() => {
        result = isStandaloneDisplayMode({ matchMediaStandalone: true, navigatorStandalone: false });
      });

      it('should return true', () => {
        expect(result).to.be.true;
      });
    });

    describe('when iOS navigator.standalone is true', () => {
      let result: boolean;

      beforeEach(() => {
        result = isStandaloneDisplayMode({ matchMediaStandalone: false, navigatorStandalone: true });
      });

      it('should return true', () => {
        expect(result).to.be.true;
      });
    });

    describe('when neither standalone signal is true', () => {
      let result: boolean;

      beforeEach(() => {
        result = isStandaloneDisplayMode({ matchMediaStandalone: false, navigatorStandalone: false });
      });

      it('should return false', () => {
        expect(result).to.be.false;
      });
    });
  });

  describe('bare URL helpers', () => {
    describe('when building a bare app URL without install guidance', () => {
      let result: string;

      beforeEach(() => {
        result = buildBareAppUrl('recipes');
      });

      it('should point to /<page>/bare', () => {
        expect(result).to.equal('/recipes/bare');
      });
    });

    describe('when building a bare app URL with install guidance enabled', () => {
      let result: string;

      beforeEach(() => {
        result = buildBareAppUrl('recipes', { openInstallGuidance: true });
      });

      it('should append ?install=1 to the bare URL', () => {
        expect(result).to.equal('/recipes/bare?install=1');
      });
    });

    describe('when building a bare app URL with characters requiring URI encoding', () => {
      let result: string;

      beforeEach(() => {
        result = buildBareAppUrl('my app/1', { openInstallGuidance: true });
      });

      it('should encode the page identifier segment', () => {
        expect(result).to.equal('/my%20app%2F1/bare?install=1');
      });
    });

    describe('when checking a search string with install=1', () => {
      let result: boolean;

      beforeEach(() => {
        result = hasInstallGuidanceParam('?install=1');
      });

      it('should return true', () => {
        expect(result).to.be.true;
      });
    });

    describe('when checking a search string without install', () => {
      let result: boolean;

      beforeEach(() => {
        result = hasInstallGuidanceParam('?foo=bar');
      });

      it('should return false', () => {
        expect(result).to.be.false;
      });
    });

    describe('when stripping the install param from a bare URL', () => {
      let result: string;

      beforeEach(() => {
        result = stripInstallGuidanceParam('https://wiki.example.com/recipes/bare?install=1');
      });

      it('should return the clean bare path without query string', () => {
        expect(result).to.equal('/recipes/bare');
      });
    });

    describe('when stripping the install param while other query params and hash exist', () => {
      let result: string;

      beforeEach(() => {
        result = stripInstallGuidanceParam('https://wiki.example.com/recipes/bare?install=1&tab=today#top');
      });

      it('should preserve the other query params and hash', () => {
        expect(result).to.equal('/recipes/bare?tab=today#top');
      });
    });
  });
});
